// Package mcpserver is `lasagna mcp`: the tools a work's lead agent uses to
// see and grow its work. It runs over stdio, one per agent, and talks to the
// node daemon for the work named in $LASAGNA_WORK.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// Backend is the part of the daemon's API the tools use.
type Backend interface {
	Get(id string) (api.Work, error)
	Repos() ([]work.RepoRef, error)
	SetSummary(id, summary string) (api.Work, error)
	OutputFolder(id, name string) (api.Work, error)
	AddServer(id, name, url string) ([]api.WorkServer, error)
	AddRepo(id, repo string) (api.Work, error)
	RemoveServer(id, key string) ([]api.WorkServer, error)
	LinkTicket(id string, req api.LinkTicket) (api.Work, error)
	CreateTicket(id string, req api.NewTicket) (api.NewTicketResult, error)
	AddLink(id string, req api.AddLink) (api.Work, error)
	LinkPR(id, url string) (api.Work, error)
	Create(req api.CreateWork) (api.Work, error)
	List() ([]api.Work, error)
	OpenPR(id string, req api.NewPR) (api.OpenedPR, error)
	BoxLook(id string, req api.BoxLook) (api.BoxLooked, error)
	AskTeammate(id string, req api.AskPair) (api.PairItem, error)
	AgentMove(id string, req api.AgentMove) (api.AgentMoved, error)
}

// View is what work_get returns: the work, with paths made absolute, and the
// work dir's repos the agent can read and edit.
type View struct {
	ID           string          `json:"id"`
	Summary      string          `json:"summary"`
	Folder       string          `json:"folder"`
	Tickets      []api.Ticket    `json:"tickets"`
	Repos        []api.WorkRepo  `json:"repos"`
	Attachments  []AttachmentRef `json:"attachments"`
	Links        []api.Link      `json:"links"`
	LinkedPRs    []api.PR        `json:"linked_prs"`
	Parent       *Related        `json:"parent,omitempty"`
	Children     []Related       `json:"children"`
	WorkdirRepos []work.RepoRef  `json:"workdir_repos"`
	Note         string          `json:"note"`
}

// Related is a work this one was spun off from, or spun off.
type Related struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
}

// AttachmentRef is one image, with the absolute path to read it from.
type AttachmentRef struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func view(w api.Work, repos []work.RepoRef) View {
	v := View{ID: w.ID, Summary: w.Summary, Folder: w.Folder, Tickets: w.Tickets, Repos: w.Repos, Links: w.Links, LinkedPRs: w.LinkedPRs, WorkdirRepos: repos,
		Note: "Each repo in `repos` is this work's worktree, on its branch: edit and run git there. The `workdir_repos` are the main checkouts: read them freely; the first edit to one makes its worktree here."}
	for _, a := range w.Attachments {
		v.Attachments = append(v.Attachments, AttachmentRef{Name: a.Name, Path: filepath.Join(w.Folder, a.Path)})
	}
	if v.Tickets == nil {
		v.Tickets = []api.Ticket{}
	}
	if v.Repos == nil {
		v.Repos = []api.WorkRepo{}
	}
	if v.Attachments == nil {
		v.Attachments = []AttachmentRef{}
	}
	if v.Links == nil {
		v.Links = []api.Link{}
	}
	if v.LinkedPRs == nil {
		v.LinkedPRs = []api.PR{}
	}
	v.Children = []Related{}
	return v
}

func result(v any) (*mcp.CallToolResult, any, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
}

type empty struct{}

type summaryIn struct {
	Summary string `json:"summary" jsonschema:"the new one-line summary of the work"`
}

type outputIn struct {
	Name string `json:"name,omitempty" jsonschema:"a few words naming the work, for its folder; needed only while the work has no name yet"`
}

type serverIn struct {
	Name string `json:"name" jsonschema:"a short name for what runs there, such as Billing frontend"`
	URL  string `json:"url" jsonschema:"its web address, such as http://localhost:5173"`
}

type repoIn struct {
	Repo string `json:"repo" jsonschema:"the repo's name, such as billing-api"`
}

type serverOutIn struct {
	Key string `json:"key" jsonschema:"the server's URL or name"`
}

type keyIn struct {
	Key    string `json:"key" jsonschema:"an existing ticket key, such as B2B-3720"`
	Title  string `json:"title,omitempty" jsonschema:"the ticket's title, as Jira has it now"`
	Status string `json:"status,omitempty" jsonschema:"the ticket's status, as Jira has it now, such as In Progress"`
	URL    string `json:"url,omitempty" jsonschema:"the ticket's web address"`
}

type createIn struct {
	Summary   string `json:"summary" jsonschema:"one line saying what the new work is"`
	Handoff   string `json:"handoff,omitempty" jsonschema:"everything its agent needs to start without this conversation: what's known, files, links, open questions"`
	JiraSpace string `json:"jira_space,omitempty" jsonschema:"a Jira space to create its ticket in; empty: none (a key in the summary is linked)"`
	Queue     bool   `json:"queue,omitempty" jsonschema:"leave it queued, not started, for the user to start later; only when they asked to queue it or start it later"`
	// Start is the old way to ask for a started work, from before works
	// started by default; it still wins over Queue.
	Start           bool     `json:"start,omitempty" jsonschema:"deprecated: works start by default"`
	CopyAttachments []string `json:"copy_attachments,omitempty" jsonschema:"names of this work's images to copy into it"`
	Node            string   `json:"node,omitempty" jsonschema:"the name of another machine joined to this one to run it on, when the user asks for that; empty: this machine. On another machine it isn't linked as this work's child and images aren't copied"`
}

type urlIn struct {
	URL string `json:"url" jsonschema:"the pull request's address, https://github.com/<owner>/<repo>/pull/<number>"`
}

type linkIn struct {
	URL   string `json:"url" jsonschema:"the doc's web address"`
	Title string `json:"title,omitempty" jsonschema:"what to call it; empty names it from the address"`
	Kind  string `json:"kind,omitempty" jsonschema:"artifact, wiki, doc or link; empty works it out from the address"`
}

type newPRIn struct {
	Repo  string `json:"repo" jsonschema:"the work dir repo to open the PR in, such as tts-business (the work must have a worktree of it)"`
	Title string `json:"title" jsonschema:"the PR title, starting with the ticket key"`
	Body  string `json:"body,omitempty" jsonschema:"the PR description"`
	Draft bool   `json:"draft,omitempty" jsonschema:"open it as a draft"`
}

type newTicketIn struct {
	Space       string `json:"space" jsonschema:"the Jira space (project) key to create the ticket in, such as B2B"`
	Summary     string `json:"summary" jsonschema:"the ticket's title"`
	Description string `json:"description,omitempty" jsonschema:"the ticket's description, plain text"`
	Type        string `json:"type,omitempty" jsonschema:"the issue type, such as Story or Task; empty uses the work dir's default"`
}

type moveIn struct {
	Machine string `json:"machine,omitempty" jsonschema:"the machine to move this work to, by the name Lasagna knows it by, or main (the user's Mac) to bring it back from another machine; empty lists the machines"`
	Reason  string `json:"reason,omitempty" jsonschema:"why, in a line, for the user's approval card, such as: you asked to keep it going on mini while your Mac is off"`
}

type askIn struct {
	Question string `json:"question" jsonschema:"a short, self-contained question for the review profile pairing on this work, such as: Job queue or a new worker for the retries?"`
}

type boxReadIn struct {
	Path   string `json:"path" jsonschema:"the file: relative to the work's worktree (start with the repo's name when the work has several), or an absolute path in one, here or on the box"`
	Offset int    `json:"offset,omitempty" jsonschema:"the line to start at, from 1; default 1"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many lines to return; default 2000"`
}

type boxFindIn struct {
	Dir     string `json:"dir,omitempty" jsonschema:"the folder to list under, as for box_read's path; default: all of the work's worktrees"`
	Name    string `json:"name,omitempty" jsonschema:"a file name pattern, such as *.xml"`
	Minutes int    `json:"changed_within_minutes,omitempty" jsonschema:"only files changed within this many minutes"`
	Max     int    `json:"max,omitempty" jsonschema:"the most files to list; default 200"`
}

type boxGrepIn struct {
	Pattern string `json:"pattern" jsonschema:"an extended regular expression (grep -E)"`
	Dir     string `json:"dir,omitempty" jsonschema:"the folder (or file) to search, as for box_read's path; default: all of the work's worktrees"`
	Glob    string `json:"glob,omitempty" jsonschema:"only files whose name matches this pattern, such as *.log"`
	Max     int    `json:"max,omitempty" jsonschema:"the most matching lines to show; default 200"`
}

// boxResult is a look's answer, or its refusal as a tool error.
func boxResult(out api.BoxLooked, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	if out.Error != "" {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: out.Error}}}, nil, nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out.Text}}}, nil, nil
}

// New builds the server for one work. backend is the daemon's API for one
// tool call, bounded by that call's context.
func New(backend func(context.Context) Backend, workID string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "lasagna", Version: "0.1"}, nil)
	// Read-only tools never touch the agent's code or anything outside
	// Lasagna: the work's own records (summary, tickets, links, PRs) count.
	// Claude Code runs them without asking, even in plan mode, where it
	// otherwise asks before every other tool however it's allowed.
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}

	mcp.AddTool(s, &mcp.Tool{Name: "work_get", Annotations: readOnly,
		Description: "This piece of work: its summary, linked tickets (with Jira status), the repos it touches (worktree path, branch, PRs with CI and review state), its docs (artifacts, wiki pages and other links), the screenshots attached to it, and the work dir's repos."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.Get(workID)
			if err != nil {
				return nil, nil, err
			}
			repos, err := b.Repos()
			if err != nil {
				return nil, nil, err
			}
			v := view(w, repos)
			// The works it was spun off from, and spun off.
			if all, err := b.List(); err == nil {
				for _, o := range all {
					switch {
					case o.ID == w.ParentID:
						v.Parent = &Related{ID: o.ID, Summary: o.Summary, Status: o.Status}
					case o.ParentID == w.ID:
						v.Children = append(v.Children, Related{ID: o.ID, Summary: o.Summary, Status: o.Status})
					}
				}
			}
			return result(v)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "attachments_list", Annotations: readOnly,
		Description: "The screenshots attached to this work, with absolute paths to read them from."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.Get(workID)
			if err != nil {
				return nil, nil, err
			}
			return result(view(w, nil).Attachments)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "work_set_summary", Annotations: readOnly,
		Description: "Replace this work's one-line summary, for when the work has become clearer. Existing branches keep their names."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in summaryIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.SetSummary(workID, in.Summary)
			if err != nil {
				return nil, nil, err
			}
			return result(map[string]string{"summary": w.Summary})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "output_folder", Annotations: readOnly,
		Description: "The folder to save what the user should keep (docs, notes, drafts) outside a repo. The first call makes it in the user's documents, named for the work; later calls return the same path. Call it before saving any such file."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in outputIn) (*mcp.CallToolResult, any, error) {
			w, err := backend(ctx).OutputFolder(workID, in.Name)
			if err != nil {
				return nil, nil, err
			}
			return result(map[string]string{"folder": w.Output})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "server_add", Annotations: readOnly,
		Description: "Show the user something this work runs at a web address (a dev server, an API, a local site): a short name and its URL. Call it whenever you start one; the same URL again renames it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, any, error) {
			list, err := backend(ctx).AddServer(workID, in.Name, in.URL)
			if err != nil {
				return nil, nil, err
			}
			return result(list)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "server_remove", Annotations: readOnly,
		Description: "Take a server off this work's list, by its URL or name, when you stop it for good."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in serverOutIn) (*mcp.CallToolResult, any, error) {
			list, err := backend(ctx).RemoveServer(workID, in.Key)
			if err != nil {
				return nil, nil, err
			}
			return result(list)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "repo_add", Annotations: readOnly,
		Description: "Give this work a worktree of a repo, by name, when you need one you haven't edited yet. A repo this machine doesn't have is cloned from the main machine's copy into its code folder first."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repoIn) (*mcp.CallToolResult, any, error) {
			w, err := backend(ctx).AddRepo(workID, in.Repo)
			if err != nil {
				return nil, nil, err
			}
			return result(w.Repos)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "ticket_link", Annotations: readOnly,
		Description: "Link a Jira ticket to this work. Do it without being asked whenever you read a ticket to do this work, comment on it, transition or edit it, and pass its current title and status each time, so the user's view of it stays current. Calling it again for a ticket that's already linked updates those and adds nothing."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in keyIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.LinkTicket(workID, api.LinkTicket{Key: in.Key, Title: in.Title, Status: in.Status, URL: in.URL})
			if err != nil {
				return nil, nil, err
			}
			return result(w.Tickets)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "link_add", Annotations: readOnly,
		Description: "Record a doc for this work so it shows with the work. Do it without being asked whenever you read or write a Confluence page, Google doc or Claude artifact for this work, or rely on any other page. Docs you publish are usually recorded automatically, and adding one that's already there does nothing. Skip pages you only glanced at or that belong to other work."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in linkIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.AddLink(workID, api.AddLink{URL: in.URL, Title: in.Title, Kind: in.Kind, Source: api.SourceAgent})
			if err != nil {
				return nil, nil, err
			}
			return result(w.Links)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "work_create",
		Description: "Spin off a separate piece of work from this one: it shows in the user's list of works as its own work, with this work as its parent. Use it when the user asks to split off, queue or hand off something. Give a clear summary and a self-contained handoff (what's known, files, links, open questions), since its agent starts without this conversation. Its agent starts at once; pass queue: true only when the user asked to queue it or start it later. copy_attachments names this work's images to copy into it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.Create(api.CreateWork{Summary: in.Summary, Handoff: in.Handoff, JiraSpace: in.JiraSpace,
				ParentID: workID, Queue: in.Queue && !in.Start, CopyAttachments: in.CopyAttachments, Node: in.Node})
			if err != nil {
				return nil, nil, err
			}
			return result(map[string]string{"id": w.ID, "summary": w.Summary, "status": w.Status})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "pr_link", Annotations: readOnly,
		Description: "Link a GitHub pull request (any repo) to this work by its address, so it shows under the work's PRs with its state, checks and review. Do it without being asked whenever, for this work, you push to or sync a PR with main, resolve its conflicts, answer its review comments, change its title or description, or merge it. Linking one that's already linked does nothing; PRs from this work's own branches are found without it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in urlIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.LinkPR(workID, in.URL)
			if err != nil {
				return nil, nil, err
			}
			return result(w.LinkedPRs)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "ticket_create",
		Description: "Create a Jira ticket in a space (project) and link it to this work. Lasagna asks the user first (unless their settings approve it), and this call waits a few minutes for the answer. If they haven't answered by then, the request stays with the user: Lasagna makes the ticket once they approve and tells you in this conversation, so don't call again or work around it. If the user declines, don't try another way. Ask through this tool even when you make tickets with other tools: those are blocked until the user approves here, and the answer then says what to do."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in newTicketIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			before, err := b.Get(workID)
			if err != nil {
				return nil, nil, err
			}
			res, err := b.CreateTicket(workID, api.NewTicket{Space: in.Space, Summary: in.Summary, Description: in.Description, Type: in.Type})
			if err != nil {
				return nil, nil, err
			}
			if res.Waiting != "" {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: res.Waiting}}}, nil, nil
			}
			if res.Do != "" {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: res.Do}}}, nil, nil
			}
			w := res.Work
			known := map[string]bool{}
			for _, t := range before.Tickets {
				known[t.Key] = true
			}
			for _, t := range w.Tickets {
				if !known[t.Key] {
					return result(t)
				}
			}
			return result(w.Tickets)
		})
	mcp.AddTool(s, &mcp.Tool{Name: "pr_create",
		Description: "Open a pull request from this work's branch of a repo: pushes the branch and runs gh pr create in the work's worktree. Lasagna asks the user first (unless their settings approve it), and this call waits a few minutes for the answer. If they haven't answered by then, the request stays with the user: Lasagna opens the PR once they approve and tells you in this conversation, so don't call again or work around it. Use this, not gh pr create, which is blocked. If the user declines, don't try another way."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in newPRIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			pr, err := b.OpenPR(workID, api.NewPR{Repo: in.Repo, Title: in.Title, Body: in.Body, Draft: in.Draft})
			if err != nil {
				return nil, nil, err
			}
			if pr.Waiting != "" {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: pr.Waiting}}}, nil, nil
			}
			return result(pr)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "ask_teammate", Annotations: readOnly,
		Description: "Ask the review profile pairing on this work a question, when you're unsure about a choice it would have a view on (design, naming, tests, how to split the PR). The answer is a simulation Lasagna runs from someone's past GitHub reviews, not the person: weigh it, never attribute it to them or @mention them, and never post anything as them. If it goes into a PR description, commit message, ticket or comment, label it \"From <name>'s review profile (simulated)\". Takes a few seconds. When no profile is pairing on the work, it says so."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in askIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			it, err := b.AskTeammate(workID, api.AskPair{Question: in.Question, Via: api.AskAgent})
			if err != nil {
				msg := err.Error()
				var se *client.StatusError
				if errors.As(err, &se) {
					msg = se.Msg
				}
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}, nil, nil
			}
			if it.State == api.PairFailed {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "No answer: " + it.Error}}}, nil, nil
			}
			text := teammates.Label(api.Teammate{Login: it.Login, Name: it.Name}) + ": " + it.Say
			if len(it.Evidence) > 0 {
				text += "\nWhere this comes from: " + strings.Join(it.Evidence, ", ")
			}
			text += "\n" + teammates.AgentRule
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "work_move",
		Description: "Move this work to another of the user's machines, only when the user asks for that (\"keep this going on my other machine\"). Called with no machine, it lists the machines and whether each is online and has this work's repos, and asks nothing. Otherwise Lasagna checks the move first (everything committed, the machine online with the repos, no clashing branch there) and says why when it can't; then it asks the user, always, and this call waits a few minutes for the answer. Once approved, the move starts when you end your turn: wrap up and stop as the answer says. Its branches are pushed and the work is made again there on the same branches; this conversation stays here. If the user declines, don't move it another way."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in moveIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			out, err := b.AgentMove(workID, api.AgentMove{Machine: in.Machine, Reason: in.Reason})
			if err != nil {
				msg := err.Error()
				var se *client.StatusError
				if errors.As(err, &se) {
					msg = se.Msg
				}
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}, nil, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out.Say}}}, nil, nil
		})

	// Build output stays on the work's build box (the sync leaves it
	// there); these read it in place.
	const onBox = " on this work's build box, where build output (test reports, logs, compiled files) stays: it isn't synced back to this Mac. Read-only. Wakes the box when it's asleep."
	mcp.AddTool(s, &mcp.Tool{Name: "box_read", Annotations: readOnly,
		Description: "Read a text file" + onBox + " Returns numbered lines (up to 2000 from offset, at most 256 KB; a note says when it's cut and where to read on). A binary file returns a short note."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxReadIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			return boxResult(b.BoxLook(workID, api.BoxLook{Op: api.BoxRead, Path: in.Path, Offset: in.Offset, Limit: in.Limit}))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "box_find", Annotations: readOnly,
		Description: "List files" + onBox + " Newest first, with modified time, size and path (the path to pass to box_read), up to 200 unless max says otherwise; a note says when more match. .git folders are skipped."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxFindIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			return boxResult(b.BoxLook(workID, api.BoxLook{Op: api.BoxFind, Path: in.Dir, Name: in.Name, Minutes: in.Minutes, Max: in.Max}))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "box_grep", Annotations: readOnly,
		Description: "Search files" + onBox + " Like grep -rn: path:line:text for each matching line of text files, up to 200 unless max says otherwise; a note says when there are more. .git folders are skipped."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxGrepIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			return boxResult(b.BoxLook(workID, api.BoxLook{Op: api.BoxGrep, Path: in.Dir, Pattern: in.Pattern, Glob: in.Glob, Max: in.Max}))
		})
	return s
}

// Run is `lasagna mcp`: serve the tools on stdin/stdout.
func Run(ctx context.Context) error {
	workID, socket := os.Getenv("LASAGNA_WORK"), os.Getenv("LASAGNA_HOOK_SOCKET")
	if workID == "" || socket == "" {
		return errors.New("lasagna mcp runs inside a work: LASAGNA_WORK and LASAGNA_HOOK_SOCKET are not set")
	}
	c := client.Socket(socket)
	return New(func(ctx context.Context) Backend { return c.WithContext(ctx) }, workID).Run(ctx, &mcp.StdioTransport{})
}
