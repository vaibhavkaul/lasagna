// Package client talks to a node daemon's API.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/config"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// Client is one daemon's API.
type Client struct {
	Base  string // http://host:port
	Token string
	// HTTP is used when set; the default client otherwise.
	HTTP *http.Client
	// ctx, set by WithContext, bounds every call.
	ctx context.Context
	// controlLaunch is sent only to the local socket's preview control route.
	controlLaunch string
}

// DefaultTimeout bounds a call whose context has no deadline of its own,
// so a daemon that stopped answering can't hang its caller. It is long
// enough for the calls that wait on the user (an approval waits three
// minutes). Calls that run a machine's or a move's whole job have no
// default bound, and the event and screen streams end with their context.
const DefaultTimeout = 10 * time.Minute

// WithContext is c with every call bounded by ctx: an MCP tool call ends
// when Claude Code gives up on it.
func (c *Client) WithContext(ctx context.Context) *Client {
	cc := *c
	cc.ctx = ctx
	return &cc
}

// context is a call's context: the client's, bounded by DefaultTimeout
// unless it has a deadline already or the call is long.
func (c *Client) context(long bool) (context.Context, context.CancelFunc) {
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); ok || long {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, DefaultTimeout)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// Socket returns a client for a daemon's unix socket, which needs no token:
// what a work's agent and its hooks use.
func Socket(path string) *Client {
	return &Client{Base: "http://lasagna", HTTP: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}}}
}

// Local returns a client for the daemon that recorded its address in the
// Lasagna home directory.
func Local() (*Client, error) {
	home := config.Home()
	addr, err := config.ReadAddr(home)
	if err != nil {
		return nil, fmt.Errorf("no daemon address in %s (is `lasagna daemon` running?): %w", home, err)
	}
	token, err := config.ReadToken(home)
	if err != nil {
		return nil, err
	}
	return &Client{Base: "http://" + addr, Token: token}, nil
}

func (c *Client) do(method, path string, body any, out any) error {
	return c.call(false, method, path, body, out)
}

// doLong is do for a call that runs a long job, such as making a machine
// or waiting for a build box: only the client's own context bounds it.
func (c *Client) doLong(method, path string, body any, out any) error {
	return c.call(true, method, path, body, out)
}

func (c *Client) call(long bool, method, path string, body any, out any) error {
	return c.callWithHeaders(long, method, path, body, out, nil)
}

func (c *Client) callWithHeaders(long bool, method, path string, body any, out any, headers http.Header) error {
	ctx, cancel := c.context(long)
	defer cancel()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	for key, values := range headers {
		req.Header[key] = values
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusConflict {
			var refused api.CompleteRefused
			if json.Unmarshal(msg, &refused) == nil && len(refused.Unsaved) > 0 {
				return &UnsavedError{Unsaved: refused.Unsaved}
			}
		}
		if resp.StatusCode == http.StatusBadRequest {
			var p api.WorkflowProblems
			if json.Unmarshal(msg, &p) == nil && len(p.Problems) > 0 {
				return &ProblemsError{Problems: p.Problems}
			}
		}
		if resp.StatusCode == http.StatusForbidden {
			// The user's no (or no answer): the reason alone is the message.
			return errors.New(strings.TrimSpace(string(msg)))
		}
		return &StatusError{Method: method, Path: path, Status: resp.Status, Msg: strings.TrimSpace(string(msg))}
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// StatusError is a daemon's answer of 300 or more, and what it said.
type StatusError struct {
	Method, Path, Status, Msg string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s %s: %s: %s", e.Method, e.Path, e.Status, e.Msg)
}

// Info is what GET /health says about the daemon.
type Info struct {
	Version       string `json:"version"`
	LatestVersion string `json:"latest_version"`
	// UpdateNotice is the version the notices show: LatestVersion unless
	// it was skipped.
	UpdateNotice string `json:"update_notice"`
}

// Info returns the daemon's version and the newer release it knows of.
func (c *Client) Info() (Info, error) {
	var i Info
	return i, c.do("GET", "/health", nil, &i)
}

// Health checks the daemon answers.
func (c *Client) Health() error { return c.do("GET", "/health", nil, nil) }

// List returns the node's works.
func (c *Client) List() ([]api.Work, error) {
	var works []api.Work
	return works, c.do("GET", "/works", nil, &works)
}

// Get returns one work.
func (c *Client) Get(id string) (api.Work, error) {
	var w api.Work
	return w, c.do("GET", "/works/"+url.PathEscape(id), nil, &w)
}

// Create starts a new piece of work.
func (c *Client) Create(req api.CreateWork) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works", req, &w)
}

// SetSummary changes a work's summary.
func (c *Client) SetSummary(id, summary string) (api.Work, error) {
	var w api.Work
	return w, c.do("PATCH", "/works/"+url.PathEscape(id), api.Patch{Summary: summary}, &w)
}

// SetStage moves a task to a stage on the workshop board.
func (c *Client) SetStage(id, stage string) (api.TaskStages, error) {
	var t api.TaskStages
	return t, c.do("PUT", "/works/"+url.PathEscape(id)+"/stage", api.SetStage{Stage: stage}, &t)
}

// SetHandoff keeps what a task's agent decided and how to test it.
func (c *Client) SetHandoff(id string, req api.SetHandoff) (api.TaskStages, error) {
	var t api.TaskStages
	return t, c.do("PUT", "/works/"+url.PathEscape(id)+"/handoff", req, &t)
}

// SetPlan saves a project's plan.
func (c *Client) SetPlan(id string, req api.SetPlan) (api.Project, error) {
	var p api.Project
	return p, c.do("PUT", "/works/"+url.PathEscape(id)+"/plan", req, &p)
}

// AddSubtask adds a subtask to a project.
func (c *Client) AddSubtask(id string, req api.AddSubtask) (api.Project, error) {
	var p api.Project
	return p, c.do("POST", "/works/"+url.PathEscape(id)+"/subtasks", req, &p)
}

// MessageSubtask tells a subtask's agent something from its project's.
func (c *Client) MessageSubtask(id string, req api.MessageSubtask) (api.Project, error) {
	var p api.Project
	return p, c.do("POST", "/works/"+url.PathEscape(id)+"/subtasks/message", req, &p)
}

// ProposePRs records the PRs a project's plan proposes.
func (c *Client) ProposePRs(id string, req api.ProposePRs) (api.Project, error) {
	var p api.Project
	return p, c.do("PUT", "/works/"+url.PathEscape(id)+"/proposed", req, &p)
}

// StartProposed agrees to a project's proposed PRs, and starts them.
func (c *Client) StartProposed(id string, req api.StartProposed) (api.Project, error) {
	var p api.Project
	return p, c.do("POST", "/works/"+url.PathEscape(id)+"/proposed/start", req, &p)
}

// ChangePlan changes steps, phases or the priority of a project's plan.
func (c *Client) ChangePlan(id string, req api.ChangePlan) (api.Project, error) {
	var p api.Project
	return p, c.do("PATCH", "/works/"+url.PathEscape(id)+"/plan", req, &p)
}

// SetTrial says what a project has running to try.
func (c *Client) SetTrial(id string, req api.SetTrial) (api.Project, error) {
	var p api.Project
	return p, c.do("PUT", "/works/"+url.PathEscape(id)+"/trial", req, &p)
}

// SetPhaseChecks says how a phase of a project is tested.
func (c *Client) SetPhaseChecks(id string, req api.SetPhaseChecks) (api.Project, error) {
	var p api.Project
	return p, c.do("PUT", "/works/"+url.PathEscape(id)+"/trial/checks", req, &p)
}

// PhaseTested says how testing a phase of a project went.
func (c *Client) PhaseTested(id string, req api.PhaseTested) (api.Project, error) {
	var p api.Project
	return p, c.do("PUT", "/works/"+url.PathEscape(id)+"/trial/tested", req, &p)
}

// RetireSubtasks takes subtasks off a project's plan, or puts them back.
func (c *Client) RetireSubtasks(id string, req api.RetireSubtasks) (api.Project, error) {
	var p api.Project
	return p, c.do("POST", "/works/"+url.PathEscape(id)+"/subtasks/retire", req, &p)
}

// CheckTrial says how a check in a project's running app went.
func (c *Client) CheckTrial(id, key string, req api.CheckTrial) (api.Project, error) {
	var p api.Project
	return p, c.do("PUT", "/works/"+url.PathEscape(id)+"/trial/checks/"+url.PathEscape(key), req, &p)
}

// SetProjectMachine picks the machine a project's subtasks are built on.
func (c *Client) SetProjectMachine(id, machine string) (api.Project, error) {
	var p api.Project
	return p, c.do("PUT", "/works/"+url.PathEscape(id)+"/machine", api.SetProjectMachine{Machine: machine}, &p)
}

// Projects is every project's plan and subtasks.
func (c *Client) Projects() (api.Projects, error) {
	var p api.Projects
	return p, c.do("GET", "/projects", nil, &p)
}

// ProjectOf is the project a task leads or verifies; its id is empty when
// there is none.
func (c *Client) ProjectOf(id string) (api.Project, error) {
	var p api.Project
	return p, c.do("GET", "/works/"+url.PathEscape(id)+"/project", nil, &p)
}

// FindTasks finds tasks by ticket keys or words in their summary.
func (c *Client) FindTasks(tickets []string, query string) ([]api.FoundTask, error) {
	var out []api.FoundTask
	q := url.Values{}
	if len(tickets) > 0 {
		q.Set("tickets", strings.Join(tickets, ","))
	}
	if query != "" {
		q.Set("q", query)
	}
	return out, c.do("GET", "/tasks/find?"+q.Encode(), nil, &out)
}

// SetSetup reports one repo's check for the Setup tab.
func (c *Client) SetSetup(req api.SetRepoSetup) (api.Setups, error) {
	var out api.Setups
	return out, c.do("PUT", "/setups", req, &out)
}

// SetNeeds stops a task for the user, or unblocks it with an empty kind.
func (c *Client) SetNeeds(id string, req api.SetNeeds) (api.TaskStages, error) {
	var t api.TaskStages
	return t, c.do("PUT", "/works/"+url.PathEscape(id)+"/needs", req, &t)
}

// OutputFolder makes a plain work's output folder, or returns it.
func (c *Client) OutputFolder(id, name string) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/output", api.OutputFolder{Name: name}, &w)
}

// AddRepo makes a worktree of a repo inside the work.
func (c *Client) AddRepo(id, repo string) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/repos", api.AddRepo{Repo: repo}, &w)
}

// LinkTicket links a ticket to the work.
func (c *Client) LinkTicket(id string, req api.LinkTicket) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/tickets", req, &w)
}

// AddLink records a doc for a work.
func (c *Client) AddLink(id string, req api.AddLink) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/links", req, &w)
}

// PresentArtifact records a file or web address for this work's Artifacts pane.
func (c *Client) PresentArtifact(id string, req api.PresentArtifact) (api.ChatArtifact, error) {
	var artifact api.ChatArtifact
	return artifact, c.do("POST", "/works/"+url.PathEscape(id)+"/artifacts", req, &artifact)
}

// LinkPR adds an existing pull request to a work by its address.
func (c *Client) LinkPR(id, prURL string) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/linked-prs", map[string]string{"url": prURL}, &w)
}

// UnlinkPR removes a linked pull request from a work.
func (c *Client) UnlinkPR(id, prURL string) (api.Work, error) {
	var w api.Work
	return w, c.do("DELETE", "/works/"+url.PathEscape(id)+"/linked-prs?url="+url.QueryEscape(prURL), nil, &w)
}

// RenameLink names link n of a work; empty goes back to its own name.
func (c *Client) RenameLink(id string, n int, title string) (api.Work, error) {
	var w api.Work
	return w, c.do("PATCH", "/works/"+url.PathEscape(id)+"/links/"+strconv.Itoa(n), api.RenameLink{Title: title}, &w)
}

// Servers lists what a work runs at web addresses.
func (c *Client) Servers(id string) ([]api.WorkServer, error) {
	var out []api.WorkServer
	return out, c.do("GET", "/works/"+url.PathEscape(id)+"/servers", nil, &out)
}

// AddServer records something a work runs at a web address.
func (c *Client) AddServer(id, name, address string) ([]api.WorkServer, error) {
	var out []api.WorkServer
	return out, c.do("POST", "/works/"+url.PathEscape(id)+"/servers", api.AddServer{Name: name, URL: address}, &out)
}

// RemoveServer forgets one of a work's servers, by its address or name.
func (c *Client) RemoveServer(id, key string) ([]api.WorkServer, error) {
	var out []api.WorkServer
	return out, c.do("DELETE", "/works/"+url.PathEscape(id)+"/servers?key="+url.QueryEscape(key), nil, &out)
}

// DeleteLink forgets link n of a work.
func (c *Client) DeleteLink(id string, n int) (api.Work, error) {
	var w api.Work
	return w, c.do("DELETE", "/works/"+url.PathEscape(id)+"/links/"+strconv.Itoa(n), nil, &w)
}

// Start starts the agent of a work made with Hold.
// Resume restarts the agent of a work whose agent ended.
func (c *Client) Resume(id string) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/resume", nil, &w)
}

func (c *Client) Start(id string) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/start", nil, &w)
}

// AttachImage uploads an image to a work. name is what the user called it.
func (c *Client) AttachImage(id, name string, data []byte) (api.Attachment, error) {
	ctx, cancel := c.context(false)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", c.Base+"/works/"+url.PathEscape(id)+"/attachments?name="+url.QueryEscape(name), bytes.NewReader(data))
	if err != nil {
		return api.Attachment{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return api.Attachment{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(resp.Body)
		return api.Attachment{}, fmt.Errorf("attaching %s: %s: %s", name, resp.Status, strings.TrimSpace(string(msg)))
	}
	var a api.Attachment
	return a, json.NewDecoder(resp.Body).Decode(&a)
}

// Delete ends a work. Its folder and worktrees stay unless remove.
// UnsavedError is a work that wasn't completed because it holds work no
// remote has.
type UnsavedError struct{ Unsaved []api.Unsaved }

func (e *UnsavedError) Error() string {
	var parts []string
	for _, u := range e.Unsaved {
		parts = append(parts, fmt.Sprintf("%s (%s): %s", u.Repo, u.Branch, u.Reason))
	}
	return "not completed, unsaved work: " + strings.Join(parts, "; ")
}

// Complete completes a work and returns its record. A work holding unsaved
// work fails with *UnsavedError unless discard.
func (c *Client) Complete(id string, discard bool) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/complete", api.Complete{Discard: discard}, &w)
}

// CompleteTrashing completes a work and moves the named files of its output
// folder to the Trash.
func (c *Client) CompleteTrashing(id string, trash []string) (api.Work, error) {
	var w api.Work
	return w, c.do("POST", "/works/"+url.PathEscape(id)+"/complete", api.Complete{Trash: trash}, &w)
}

// Unsaved lists what completing a work would lose.
func (c *Client) Unsaved(id string) ([]api.Unsaved, error) {
	var out []api.Unsaved
	return out, c.do("GET", "/works/"+url.PathEscape(id)+"/unsaved", nil, &out)
}

// Commands lists the slash commands a work's agent has.
func (c *Client) Commands(id string) ([]api.Command, error) {
	var out []api.Command
	return out, c.do("GET", "/works/"+url.PathEscape(id)+"/commands", nil, &out)
}

// Chat returns a page of a work's chat: the newest limit items, or with
// after, the ones before that item.
func (c *Client) Chat(id, after string, limit int) (api.ChatPage, error) {
	q := url.Values{}
	if after != "" {
		q.Set("after", after)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var p api.ChatPage
	path := "/works/" + url.PathEscape(id) + "/chat"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	err := c.do("GET", path, nil, &p)
	return p, err
}

// Prompt returns the dialog a work's agent shows, empty when none.
func (c *Client) Prompt(id string) (api.Prompt, error) {
	var p api.Prompt
	err := c.do("GET", "/works/"+url.PathEscape(id)+"/prompt", nil, &p)
	return p, err
}

// Mode is the model a work's agent last answered with and the permission
// mode its screen shows.
func (c *Client) Mode(id string) (api.AgentState, error) {
	var st api.AgentState
	err := c.do("GET", "/works/"+url.PathEscape(id)+"/mode", nil, &st)
	return st, err
}

// Diff is what a work changed in each repo it has a worktree of.
func (c *Client) Diff(id string) (api.Diff, error) {
	var d api.Diff
	err := c.do("GET", "/works/"+url.PathEscape(id)+"/diff", nil, &d)
	return d, err
}

// SetPinned pins a work to the top of the list of works, or unpins it.
func (c *Client) SetPinned(id string, pinned bool) (api.Work, error) {
	var w api.Work
	return w, c.do("PATCH", "/works/"+url.PathEscape(id), api.Patch{Pinned: &pinned}, &w)
}

// Answer answers the dialog a work's agent shows, if it is still the one
// with a.Seen.
func (c *Client) Answer(id string, a api.Answer) error {
	return c.do("POST", "/works/"+url.PathEscape(id)+"/prompt", a, nil)
}

// History returns the records of completed works, most recent first.
func (c *Client) History() ([]api.Work, error) {
	var works []api.Work
	return works, c.do("GET", "/works?status="+api.StatusCompleted, nil, &works)
}

func (c *Client) Delete(id string, remove bool) error {
	q := ""
	if remove {
		q = "?remove=1"
	}
	return c.do("DELETE", "/works/"+url.PathEscape(id)+q, nil, nil)
}

func (c *Client) wsURL(path string) string {
	return "ws" + strings.TrimPrefix(c.Base, "http") + path
}

func (c *Client) dial(ctx context.Context, path string) (*websocket.Conn, error) {
	conn, _, err := websocket.Dial(ctx, c.wsURL(path), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}},
	})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(1 << 20)
	return conn, nil
}

// Events calls fn for every event until ctx ends or the stream breaks.
func (c *Client) Events(ctx context.Context, fn func(api.Event)) error {
	return c.events(ctx, "/events", fn)
}

// ChatEvents is Events with works' chat and prompt events too.
func (c *Client) ChatEvents(ctx context.Context, fn func(api.Event)) error {
	return c.events(ctx, "/events?chat=1", fn)
}

func (c *Client) events(ctx context.Context, path string, fn func(api.Event)) error {
	conn, err := c.dial(ctx, path)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	for {
		var ev api.Event
		if err := wsjson.Read(ctx, conn, &ev); err != nil {
			return err
		}
		fn(ev)
	}
}

// Screen opens a work's agent pane as a stream of frames (GET
// /works/{id}/screen), another machine's work included.
func (c *Client) Screen(ctx context.Context, id string) (*websocket.Conn, error) {
	conn, resp, err := websocket.Dial(ctx, c.wsURL("/works/"+url.PathEscape(id)+"/screen"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}},
	})
	if err != nil {
		if resp != nil && resp.Body != nil {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<12))
			if m := strings.TrimSpace(string(msg)); m != "" {
				return nil, errors.New(m)
			}
		}
		return nil, err
	}
	conn.SetReadLimit(8 << 20)
	return conn, nil
}

// OpenPR commits (when asked), pushes the work's branch of a repo and
// opens a PR from it: the app's Commit & PR.
func (c *Client) OpenPR(id string, req api.NewPR) (api.OpenedPR, error) {
	var pr api.OpenedPR
	err := c.do("POST", "/works/"+url.PathEscape(id)+"/prs", req, &pr)
	return pr, err
}

// Decide answers a waiting approval.
func (c *Client) Decide(approvalID string, approve bool) error {
	return c.do("POST", "/approvals/"+url.PathEscape(approvalID), api.Decision{Approve: approve}, nil)
}

// Repos lists the work dir's repos.
func (c *Client) Repos() ([]work.RepoRef, error) {
	var r []work.RepoRef
	err := c.do("GET", "/repos", nil, &r)
	return r, err
}

// Hook tells the daemon about one hook event of a work's lead agent.
func (c *Client) Hook(h api.Hook) error {
	return c.do("POST", "/hooks", h, nil)
}

// Guard asks the daemon about one tool call of a work's agent.
func (c *Client) Guard(g api.Guard) (api.GuardDecision, error) {
	var d api.GuardDecision
	err := c.do("POST", "/guard", g, &d)
	return d, err
}

// WebStatus says whether the web UI is served to other devices, with the
// links that sign a browser in.
func (c *Client) WebStatus() (api.WebStatus, error) {
	var st api.WebStatus
	err := c.do("GET", "/web", nil, &st)
	return st, err
}

// SetWeb turns the web UI for other devices on or off. Turning it on fails,
// with the status, when the daemon couldn't serve it.
func (c *Client) SetWeb(on bool) (api.WebStatus, error) {
	var st api.WebStatus
	if err := c.do("POST", "/web", api.SetWeb{Enabled: on}, &st); err != nil {
		return st, err
	}
	if on && st.Listening == "" && st.Error != "" {
		return st, errors.New(st.Error)
	}
	return st, nil
}

// Appearance is the machine's appearance mode and theme, with every theme.
func (c *Client) Appearance() (api.Appearance, error) {
	var a api.Appearance
	err := c.do("GET", "/appearance", nil, &a)
	return a, err
}

// SetAppearance changes the machine's appearance mode, theme or both.
func (c *Client) SetAppearance(req api.SetAppearance) (api.Appearance, error) {
	var a api.Appearance
	err := c.do("PUT", "/appearance", req, &a)
	return a, err
}

// LoginCode asks the daemon for a one-time code that signs a browser in to
// the web UI at /login?code=.
func (c *Client) LoginCode() (string, error) {
	var out struct {
		Code string `json:"code"`
	}
	err := c.do("POST", "/web/code", nil, &out)
	return out.Code, err
}

// Nodes lists the machines joined to this one.
func (c *Client) Nodes() ([]api.Node, error) {
	var out []api.Node
	err := c.do("GET", "/nodes", nil, &out)
	return out, err
}

// Invite makes a one-time code another machine joins this one with; a
// name ties it to that machine (see api.MakeInvite).
func (c *Client) Invite(name string) (api.NodeInvite, error) {
	var out api.NodeInvite
	err := c.do("POST", "/nodes/invite", api.MakeInvite{Name: name}, &out)
	return out, err
}

// RemoveNode forgets a joined machine by id or name.
func (c *Client) RemoveNode(idOrName string) error {
	return c.do("DELETE", "/nodes/"+url.PathEscape(idOrName), nil, nil)
}

// Remote says which main this machine joined, if any.
func (c *Client) Remote() (api.RemoteStatus, error) {
	var st api.RemoteStatus
	err := c.do("GET", "/remote", nil, &st)
	return st, err
}

// JoinMain joins this machine to a main with an invite code.
func (c *Client) JoinMain(req api.JoinMain) (api.RemoteStatus, error) {
	var st api.RemoteStatus
	err := c.do("POST", "/remote", req, &st)
	return st, err
}

// LeaveMain disconnects this machine from its main and forgets it.
func (c *Client) LeaveMain() error { return c.do("DELETE", "/remote", nil, nil) }

// Providers is GET /providers.
func (c *Client) Providers() ([]api.Provider, error) {
	var out []api.Provider
	err := c.do(http.MethodGet, "/providers", nil, &out)
	return out, err
}

// SetProviderKey is POST /providers/{name}: the daemon checks the key and
// saves it when it works.
func (c *Client) SetProviderKey(name, key string) (api.Provider, error) {
	var out api.Provider
	err := c.do(http.MethodPost, "/providers/"+url.PathEscape(name), api.SetProviderKey{Key: key}, &out)
	return out, err
}

// RemoveProviderKey is DELETE /providers/{name}.
func (c *Client) RemoveProviderKey(name string) (api.Provider, error) {
	var out api.Provider
	err := c.do(http.MethodDelete, "/providers/"+url.PathEscape(name), nil, &out)
	return out, err
}

// AWSSettings is GET /providers/aws: the saved profile and where
// machines go (empty when AWS isn't set up).
func (c *Client) AWSSettings() (api.AWSSettings, error) {
	var out api.AWSSettings
	err := c.do(http.MethodGet, "/providers/aws", nil, &out)
	return out, err
}

// SetAWS is PUT /providers/aws: the daemon checks the profile signs in
// and saves the settings.
func (c *Client) SetAWS(set api.AWSSettings) (api.Provider, error) {
	var out api.Provider
	err := c.do(http.MethodPut, "/providers/aws", set, &out)
	return out, err
}

// AWSProfiles is GET /providers/aws/profiles.
func (c *Client) AWSProfiles() ([]api.AWSProfile, error) {
	var out []api.AWSProfile
	err := c.do(http.MethodGet, "/providers/aws/profiles", nil, &out)
	return out, err
}

// AWSSignIn is POST /providers/aws/signin: opens AWS login or SSO for the profile.
func (c *Client) AWSSignIn(profile string) (api.AWSSignInStarted, error) {
	var out api.AWSSignInStarted
	err := c.doLong(http.MethodPost, "/providers/aws/signin", api.AWSSignIn{Profile: profile}, &out)
	return out, err
}

// AWSSetupSSO is POST /providers/aws/sso.
func (c *Client) AWSSetupSSO(req api.AWSSSOSetup) (api.AWSProfile, error) {
	var out api.AWSProfile
	err := c.doLong(http.MethodPost, "/providers/aws/sso", req, &out)
	return out, err
}

// AWSPasteKeys is POST /providers/aws/keys.
func (c *Client) AWSPasteKeys(req api.AWSKeys) (api.AWSProfile, error) {
	var out api.AWSProfile
	err := c.do(http.MethodPost, "/providers/aws/keys", req, &out)
	return out, err
}

// AWSCheck is POST /providers/aws/check.
func (c *Client) AWSCheck(set api.AWSSettings) (api.AWSIdentity, error) {
	var out api.AWSIdentity
	err := c.do(http.MethodPost, "/providers/aws/check", set, &out)
	return out, err
}

// AWSPermissions is POST /providers/aws/perms.
func (c *Client) AWSPermissions(set api.AWSSettings) (api.AWSPermReport, error) {
	var out api.AWSPermReport
	err := c.do(http.MethodPost, "/providers/aws/perms", set, &out)
	return out, err
}

// AWSNetworks is GET /providers/aws/networks.
func (c *Client) AWSNetworks(profile, region string) ([]api.AWSVPC, error) {
	var out []api.AWSVPC
	q := url.Values{"profile": {profile}, "region": {region}}
	err := c.do(http.MethodGet, "/providers/aws/networks?"+q.Encode(), nil, &out)
	return out, err
}

// ScanRepos is GET /machines/scan.
func (c *Client) ScanRepos(repos []string) (api.ScanResult, error) {
	var out api.ScanResult
	err := c.do(http.MethodGet, "/machines/scan?repos="+url.QueryEscape(strings.Join(repos, ",")), nil, &out)
	return out, err
}

// NewMachine is POST /machines/new.
func (c *Client) NewMachine(req api.NewMachine) (api.CloudBox, error) {
	var out api.CloudBox
	err := c.doLong(http.MethodPost, "/machines/new", req, &out)
	return out, err
}

// CloudMachine starts, stops or deletes a cloud machine: action is start,
// stop or delete.
func (c *Client) CloudMachine(provider, id, action string) error {
	path := "/machines/cloud/" + url.PathEscape(provider) + "/" + url.PathEscape(id)
	if action == "delete" {
		return c.doLong(http.MethodDelete, path, nil, nil)
	}
	return c.doLong(http.MethodPost, path+"/"+action, nil, nil)
}

// Machines is GET /machines: this machine, joined ones and cloud ones.
func (c *Client) Machines() ([]api.Machine, error) {
	var out []api.Machine
	err := c.do(http.MethodGet, "/machines", nil, &out)
	return out, err
}

// SetBuildBox sends a work's heavy commands to a build box, or (nil) back
// to this Mac.
func (c *Client) SetBuildBox(id string, b *api.BuildBox) (api.Work, error) {
	if b == nil {
		b = &api.BuildBox{}
	}
	var w api.Work
	return w, c.do("PATCH", "/works/"+url.PathEscape(id), api.Patch{BuildBox: b}, &w)
}

// PrepareBox gets a work's build box ready for a command. Without wait, a
// box that has to be woken first answers at once with waking set (the
// daemon starts it meanwhile), so the caller can say so before it waits.
func (c *Client) PrepareBox(id string, wait bool) (p api.BoxPrepare, waking bool, err error) {
	path := "/works/" + url.PathEscape(id) + "/box/prepare"
	if wait {
		path += "?wait=1"
	}
	err = c.doLong("POST", path, nil, &p)
	return p, err == nil && !wait && !p.Local && p.Alias == "", err
}

// BoxProgress is what a work's next box command is waiting for (the sync's
// progress), or "".
func (c *Client) BoxProgress(id string) (string, error) {
	var out struct {
		Note string `json:"note"`
	}
	err := c.do("GET", "/works/"+url.PathEscape(id)+"/box/progress", nil, &out)
	return out.Note, err
}

// RenewBox tells the daemon a command's run on a work's box still runs,
// so it keeps holding the box.
func (c *Client) RenewBox(id, run string) error {
	return c.do("POST", "/works/"+url.PathEscape(id)+"/box/alive", api.BoxDone{Run: run}, nil)
}

// DoneBox ends a command's run on a work's box.
func (c *Client) DoneBox(id, run string) error {
	return c.do("POST", "/works/"+url.PathEscape(id)+"/box/done", api.BoxDone{Run: run}, nil)
}

// BoxLook reads a file, lists files or searches them on a work's build box.
func (c *Client) BoxLook(id string, req api.BoxLook) (api.BoxLooked, error) {
	var out api.BoxLooked
	err := c.do("POST", "/works/"+url.PathEscape(id)+"/box/look", req, &out)
	return out, err
}

// BoxCommands is GET /build-box/commands.
func (c *Client) BoxCommands() (api.BoxCommands, error) {
	var out api.BoxCommands
	err := c.do(http.MethodGet, "/build-box/commands", nil, &out)
	return out, err
}

// SetBoxCommands is POST /build-box/commands.
func (c *Client) SetBoxCommands(req api.SetBoxCommands) (api.BoxCommands, error) {
	var out api.BoxCommands
	err := c.do(http.MethodPost, "/build-box/commands", req, &out)
	return out, err
}

// ResizeBox is POST /machines/cloud/{provider}/{id}/resize: a new box of
// that size takes the old one's place, in the background.
func (c *Client) ResizeBox(provider, id string, req api.ResizeBox) error {
	return c.doLong(http.MethodPost, "/machines/cloud/"+url.PathEscape(provider)+"/"+url.PathEscape(id)+"/resize", req, nil)
}

// UpdateNode is POST /nodes/{id}/update: the joined machine runs its own
// `lasagna update`, in the background.
func (c *Client) UpdateNode(idOrName string) (api.Node, error) {
	var out api.Node
	err := c.doLong(http.MethodPost, "/nodes/"+url.PathEscape(idOrName)+"/update", nil, &out)
	return out, err
}

// UpdateNodes is POST /nodes/update-all: every joined machine that is
// behind and can be updated from here.
func (c *Client) UpdateNodes() ([]api.Node, error) {
	var out []api.Node
	err := c.doLong(http.MethodPost, "/nodes/update-all", nil, &out)
	return out, err
}

// MoveWork is POST /works/{id}/move: the work moves to the named machine
// (replacing branches there with unpushed commits, when replace), and this
// is it there with the backups made of those branches.
func (c *Client) MoveWork(id, machine string, replace bool) (api.Moved, error) {
	var out api.Moved
	err := c.doLong(http.MethodPost, "/works/"+url.PathEscape(id)+"/move", api.MoveWork{Machine: machine, Replace: replace}, &out)
	return out, err
}

// MoveCheck is POST /works/{id}/move/check: what would stop the work
// moving to the named machine, before anything happens.
func (c *Client) MoveCheck(id, machine string) (api.MoveCheck, error) {
	var out api.MoveCheck
	err := c.do(http.MethodPost, "/works/"+url.PathEscape(id)+"/move/check", api.MoveWork{Machine: machine}, &out)
	return out, err
}

// AgentMove is POST /works/{id}/move/agent: the work's agent asks to move
// it to the named machine (empty lists the machines). It waits for the
// user's answer, as OpenPR does.
func (c *Client) AgentMove(id string, req api.AgentMove) (api.AgentMoved, error) {
	var out api.AgentMoved
	err := c.doLong(http.MethodPost, "/works/"+url.PathEscape(id)+"/move/agent", req, &out)
	return out, err
}

// CancelMove is POST /works/{id}/move/cancel: an approved move waiting for
// the work's agent to finish its turn doesn't happen.
func (c *Client) CancelMove(id string) error {
	return c.do(http.MethodPost, "/works/"+url.PathEscape(id)+"/move/cancel", nil, nil)
}

// Workflows lists the rules, each with its latest firing.
func (c *Client) Workflows() (api.WorkflowList, error) {
	var l api.WorkflowList
	err := c.do("GET", "/workflows", nil, &l)
	return l, err
}

// ParseWorkflow turns a sentence into a draft rule.
func (c *Client) ParseWorkflow(sentence string) (api.WorkflowDraft, error) {
	var d api.WorkflowDraft
	err := c.do("POST", "/workflows/parse", api.ParseWorkflow{Sentence: sentence}, &d)
	return d, err
}

// SaveWorkflow saves a new rule (no id) or changes one.
func (c *Client) SaveWorkflow(w api.Workflow) (api.Workflow, error) {
	var out api.Workflow
	if w.ID == "" {
		err := c.do("POST", "/workflows", w, &out)
		return out, err
	}
	err := c.do("PUT", "/workflows/"+url.PathEscape(w.ID), w, &out)
	return out, err
}

// SetWorkflowOn turns a rule on or off, by id or name.
func (c *Client) SetWorkflowOn(idOrName string, on bool) (api.Workflow, error) {
	var out api.Workflow
	err := c.do("PATCH", "/workflows/"+url.PathEscape(idOrName), api.SetWorkflowOn{On: on}, &out)
	return out, err
}

// DeleteWorkflow removes a rule, by id or name.
func (c *Client) DeleteWorkflow(idOrName string) error {
	return c.do("DELETE", "/workflows/"+url.PathEscape(idOrName), nil, nil)
}

// ProblemsError is a workflow the daemon wouldn't save, and why.
type ProblemsError struct{ Problems []string }

func (e *ProblemsError) Error() string { return strings.Join(e.Problems, "; ") }

// Teammates lists the teammates' profiles, with any build's progress.
func (c *Client) Teammates() (api.TeammateList, error) {
	var l api.TeammateList
	err := c.do("GET", "/teammates", nil, &l)
	return l, err
}

// LookUpTeammate says who a GitHub login is and where they're active in
// the repos Lasagna knows.
func (c *Client) LookUpTeammate(login, since string) (api.TeammateLookup, error) {
	var l api.TeammateLookup
	q := url.Values{"login": {login}}
	if since != "" {
		q.Set("since", since)
	}
	err := c.do("GET", "/teammates/lookup?"+q.Encode(), nil, &l)
	return l, err
}

// AddTeammate saves a new teammate and starts building their profile.
func (c *Client) AddTeammate(req api.AddTeammate) (api.Teammate, error) {
	var t api.Teammate
	err := c.do("POST", "/teammates", req, &t)
	return t, err
}

// Teammate is one teammate's profile.
func (c *Client) Teammate(login string) (api.Teammate, error) {
	var t api.Teammate
	err := c.do("GET", "/teammates/"+url.PathEscape(login), nil, &t)
	return t, err
}

// RefreshTeammate builds a profile again, with what req changes in what
// it learns from saved first. A zero req keeps the saved settings.
func (c *Client) RefreshTeammate(login string, req api.RefreshTeammate) (api.Teammate, error) {
	var t api.Teammate
	err := c.do("POST", "/teammates/"+url.PathEscape(login)+"/refresh", req, &t)
	return t, err
}

// StopTeammate stops a profile's build.
func (c *Client) StopTeammate(login string) error {
	return c.do("POST", "/teammates/"+url.PathEscape(login)+"/stop", nil, nil)
}

// RemoveTeammate deletes a teammate's profile.
func (c *Client) RemoveTeammate(login string) error {
	return c.do("DELETE", "/teammates/"+url.PathEscape(login), nil, nil)
}

// EditTeammate changes, adds or deletes a line of a profile.
func (c *Client) EditTeammate(login string, e api.ProfileEdit) (api.Teammate, error) {
	var t api.Teammate
	err := c.do("POST", "/teammates/"+url.PathEscape(login)+"/edits", e, &t)
	return t, err
}

// WorkReviewers is who will likely review a work.
func (c *Client) WorkReviewers(id string) (api.WorkReviewers, error) {
	var r api.WorkReviewers
	err := c.do("GET", "/works/"+url.PathEscape(id)+"/reviewers", nil, &r)
	return r, err
}

// SetWorkReviewer adds a teammate to a work's reviewers, or takes one off.
func (c *Client) SetWorkReviewer(id string, req api.SetReviewer) (api.WorkReviewers, error) {
	var r api.WorkReviewers
	err := c.do("POST", "/works/"+url.PathEscape(id)+"/reviewers", req, &r)
	return r, err
}

// StartPreReview starts a teammate's take on a work.
func (c *Client) StartPreReview(id string, req api.StartPreReview) (api.PreReview, error) {
	var p api.PreReview
	err := c.do("POST", "/works/"+url.PathEscape(id)+"/prereview", req, &p)
	return p, err
}

// PreReviews lists a work's teammate takes, oldest first.
func (c *Client) PreReviews(id string) ([]api.PreReview, error) {
	var l []api.PreReview
	err := c.do("GET", "/works/"+url.PathEscape(id)+"/prereviews", nil, &l)
	return l, err
}

// FixPreReview sends the checked findings of a take to the work's agent.
func (c *Client) FixPreReview(id, pid string, ids []string) (api.PreReview, error) {
	var p api.PreReview
	err := c.do("POST", "/works/"+url.PathEscape(id)+"/prereviews/"+url.PathEscape(pid)+"/fix", api.FixFindings{IDs: ids}, &p)
	return p, err
}

// DismissPreReview puts a take's card away.
func (c *Client) DismissPreReview(id, pid string) (api.PreReview, error) {
	var p api.PreReview
	err := c.do("POST", "/works/"+url.PathEscape(id)+"/prereviews/"+url.PathEscape(pid)+"/dismiss", nil, &p)
	return p, err
}

// Pairing is a work's pair and the items its tab shows.
func (c *Client) Pairing(id string) (api.Pairing, error) {
	var p api.Pairing
	err := c.do("GET", "/works/"+url.PathEscape(id)+"/pair", nil, &p)
	return p, err
}

// StartPair starts a teammate pairing on a work, or changes how chatty
// they are.
func (c *Client) StartPair(id string, req api.StartPair) (api.Pairing, error) {
	var p api.Pairing
	err := c.do("POST", "/works/"+url.PathEscape(id)+"/pair", req, &p)
	return p, err
}

// EndPair takes the pair off a work.
func (c *Client) EndPair(id string) (api.Pairing, error) {
	var p api.Pairing
	err := c.do("DELETE", "/works/"+url.PathEscape(id)+"/pair", nil, &p)
	return p, err
}

// AskTeammate puts a question to a work's pair (or, from the composer, a
// teammate). The agent's question waits for the answer.
func (c *Client) AskTeammate(id string, req api.AskPair) (api.PairItem, error) {
	var it api.PairItem
	err := c.do("POST", "/works/"+url.PathEscape(id)+"/pair/ask", req, &it)
	return it, err
}
