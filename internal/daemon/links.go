package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/doclinks"
)

// captureLinks records the docs a tool call of the agent published: Claude
// artifacts, Confluence pages and Google docs. It runs inside the hook's
// short timeout, so it only reads the payload and writes the database.
func (s *Server) captureLinks(h api.Hook) {
	tool, _ := h.Payload["tool_name"].(string)
	if tool == "" {
		return
	}
	// A read that names docs (an artifact read or listed) names the ones
	// the works have under a generic name.
	for _, f := range doclinks.Learn(tool, h.Payload["tool_input"], h.Payload["tool_response"]) {
		ids, _ := s.Store.NameLinks(doclinks.Normalize(f.URL), f.Title)
		for _, id := range ids {
			_, _ = s.publishWork(id)
		}
	}
	found := doclinks.Capture(tool, h.Payload["tool_input"], h.Payload["tool_response"])
	changed, prs := false, false
	for _, f := range found {
		if repo, number, u, ok := doclinks.PullRequest(f.URL); ok {
			c, err := s.Store.LinkPR(h.Work, api.PR{Repo: repo, Number: number, URL: u})
			changed = changed || (err == nil && c)
			prs = prs || (err == nil && c)
			continue
		}
		c, err := s.Store.UpsertLink(h.Work, doclinks.Normalize(f.URL), api.Link{URL: f.URL, Title: f.Title, Kind: f.Kind, Source: api.SourceAuto})
		changed = changed || (err == nil && c)
	}
	if changed {
		s.publishWork(h.Work)
	}
	if prs {
		s.Refresh() // their state, checks and review
	}
}

// isWebURL reports whether raw is an http or https address with a host:
// the only links Lasagna keeps, so a javascript:, data: or file: one can't
// reach a UI.
func isWebURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// webOnly is raw when it is a web address, else "".
func webOnly(raw string) string {
	if isWebURL(raw) {
		return raw
	}
	return ""
}

// AddLink records a doc for the work by hand (the user) or through the
// agent's link_add tool. Only web addresses are taken.
func (s *Server) AddLink(id string, req api.AddLink) (api.Work, error) {
	raw := strings.TrimSpace(req.URL)
	if !isWebURL(raw) {
		return api.Work{}, badRequest("a link needs an http or https address")
	}
	// A pull request goes under PRs, and a Jira issue under tickets, not
	// among the docs.
	if _, _, _, ok := doclinks.PullRequest(raw); ok {
		return s.LinkPR(id, raw)
	}
	if key, ok := doclinks.JiraKey(raw); ok {
		return s.LinkTicket(id, api.LinkTicket{Key: key})
	}
	kind := strings.TrimSpace(req.Kind)
	switch kind {
	case "":
		kind = doclinks.Kind(raw)
	case api.LinkArtifact, api.LinkWiki, api.LinkDoc, api.LinkOther:
	default:
		return api.Work{}, badRequest("kind is one of artifact, wiki, doc or link")
	}
	source := req.Source
	if source != api.SourceAgent && source != api.SourceAuto {
		source = api.SourceUser
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = doclinks.Title(raw)
	}
	if _, err := s.Store.Get(id); err != nil {
		return api.Work{}, err
	}
	if _, err := s.Store.UpsertLink(id, doclinks.Normalize(raw), api.Link{URL: raw, Title: title, Kind: kind, Source: source}); err != nil {
		return api.Work{}, err
	}
	return s.publishWork(id)
}

// RenameLink names one of the work's docs as the user wants.
func (s *Server) RenameLink(id string, n int, title string) (api.Work, error) {
	if err := s.Store.RenameLink(id, n, title); err != nil {
		return api.Work{}, err
	}
	return s.publishWork(id)
}

func (s *Server) renameLinkHandler(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		http.Error(w, "bad link number", http.StatusBadRequest)
		return
	}
	var req api.RenameLink
	if !decode(w, r, &req) {
		return
	}
	wk, err := s.RenameLink(r.PathValue("id"), n, req.Title)
	reply(w, http.StatusOK, wk, err)
}

// DeleteLink forgets one of the work's links.
func (s *Server) DeleteLink(id string, n int) (api.Work, error) {
	if err := s.Store.DeleteLink(id, n); err != nil {
		return api.Work{}, err
	}
	return s.publishWork(id)
}

// publishWork tells the UIs a work changed. Unlike changed, it fetches
// nothing from Jira or GitHub.
func (s *Server) publishWork(id string) (api.Work, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, err
	}
	s.publish("updated", w)
	return w, nil
}

func (s *Server) addLinkHandler(w http.ResponseWriter, r *http.Request) {
	var req api.AddLink
	if !decode(w, r, &req) {
		return
	}
	wk, err := s.AddLink(r.PathValue("id"), req)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) deleteLinkHandler(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		http.Error(w, "bad link number", http.StatusBadRequest)
		return
	}
	wk, err := s.DeleteLink(r.PathValue("id"), n)
	reply(w, http.StatusOK, wk, err)
}

// LinkPR adds an existing pull request to a work by its address. Its
// state, checks and review come with the next refresh, started now.
func (s *Server) LinkPR(id, raw string) (api.Work, error) {
	repo, number, u, ok := doclinks.PullRequest(raw)
	if !ok {
		return api.Work{}, badRequest("not a GitHub pull request address: " + raw)
	}
	if _, err := s.Store.Get(id); err != nil {
		return api.Work{}, err
	}
	if _, err := s.Store.LinkPR(id, api.PR{Repo: repo, Number: number, URL: u}); err != nil {
		return api.Work{}, err
	}
	// Linking it by hand shows it again after it was removed.
	if err := s.Store.UnhidePR(id, u); err != nil {
		return api.Work{}, err
	}
	w, err := s.publishWork(id)
	s.Refresh()
	return w, err
}

// UnlinkPR removes a pull request from a work: one linked by address, or
// one found from the work's branches, which stays hidden across refreshes.
// The PR itself is untouched.
func (s *Server) UnlinkPR(id, raw string) (api.Work, error) {
	u := raw
	if _, _, canonical, ok := doclinks.PullRequest(raw); ok {
		u = canonical
	}
	if err := s.Store.UnlinkPR(id, u); err != nil {
		return api.Work{}, err
	}
	return s.publishWork(id)
}

func (s *Server) linkPRHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !decode(w, r, &req) {
		return
	}
	wk, err := s.LinkPR(r.PathValue("id"), req.URL)
	reply(w, http.StatusOK, wk, err)
}

// unlinkPRHandler takes the PR's address as ?url=, or as {"url": ...} in
// the body, which the app and the web UI sent before.
func (s *Server) unlinkPRHandler(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Query().Get("url")
	if u == "" {
		var req struct {
			URL string `json:"url"`
		}
		if !decodeOptional(w, r, &req) {
			return
		}
		u = req.URL
	}
	if u == "" {
		http.Error(w, "no PR address given", http.StatusBadRequest)
		return
	}
	wk, err := s.UnlinkPR(r.PathValue("id"), u)
	reply(w, http.StatusOK, wk, err)
}

// lookupTimeout bounds each gh call made to find a PR a tool call touched.
const lookupTimeout = 15 * time.Second

// captureTouches links the PRs and tickets a tool call of the agent changed:
// a PR pushed to, merged, commented on or edited with gh or the GitHub
// tools, and a ticket edited, transitioned or commented on with acli or the
// Jira tools. Reads are left to the agent's own judgement. What the call
// names outright is linked now; a PR known only by its branch or number is
// looked up with gh after the hook has returned, so Claude never waits.
func (s *Server) captureTouches(h api.Hook) {
	tool, _ := h.Payload["tool_name"].(string)
	if tool == "" {
		return
	}
	cwd, _ := h.Payload["cwd"].(string)
	for _, t := range doclinks.Touches(tool, h.Payload["tool_input"], h.Payload["tool_response"], cwd) {
		switch {
		case t.Ticket != "":
			if !s.hasTicket(h.Work, t.Ticket) {
				// Linking reads the ticket from Jira, which takes a moment.
				go func(key string) { _, _ = s.LinkTicket(h.Work, api.LinkTicket{Key: key}) }(t.Ticket)
			}
		case !t.NeedsLookup():
			if _, err := s.linkTouchedPR(h.Work, t.URL()); err != nil {
				continue
			}
		default:
			go func(t doclinks.Touch) {
				if u := lookupPR(t); u != "" {
					_, _ = s.linkTouchedPR(h.Work, u)
				}
			}(t)
		}
	}
}

// linkTouchedPR links a PR the agent touched, unless the work has it
// already (linked, or found from one of its branches).
func (s *Server) linkTouchedPR(id, raw string) (api.Work, error) {
	_, _, u, ok := doclinks.PullRequest(raw)
	if !ok {
		return api.Work{}, badRequest("not a pull request address: " + raw)
	}
	if w, err := s.Store.Get(id); err == nil {
		for _, r := range w.Repos {
			for _, p := range r.PRs {
				if p.URL == u {
					return w, nil
				}
			}
		}
		for _, p := range w.LinkedPRs {
			if p.URL == u {
				return w, nil
			}
		}
	}
	return s.LinkPR(id, u)
}

// hasTicket reports whether a work has a ticket linked already.
func (s *Server) hasTicket(id, key string) bool {
	w, err := s.Store.Get(id)
	if err != nil {
		return false
	}
	for _, t := range w.Tickets {
		if t.Key == key {
			return true
		}
	}
	return false
}

// lookupPR asks gh, in the touched checkout, which PR a touch means: an open
// PR for a pushed branch, or the PR a gh pr command acted on by number,
// branch or the current branch. Empty when there is none or gh can't tell.
func lookupPR(t doclinks.Touch) string {
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	run := func(name string, args ...string) []byte {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = t.Dir
		out, err := cmd.Output()
		if err != nil {
			return nil
		}
		return out
	}
	repo := func(args []string) []string {
		if t.Repo != "" {
			return append(args, "--repo", t.Repo)
		}
		return args
	}
	if t.Push {
		branch := t.Branch
		if branch == "" {
			branch = strings.TrimSpace(string(run("git", "rev-parse", "--abbrev-ref", "HEAD")))
		}
		if branch == "" || branch == "HEAD" {
			return ""
		}
		var prs []struct {
			URL string `json:"url"`
		}
		out := run("gh", repo([]string{"pr", "list", "--head", branch, "--state", "open", "--json", "url", "--limit", "1"})...)
		if json.Unmarshal(out, &prs) != nil || len(prs) == 0 {
			return ""
		}
		return prs[0].URL
	}
	args := []string{"pr", "view"}
	switch {
	case t.Number > 0:
		args = append(args, strconv.Itoa(t.Number))
	case t.Branch != "":
		args = append(args, t.Branch)
	}
	var pr struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(run("gh", repo(append(args, "--json", "url"))...), &pr) != nil {
		return ""
	}
	return pr.URL
}
