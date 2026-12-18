package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/gitdiff"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

// Teammates' takes on a joined machine's works. The teammates live on the
// main, so the take runs here: the main reads the work's chat and diff
// from the node over its link, with the node's own handlers, runs the
// review, keeps the take under the main's id for the work and adds it to
// that work's chat. "Fix the checked ones" types into the agent there the
// way the composer does, and the work's "Who will review this" is written
// there (PUT /works/{id}/reviewers-note), on a node new enough to take it.

// oldTakesNode is what a node from before teammates' takes answers.
func oldTakesNode(name string) error {
	return badRequestf("Update %s to use review profiles' takes on its works", name)
}

// takesNode is the joined machine a remote work is on, when it is
// connected and new enough for takes.
func (s *Server) takesNode(id string) (api.Node, error) {
	name, _ := splitRemote(id)
	n, on, err := s.nodeNamed(name)
	if err != nil {
		return n, err
	}
	if !on && s.wakeForNode(context.Background(), name) {
		n, on, err = s.nodeNamed(name)
	}
	if err != nil || !on {
		return n, badRequestf("%s is offline", name)
	}
	if n = s.withLive(n); !n.HasFeature(api.FeatureTakes) {
		return n, oldTakesNode(name)
	}
	return n, nil
}

// takeWork is the work a take or its reviewers are about: this machine's,
// or a joined machine's by the main's id for it.
func (s *Server) takeWork(ctx context.Context, id string) (api.Work, error) {
	if !isRemote(id) {
		return s.Store.Get(id)
	}
	if _, err := s.takesNode(id); err != nil {
		return api.Work{}, err
	}
	w, ok := s.remoteWork(ctx, id)
	if !ok {
		return w, store.ErrNotFound
	}
	if w.Offline {
		return w, badRequestf("%s is offline", w.Node)
	}
	return w, nil
}

// nodeAPI makes one of the node's API calls about a remote work there
// ("{id}" in path is the node's id for it) and returns the answer.
func (s *Server) nodeAPI(ctx context.Context, id, method, path, query string, body any) ([]byte, error) {
	n, err := s.takesNode(id)
	if err != nil {
		return nil, err
	}
	_, local := splitRemote(id)
	req := api.NodeHTTP{Method: method, Path: strings.ReplaceAll(path, "{id}", local), Query: query}
	if body != nil {
		req.Body, _ = json.Marshal(body)
		req.ContentType = "application/json"
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := s.callHTTP(ctx, n, req)
	if errors.Is(err, errOldNode) {
		return nil, oldTakesNode(n.Name)
	}
	if err != nil {
		return nil, err
	}
	if res.Status == http.StatusForbidden {
		// Not on the node's allow-list: it runs an older Lasagna.
		return nil, oldTakesNode(n.Name)
	}
	if res.Status >= 300 {
		msg := strings.TrimSpace(string(res.Body))
		if msg == "" {
			msg = http.StatusText(res.Status)
		}
		return nil, fmt.Errorf("%s: %s", n.Name, msg)
	}
	return res.Body, nil
}

// workDiff is what a work changed in each repo it has a worktree of.
func (s *Server) workDiff(ctx context.Context, w api.Work) (api.Diff, error) {
	d := api.Diff{Repos: []api.RepoDiff{}}
	if !isRemote(w.ID) {
		for _, r := range w.Repos {
			if r.Worktree != "" {
				d.Repos = append(d.Repos, gitdiff.Repo(r.Name, r.Worktree, r.Branch))
			}
		}
		return d, nil
	}
	b, err := s.nodeAPI(ctx, w.ID, "GET", "/works/{id}/diff", "", nil)
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return d, fmt.Errorf("reading the diff from %s: %w", w.Node, err)
	}
	return d, nil
}

// workChat is a work's chat: its newest items, for its plan.
func (s *Server) workChat(ctx context.Context, w api.Work) ([]api.ChatItem, error) {
	if !isRemote(w.ID) {
		_, all, _, err := s.readChat(w)
		return all, err
	}
	b, err := s.nodeAPI(ctx, w.ID, "GET", "/works/{id}/chat", "limit=1000", nil)
	if err != nil {
		return nil, err
	}
	var page api.ChatPage
	if err := json.Unmarshal(b, &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// tellWork gives a work's agent a message: here, as a delivery for the
// cards refs; on a joined machine, typed into its agent as the composer
// does.
func (s *Server) tellWork(id, msg, source string, refs ...string) error {
	if !isRemote(id) {
		_, err := s.deliver(id, msg, source, refs...)
		return err
	}
	_, err := s.nodeAPI(context.Background(), id, "POST", "/works/{id}/send", "", Send{Text: msg, Enter: true})
	return err
}

// remoteChanged is what a joined machine's work changed in each repo, as
// owner/name and paths, from its diff there.
func (s *Server) remoteChanged(w api.Work) []teammates.Changed {
	d, err := s.workDiff(context.Background(), w)
	if err != nil {
		return nil
	}
	var out []teammates.Changed
	for _, rd := range d.Repos {
		repo := s.remoteRepo(w, rd.Repo)
		if repo == "" {
			continue
		}
		var paths []string
		for _, f := range rd.Files {
			if len(paths) == 500 {
				break
			}
			paths = append(paths, f.Path)
		}
		out = append(out, teammates.Changed{Repo: repo, Paths: paths})
	}
	return out
}

// remoteRepo is the owner/name of a joined machine's repo, known only by
// its name here: from its PRs, else the teammates' repos, else a repo of
// the same name on this machine.
func (s *Server) remoteRepo(w api.Work, name string) string {
	for _, r := range w.Repos {
		if r.Name != name {
			continue
		}
		for _, p := range r.PRs {
			if repo, _, ok := prRef(p.URL); ok {
				return repo
			}
		}
	}
	short := func(full string) string {
		if i := strings.LastIndex(full, "/"); i >= 0 {
			return full[i+1:]
		}
		return full
	}
	for _, t := range s.Teammates().Teammates {
		for _, r := range t.Repos {
			if strings.EqualFold(short(r), name) {
				return r
			}
		}
		for _, a := range t.Areas {
			if strings.EqualFold(short(a.Repo), name) {
				return a.Repo
			}
		}
	}
	for _, k := range s.knownRepos() {
		if strings.EqualFold(k.Name, name) && k.Repo != "" {
			return k.Repo
		}
	}
	return ""
}

// sentNotes is the "Who will review this" last sent to each joined
// machine's work, so only a change goes.
var sentNotes sync.Map // *Server -> *sync.Map of id -> markdown

// sendReviewersNote has the joined machine a work is on write its "Who
// will review this", when it changed since last sent.
func (s *Server) sendReviewersNote(id, md string) {
	v, _ := sentNotes.LoadOrStore(s, &sync.Map{})
	sent := v.(*sync.Map)
	if old, ok := sent.Load(id); ok && old.(string) == md {
		return
	}
	if _, err := s.nodeAPI(context.Background(), id, "PUT", "/works/{id}/reviewers-note", "", api.ReviewersNote{Markdown: md}); err != nil {
		return
	}
	sent.Store(id, md)
}

// reviewersNoteHandler is PUT /works/{id}/reviewers-note on a node: the
// main's "Who will review this" for one of its works.
func (s *Server) reviewersNoteHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	var req api.ReviewersNote
	if !decode(w, r, &req) {
		return
	}
	putReviewersNote(wk, req.Markdown)
	w.WriteHeader(http.StatusNoContent)
}

// chatWithTakes adds the takes kept here to the newest page of a joined
// machine's work's chat, by time. Older pages come as the node sent them:
// a take older than the newest page shows at its top.
func (s *Server) chatWithTakes(node string, req api.NodeHTTP, body []byte) []byte {
	if q, _ := url.ParseQuery(req.Query); q.Get("after") != "" {
		return body
	}
	local := strings.TrimSuffix(strings.TrimPrefix(req.Path, "/works/"), "/chat")
	var page api.ChatPage
	if json.Unmarshal(body, &page) != nil {
		return body
	}
	page.Items = s.withPreReviews(RemoteID(node, local), page.Items)
	// And the cards of the moves asked about here.
	page.Items = s.withApprovals(RemoteID(node, local), page.Items)
	b, err := json.Marshal(page)
	if err != nil {
		return body
	}
	return b
}
