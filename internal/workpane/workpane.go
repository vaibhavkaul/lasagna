// Package workpane is the right-hand pane of a work's window: the work's
// summary, its tickets, repos, PRs, docs and images, kept live from the
// daemon's events.
package workpane

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/dialog"
	"github.com/vaibhavkaul/lasagna/internal/rail"
)

var (
	headStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("11"))
	sectStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	cursorStyle = lipgloss.NewStyle().Reverse(true)
	goodStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	badStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	waitStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	errStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	askStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color("214"))
	boxStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("37"))
)

type eventMsg api.Event
type errMsg string

// Model is the pane's state.
type Model struct {
	id     string
	works  []api.Work
	cursor int
	width  int
	// height is the pane's height. The view never draws more lines than
	// this: a view taller than its pane leaves stale lines behind.
	height int
	err    string
	exe    string
	// confirm is the number of the doc waiting for y/n before it is
	// removed; 0 means none. confirmPR is the PR waiting to be removed
	// from the work, or "".
	confirm   int
	confirmPR string
	// confirmStart is the queued related work waiting for y/n before it is
	// started and shown, or "".
	confirmStart string
	// remove forgets a doc; nil means the daemon's API.
	remove func(id string, n int) error
	// unlink removes a PR from the work; nil means the daemon's API.
	unlink func(id, url string) error
	// switchTo shows a related work (starting it first when start); nil
	// means the daemon's API and tmux.
	switchTo func(id string, start bool) error
	// decide answers an approval; nil means the daemon's API.
	decide func(approvalID string, approve bool) error
	// decideRun runs an ask-first workflow now or skips it; nil means the
	// daemon's API.
	decideRun func(workID, runID string, run bool) error
	// openURL opens a link in the browser or app for it; nil means the
	// system's open command. Tests replace it.
	openURL func(url string)
	// popup is a pane opened over the others for one work: q or esc closes
	// it.
	popup bool
	// info is the work's agent model and mode and its changes per repo, as
	// last read; infoFor is the work it was read for.
	info    agentInfo
	infoFor string
	// readInfo reads them; nil means the daemon's API. Tests replace it.
	readInfo func(id string) agentInfo
	// box is what the work's build box is doing for it, from "box"
	// events, and boxNote what its next command waits for (the sync's
	// progress), read on each of them.
	box     api.BoxActivity
	boxNote string
	// readNote reads boxNote; nil means the daemon's API. Tests replace it.
	readNote func(id string) string
	// popupFn opens a lasagna dialog over the panes; nil means
	// rail.Popup. Tests replace it.
	popupFn func(height int, args ...string)
}

// agentInfo is what the pane shows beside the work's own data: the agent's
// model and permission mode, and what it changed in each repo. For a work
// that builds on a box: the box's state, the ports forwarded from it, and
// where its recent heavy commands ran.
type agentInfo struct {
	state    api.AgentState
	diff     map[string]api.RepoDiff
	boxState string
	ports    []api.BoxPort
	cmds     []boxCmd
	// take is the work's latest teammate take that isn't dismissed.
	take *api.PreReview
}

// takeTick reads the info again while a teammate take runs.
type takeTick struct{ id string }

// latestTake is the newest take that wasn't dismissed.
func latestTake(list []api.PreReview) *api.PreReview {
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].State != api.PreReviewDismissed {
			p := list[i]
			return &p
		}
	}
	return nil
}

// takeStage is "on the plan", "on the changes", "on PR #815".
func takeStage(p api.PreReview) string {
	switch p.Stage {
	case api.TakePlan:
		return "on the plan"
	case api.TakeMessage:
		return "on a message"
	case api.TakePR:
		return fmt.Sprintf("on PR #%d", p.PR)
	case api.TakeChanges:
		return "on the changes"
	}
	return ""
}

// takeLines is a take as the pane shows it: who, on what, its state, and
// up to five findings.
func takeLines(p api.PreReview) (title string, lines []string) {
	name := p.Name
	if f := strings.Fields(name); len(f) > 0 {
		name = f[0]
	} else {
		name = p.Login
	}
	title = strings.TrimSpace(name + "'s take " + takeStage(p))
	switch p.State {
	case api.PreReviewRunning:
		return title, []string{"reading..."}
	case api.PreReviewFailed:
		return title, []string{"failed: " + p.Error}
	}
	if len(p.Findings) == 0 {
		lines = append(lines, "nothing they'd likely say")
	}
	for i, f := range p.Findings {
		if i == 5 {
			lines = append(lines, fmt.Sprintf("and %d more", len(p.Findings)-5))
			break
		}
		where := f.File
		if f.Line > 0 {
			where = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		if where != "" {
			where += "  "
		}
		lines = append(lines, where+f.Say)
	}
	if p.State == api.PreReviewFixing {
		lines = append(lines, sentLine(len(p.Fixed), p.Delivery))
	}
	return title, lines
}

// sentLine says how sending n findings to the agent went: on their way,
// in (its transcript shows them), or not, and why.
func sentLine(n int, d *api.DeliveryStatus) string {
	switch {
	case d != nil && d.State == api.DeliverySending:
		return fmt.Sprintf("sending %d to the agent...", n)
	case d != nil && d.State == api.DeliveryFailed:
		return "didn't reach the agent: " + d.Error
	}
	return fmt.Sprintf("sent %d to the agent", n)
}

// boxCmd is a heavy command the work's agent ran: on its box (box set),
// or on this Mac with why (local set).
type boxCmd struct {
	command string
	box     string
	local   string
	running bool
}

type noteMsg struct {
	id, note string
}

// recentCmds is how many of a work's latest heavy commands the pane shows.
const recentCmds = 3

// boxCmds finds the latest heavy commands in a work's chat: the ones the
// daemon routed to its box, or ran on this Mac instead and said why.
func boxCmds(items []api.ChatItem) []boxCmd {
	var out []boxCmd
	var add func(c api.ChatCall)
	add = func(c api.ChatCall) {
		if c.Box != "" || c.Local != "" {
			out = append(out, boxCmd{command: unwrapBoxExec(c.Summary), box: c.Box, local: c.Local, running: c.Running})
		}
		if c.Agent != nil {
			for _, sub := range c.Agent.Calls {
				add(sub)
			}
		}
	}
	for _, it := range items {
		for _, c := range it.Calls {
			add(c)
		}
	}
	if len(out) > recentCmds {
		out = out[len(out)-recentCmds:]
	}
	return out
}

// unwrapBoxExec is the command inside "lasagna box exec --work <id> --
// '<command>'", the way the guard rewrites a heavy command; anything else
// is as it is.
func unwrapBoxExec(cmd string) string {
	const prefix = "lasagna box exec "
	i := strings.Index(cmd, " -- ")
	if !strings.HasPrefix(cmd, prefix) || i < 0 {
		return cmd
	}
	rest := strings.TrimSpace(cmd[i+4:])
	if len(rest) >= 2 && rest[0] == '\'' && rest[len(rest)-1] == '\'' {
		parts := strings.Split(rest[1:len(rest)-1], `'\''`)
		for _, p := range parts {
			if strings.Contains(p, "'") {
				return rest
			}
		}
		return strings.Join(parts, "'")
	}
	return rest
}

// fetchNote reads what the work's next box command waits for.
func (m Model) fetchNote(id string) tea.Cmd {
	read := m.readNote
	return func() tea.Msg {
		if read != nil {
			return noteMsg{id, read(id)}
		}
		c, err := client.Local()
		if err != nil {
			return nil
		}
		note, _ := c.BoxProgress(id)
		return noteMsg{id, note}
	}
}

type infoMsg struct {
	id   string
	info agentInfo
}

// fetchInfo reads the work's agent state and changes off the UI's thread.
func (m Model) fetchInfo(id string) tea.Cmd {
	if id == "" {
		return nil
	}
	read := m.readInfo
	return func() tea.Msg {
		if read != nil {
			return infoMsg{id, read(id)}
		}
		c, err := client.Local()
		if err != nil {
			return nil
		}
		var in agentInfo
		in.state, _ = c.Mode(id)
		if list, err := c.PreReviews(id); err == nil {
			in.take = latestTake(list)
		}
		if d, err := c.Diff(id); err == nil {
			in.diff = map[string]api.RepoDiff{}
			for _, r := range d.Repos {
				in.diff[r.Repo] = r
			}
		}
		if w, err := c.Get(id); err == nil && w.BuildBox != nil && w.BuildBox.ID != "" {
			if ms, err := c.Machines(); err == nil {
				for _, mc := range ms {
					if mc.Cloud != nil && mc.Cloud.ID == w.BuildBox.ID {
						in.boxState = dialog.BoxState(*mc.Cloud)
						if mc.Cloud.Sync != nil {
							in.ports = mc.Cloud.Sync.Ports
						}
					}
				}
			}
			if page, err := c.Chat(id, "", 60); err == nil {
				in.cmds = boxCmds(page.Items)
			}
		}
		return infoMsg{id, in}
	}
}

// modelName is a model id as people say it: "claude-opus-5-5" is "Opus 5.5".
func modelName(m string) string {
	if i := strings.Index(m, "["); i >= 0 {
		m = m[:i]
	}
	parts := strings.Split(m, "-")
	if len(parts) > 0 && parts[0] == "claude" {
		parts = parts[1:]
	}
	if n := len(parts); n > 0 && len(parts[n-1]) == 8 && strings.Trim(parts[n-1], "0123456789") == "" {
		parts = parts[:n-1]
	}
	if len(parts) == 0 || parts[0] == "" {
		return m
	}
	var ver []string
	for _, p := range parts[1:] {
		if p != "" && strings.Trim(p, "0123456789") == "" {
			ver = append(ver, p)
		}
	}
	name := strings.ToUpper(parts[0][:1]) + parts[0][1:]
	if len(ver) > 0 {
		name += " " + strings.Join(ver, ".")
	}
	return name
}

var modeNames = map[string]string{
	api.ModeDefault: "default mode", api.ModeAcceptEdits: "accept edits", api.ModePlan: "plan mode",
	api.ModeAuto: "auto mode", api.ModeBypass: "bypass permissions",
}

// link is something in the pane the cursor can rest on: what `o` opens, or
// an approval `y` and `n` answer. doc is the number of the work's doc it
// is, or 0; approval is the approval's id, or "".
type link struct {
	label    string
	url      string
	doc      int
	approval string
	// pr marks a pull request row: d removes it from the work, whether it
	// was linked by address or found from one of the work's branches.
	pr bool
	// work is a related work's id: Enter or o shows it.
	work   string
	queued bool
}

// related lists the work this one was spun off from, then the works spun
// off from it.
func (m Model) related(w api.Work) (parent *api.Work, children []api.Work) {
	for i := range m.works {
		o := m.works[i]
		switch {
		case o.ID == w.ParentID:
			parent = &m.works[i]
		case o.ParentID == w.ID:
			children = append(children, o)
		}
	}
	return parent, children
}

// allLinks is links with the ports forwarded from the work's box after its
// tickets, then the related works, in the order they're drawn.
func (m Model) allLinks(w api.Work) []link {
	out := links(w)
	if ports := m.ports(w); len(ports) > 0 {
		at := len(w.Approvals) + len(w.Tickets)
		var pl []link
		for _, p := range ports {
			pl = append(pl, link{label: fmt.Sprintf("localhost:%d", p.Local), url: fmt.Sprintf("http://localhost:%d", p.Local)})
		}
		out = append(out[:at], append(pl, out[at:]...)...)
	}
	parent, children := m.related(w)
	if parent != nil {
		out = append(out, link{label: parent.Summary, work: parent.ID, queued: parent.Status == api.StatusQueued})
	}
	for _, c := range children {
		out = append(out, link{label: c.Summary, work: c.ID, queued: c.Status == api.StatusQueued})
	}
	return out
}

// linkedPRs are a work's linked PRs that its branches didn't already find.
func linkedPRs(w api.Work) []api.PR {
	seen := map[string]bool{}
	for _, r := range w.Repos {
		for _, p := range r.PRs {
			seen[p.URL] = true
		}
	}
	var out []api.PR
	for _, p := range w.LinkedPRs {
		if !seen[p.URL] {
			out = append(out, p)
		}
	}
	return out
}

// prRow is one PR as the pane draws it: the repo's short name, and whether
// it was linked by address rather than found from one of the work's branches.
type prRow struct {
	name   string
	pr     api.PR
	linked bool
}

// prRank orders PRs by what they need from you: open ones that are failing
// or have changes requested first, then other open ones, drafts, and last
// the merged and closed ones, which need nothing.
func prRank(p api.PR) int {
	switch {
	case p.State == "MERGED":
		return 3
	case p.State == "CLOSED":
		return 4
	case p.Draft:
		return 2
	case p.CI == "failing" || p.Review == "CHANGES_REQUESTED":
		return 0
	}
	return 1
}

// prRows lists a work's PRs, its branches' and the ones linked to it, in the
// order they're drawn and selected.
func prRows(w api.Work) []prRow {
	var rows []prRow
	for _, r := range w.Repos {
		for _, p := range r.PRs {
			rows = append(rows, prRow{name: r.Name, pr: p})
		}
	}
	for _, p := range linkedPRs(w) {
		name := p.Repo
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		rows = append(rows, prRow{name: name, pr: p, linked: true})
	}
	// Grouped by repo: a repo goes where its most urgent PR would, so repos
	// with nothing left to do sink to the bottom. Ties keep the order the
	// repos were found in; inside a repo, PRs go most urgent first.
	urgency := map[string]int{}
	for _, r := range rows {
		if u, ok := urgency[r.name]; !ok || prRank(r.pr) < u {
			urgency[r.name] = prRank(r.pr)
		}
	}
	first := map[string]int{}
	for i, r := range rows {
		if _, ok := first[r.name]; !ok {
			first[r.name] = i
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.name != b.name {
			if urgency[a.name] != urgency[b.name] {
				return urgency[a.name] < urgency[b.name]
			}
			return first[a.name] < first[b.name]
		}
		return prRank(a.pr) < prRank(b.pr)
	})
	return rows
}

// ports are the ports forwarded from the work's box, as last read.
func (m Model) ports(w api.Work) []api.BoxPort {
	if m.infoFor != w.ID || rail.BoxName(w) == "" {
		return nil
	}
	return m.info.ports
}

func (m Model) work() (api.Work, bool) {
	for _, w := range m.works {
		if w.ID == m.id {
			return w, true
		}
	}
	return api.Work{}, false
}

// links lists the work's openable things in the order they're drawn. An
// attachment opens as the file in the work's folder: the pane runs on the
// node that holds it.
func links(w api.Work) []link {
	var out []link
	for _, a := range w.Approvals {
		out = append(out, link{label: a.Summary, approval: a.ID})
	}
	for _, t := range w.Tickets {
		out = append(out, link{label: t.Key, url: t.URL})
	}
	for _, r := range prRows(w) {
		out = append(out, link{label: fmt.Sprintf("%s#%d", r.name, r.pr.Number), url: r.pr.URL, pr: true})
	}
	for _, l := range w.Links {
		out = append(out, link{label: l.Title, url: l.URL, doc: l.N})
	}
	for _, a := range w.Attachments {
		// Another machine's files open there, not here.
		u := ""
		if w.Node == "" {
			u = filepath.Join(w.Folder, a.Path)
		}
		out = append(out, link{label: a.Path, url: u})
	}
	return out
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		// Redraw from a clear screen: lines drawn at the old size would
		// otherwise stay below the new frame.
		return m, tea.ClearScreen
	case eventMsg:
		if ev := api.Event(msg); ev.Type == "appearance" {
			if ev.Appearance != nil {
				applyTheme(ev.Appearance.Theme)
			}
			return m, tea.ClearScreen
		}
		if ev := api.Event(msg); ev.Type == "box" {
			if ev.ID != m.id || ev.BoxActivity == nil {
				return m, nil
			}
			was := m.box
			m.box = *ev.BoxActivity
			cmds := []tea.Cmd{m.fetchNote(m.id)}
			if (was.Running > 0 || was.Waking) && m.box.Running == 0 && !m.box.Waking {
				// A command finished: read where it ran.
				cmds = append(cmds, m.fetchInfo(m.id))
			}
			return m, tea.Batch(cmds...)
		}
		before, _ := m.work()
		m.works = rail.Apply(m.works, api.Event(msg))
		m.err = ""
		// The model, mode and changes are read again when the work's status
		// changes, when it moves to another build box, and when the pane
		// first hears of it.
		ev := api.Event(msg)
		if w, ok := m.work(); ok && !w.Offline && (ev.Type == "snapshot" || ev.ID == w.ID || (ev.Work != nil && ev.Work.ID == w.ID)) &&
			(ev.Type != "updated" || m.infoFor != w.ID || rail.BoxName(before) != rail.BoxName(w)) {
			return m, m.fetchInfo(w.ID)
		}
	case infoMsg:
		if w, ok := m.work(); ok && w.ID == msg.id {
			m.info, m.infoFor = msg.info, msg.id
			if t := msg.info.take; t != nil && t.State == api.PreReviewRunning {
				id := msg.id
				return m, tea.Tick(3*time.Second, func(time.Time) tea.Msg { return takeTick{id} })
			}
		}
	case takeTick:
		if msg.id == m.infoFor {
			return m, m.fetchInfo(msg.id)
		}
	case noteMsg:
		if msg.id == m.id {
			m.boxNote = msg.note
		}
	case errMsg:
		m.err = string(msg)
	case tea.MouseMsg:
		switch {
		case msg.Button == tea.MouseButtonWheelUp:
			return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
		case msg.Button == tea.MouseButtonWheelDown:
			return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
		case msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
			i, ok := m.itemAt(msg.Y)
			if !ok {
				return m, nil
			}
			// A click answers no pending y/n question: it moves on.
			m.confirm, m.confirmPR, m.confirmStart = 0, "", ""
			if i != m.cursor {
				// The first click selects the item.
				m.cursor = i
				return m, nil
			}
			// A click on the selected item opens it, as o does.
			return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
		}
	case tea.KeyMsg:
		if m.popup && (msg.String() == "q" || msg.String() == "esc") {
			return m, tea.Quit
		}
		w, ok := m.work()
		if !ok {
			return m, nil
		}
		if w.Offline {
			return m.readOnly(w, msg), nil
		}
		ls := m.allLinks(w)
		if m.confirmStart != "" {
			id := m.confirmStart
			m.confirmStart = ""
			if msg.String() == "y" {
				if err := m.show(id, true); err != nil {
					m.err = err.Error()
				}
			}
			return m, nil
		}
		if m.confirm != 0 {
			if msg.String() == "y" {
				if err := m.forget(w.ID, m.confirm); err != nil {
					m.err = err.Error()
				}
			}
			m.confirm = 0
			return m, nil
		}
		if m.confirmPR != "" {
			if msg.String() == "y" {
				if err := m.unlinkPR(w.ID, m.confirmPR); err != nil {
					m.err = err.Error()
				}
			}
			m.confirmPR = ""
			return m, nil
		}
		switch msg.String() {
		case "r", "s":
			// The oldest workflow waiting to run: r runs it now, s skips it.
			if len(w.WorkflowAsks) > 0 {
				if err := m.runWorkflow(w.ID, w.WorkflowAsks[0].ID, msg.String() == "r"); err != nil {
					m.err = err.Error()
				}
			}
		case "y", "n":
			// The selected approval, else the oldest one waiting.
			id := ""
			if m.cursor < len(ls) && ls[m.cursor].approval != "" {
				id = ls[m.cursor].approval
			} else if len(w.Approvals) > 0 {
				id = w.Approvals[0].ID
			}
			if id != "" {
				if err := m.answer(id, msg.String() == "y"); err != nil {
					m.err = err.Error()
				}
			}
		case "j", "down":
			if m.cursor < len(ls)-1 {
				m.cursor++
			}
		case "k", "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "o", "enter":
			if m.cursor < len(ls) && ls[m.cursor].work != "" {
				if ls[m.cursor].queued {
					m.confirmStart = ls[m.cursor].work
				} else if err := m.show(ls[m.cursor].work, false); err != nil {
					m.err = err.Error()
				}
				return m, nil
			}
			if m.cursor < len(ls) && ls[m.cursor].url != "" {
				if m.openURL != nil {
					m.openURL(ls[m.cursor].url)
				} else {
					open(ls[m.cursor].url)
				}
			}
		case "e":
			m.pop(14, "dialog", "edit", w.ID)
		case "a":
			m.pop(13, "dialog", "attach", w.ID)
		case "l":
			m.pop(14, "dialog", "link", w.ID)
		case "x":
			m.pop(20, "dialog", "complete", w.ID)
		case "b":
			if w.Node != "" {
				m.err = "build boxes for " + w.Node + "'s works are set on " + w.Node
			} else {
				m.pop(16, "dialog", "box", w.ID)
			}
		case "d":
			if m.cursor < len(ls) && ls[m.cursor].doc != 0 {
				m.confirm = ls[m.cursor].doc
			}
			if m.cursor < len(ls) && ls[m.cursor].pr {
				m.confirmPR = ls[m.cursor].url
			}
		}
	}
	return m, nil
}

func (m Model) pop(height int, args ...string) {
	if m.popupFn != nil {
		m.popupFn(height, args...)
		return
	}
	rail.Popup(m.exe, height, args...)
}

// readOnly handles a key on another machine's work while that machine is
// offline: moving, and opening its web links.
func (m Model) readOnly(w api.Work, msg tea.KeyMsg) Model {
	ls := m.allLinks(w)
	switch msg.String() {
	case "j", "down":
		if m.cursor < len(ls)-1 {
			m.cursor++
		}
	case "k", "up":
		if m.cursor > 0 {
			m.cursor--
		}
	case "o", "enter":
		if m.cursor < len(ls) && strings.HasPrefix(ls[m.cursor].url, "http") {
			if m.openURL != nil {
				m.openURL(ls[m.cursor].url)
			} else {
				open(ls[m.cursor].url)
			}
		}
	}
	return m
}

func (m Model) runWorkflow(workID, runID string, run bool) error {
	if m.decideRun != nil {
		return m.decideRun(workID, runID, run)
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	_, err = c.DecideRun(workID, runID, run)
	return err
}

func (m Model) answer(approvalID string, approve bool) error {
	if m.decide != nil {
		return m.decide(approvalID, approve)
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	return c.Decide(approvalID, approve)
}

func (m Model) forget(id string, n int) error {
	if m.remove != nil {
		return m.remove(id, n)
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	_, err = c.DeleteLink(id, n)
	return err
}

// show switches this client to a related work, starting it first when
// start (it was queued).
func (m Model) show(id string, start bool) error {
	if m.switchTo != nil {
		return m.switchTo(id, start)
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	if start {
		if _, err := c.Start(id); err != nil {
			return err
		}
	}
	w, err := c.Get(id)
	if err != nil {
		return err
	}
	session, err := c.SessionFor(w)
	if err != nil {
		return err
	}
	return rail.SwitchTo(session)
}

func (m Model) unlinkPR(id, url string) error {
	if m.unlink != nil {
		return m.unlink(id, url)
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	_, err = c.UnlinkPR(id, url)
	return err
}

// kindGlyph marks what kind of doc a link is.
func kindGlyph(kind string) string {
	switch kind {
	case api.LinkArtifact:
		return "◆"
	case api.LinkWiki:
		return "≡"
	case api.LinkDoc:
		return "▤"
	}
	return "↗"
}

func open(url string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	_ = exec.Command(name, url).Start()
}

// ciGlyph shows a PR's checks at a glance.
func ciGlyph(ci string) string {
	switch ci {
	case "passing":
		return goodStyle.Render("✓")
	case "failing":
		return badStyle.Render("✗")
	case "pending":
		return waitStyle.Render("●")
	}
	return dimStyle.Render("·")
}

func wrap(s string, width int) string {
	if width < 10 {
		width = 10
	}
	return lipgloss.NewStyle().Width(width).Render(s)
}

func (m Model) View() string { return m.render().text }

// rendered is the pane as drawn, with where each item's lines landed in the
// body, and which part of the body the window shows.
type rendered struct {
	text  string
	spans [][2]int // per item, its first and last body line
	win   window
}

func (m Model) render() rendered {
	width := m.width
	if width == 0 {
		width = 46
	}
	w, ok := m.work()
	if !ok {
		if m.err != "" {
			return rendered{text: errStyle.Render(m.err)}
		}
		return rendered{text: dimStyle.Render("waiting for the daemon…")}
	}
	var b strings.Builder
	b.WriteString(headStyle.Render("Work "+w.ID) + "\n")
	if w.Node != "" {
		where := "on " + w.Node
		if w.Offline {
			where += " · offline, as it last said"
		}
		b.WriteString(dimStyle.Render(wrap(where, width)) + "\n")
	}
	b.WriteString(wrap(w.Summary, width) + "\n")
	// The same colour and words as the work's card in the rail.
	b.WriteString(rail.StatusLine(w, width) + "\n")
	if w.Status == api.StatusNeedsInput && len(w.Approvals) == 0 && !w.Offline {
		// Claude's own dialog: it's answered where Claude runs.
		b.WriteString(waitStyle.Render(rail.Truncate("↳ answer it in Claude's pane", width)) + "\n")
	}
	if m.infoFor == w.ID && (m.info.state.Model != "" || m.info.state.Mode != "") {
		var parts []string
		if m.info.state.Model != "" {
			parts = append(parts, modelName(m.info.state.Model))
		}
		if name, ok := modeNames[m.info.state.Mode]; ok {
			parts = append(parts, name)
		}
		b.WriteString(dimStyle.Render(rail.Truncate(strings.Join(parts, " · "), width)) + "\n")
	}
	if w.Handoff != "" {
		lines := strings.Split(wrap("handoff: "+w.Handoff, width), "\n")
		if len(lines) > 4 {
			lines = append(lines[:3], rail.Truncate(lines[3], width-1)+"…")
		}
		b.WriteString(dimStyle.Render(strings.Join(lines, "\n")) + "\n")
	}

	n := 0 // index into links, to draw the cursor
	// The lines the selected item takes, so a pane too short for everything
	// can scroll to keep it in view. -1 means no item is selected.
	selFrom, selTo := -1, -1
	var spans [][2]int
	// item draws one selectable item: lead (indent and glyph), then text
	// wrapped to two lines under itself, highlighted when selected.
	item := func(lead, text string) string {
		selected := n == m.cursor
		n++
		var out strings.Builder
		indent := strings.Repeat(" ", lipgloss.Width(lead))
		lines := itemLines(text, width-lipgloss.Width(lead))
		// Callers write what's before the item to b before calling.
		from := strings.Count(b.String(), "\n")
		spans = append(spans, [2]int{from, from + len(lines) - 1})
		if selected {
			selFrom, selTo = from, from+len(lines)-1
		}
		for i, line := range lines {
			if selected {
				line = cursorStyle.Render(line)
			}
			if i == 0 {
				out.WriteString(lead + line + "\n")
			} else {
				out.WriteString(indent + line + "\n")
			}
		}
		return out.String()
	}

	if len(w.Approvals) > 0 {
		b.WriteString("\n" + askStyle.Render(" Needs your OK ") + "\n")
		for _, a := range w.Approvals {
			b.WriteString(item("  ", a.Summary))
		}
		if w.Offline {
			b.WriteString(waitStyle.Render("  answer it once "+w.Node+" is back") + "\n")
		} else {
			b.WriteString(waitStyle.Render("  y approve · n decline") + "\n")
		}
	}

	if len(w.WorkflowAsks) > 0 {
		b.WriteString("\n" + askStyle.Render(" Workflow wants to run ") + "\n")
		for _, r := range w.WorkflowAsks {
			b.WriteString(wrap("  "+r.RuleName+": "+r.Why, width) + "\n")
			for _, p := range r.Plan {
				b.WriteString(dimStyle.Render(indentWrap("will "+lowerFirst(p), width, "    ")) + "\n")
			}
		}
		if w.Offline {
			b.WriteString(waitStyle.Render("  answer it once "+w.Node+" is back") + "\n")
		} else {
			b.WriteString(waitStyle.Render("  r run now · s skip") + "\n")
		}
	}

	if t := m.info.take; t != nil && m.infoFor == w.ID {
		title, lines := takeLines(*t)
		b.WriteString("\n" + sectStyle.Render(title) + "\n")
		for _, l := range lines {
			b.WriteString(indentWrap(l, width, "  ") + "\n")
		}
		if t.State == api.PreReviewDone && len(t.Findings) > 0 {
			b.WriteString(dimStyle.Render("  send them to the agent from the app or the web UI") + "\n")
		}
	}

	b.WriteString("\n" + sectStyle.Render("Tickets") + "\n")
	if len(w.Tickets) == 0 {
		b.WriteString(dimStyle.Render("  none") + "\n")
	}
	for _, t := range w.Tickets {
		status := t.Status
		if status == "" {
			status = "?"
		}
		text := t.Key + " " + status
		if t.Checked != 0 {
			// The agent reported this status; say how old it is.
			text += " · " + ago(time.Since(time.Unix(t.Checked, 0)))
		}
		if t.Title != "" {
			text += " · " + t.Title
		}
		b.WriteString(item("  ", text))
	}

	b.WriteString("\n" + sectStyle.Render("Repos") + "\n")
	if len(w.Repos) == 0 {
		b.WriteString(dimStyle.Render("  none yet: the agent adds them") + "\n")
	}
	for _, r := range w.Repos {
		b.WriteString("  " + r.Name + "\n" + dimStyle.Render("    "+rail.Truncate(r.Branch, width-4)) + "\n")
		if m.infoFor == w.ID {
			if line := changesLine(m.info.diff[r.Name]); line != "" {
				b.WriteString(dimStyle.Render("    "+rail.Truncate(line, width-4)) + "\n")
			}
		}
	}

	if name := rail.BoxName(w); name != "" {
		b.WriteString("\n" + sectStyle.Render("Builds") + "\n")
		head := "▣ " + name
		if m.infoFor == w.ID && m.info.boxState != "" {
			head += " · " + m.info.boxState
		}
		b.WriteString("  " + boxStyle.Render(rail.Truncate(head, width-2)) + "\n")
		if line := activityLine(m.box); line != "" {
			b.WriteString("  " + rail.BoxStyle(m.box).Render(rail.Truncate(line, width-2)) + "\n")
		}
		if m.boxNote != "" {
			b.WriteString(dimStyle.Render(indentWrap(m.boxNote, width, "  ")) + "\n")
		}
		for _, p := range m.ports(w) {
			b.WriteString(item("  ⇄ ", fmt.Sprintf("localhost:%d", p.Local)))
		}
		if m.infoFor == w.ID {
			for _, c := range m.info.cmds {
				b.WriteString(cmdLine(c, width) + "\n")
			}
		}
	}

	rows := prRows(w)
	b.WriteString("\n" + sectStyle.Render("PRs") + dimStyle.Render(prCounts(rows)) + "\n")
	for i, r := range rows {
		if i == 0 || rows[i-1].name != r.name {
			b.WriteString("  " + repoStyle.Render(rail.Truncate(r.name, width-2)) + "\n")
		}
		b.WriteString(item("    "+prGlyph(r.pr)+" ", prText("", r.pr)))
		if r.pr.URL == m.confirmPR {
			b.WriteString(waitStyle.Render("    remove this PR from the work? y/n (the PR itself stays)") + "\n")
		}
	}
	if len(rows) == 0 {
		b.WriteString(dimStyle.Render("  none yet") + "\n")
	}
	if len(w.Links) > 0 {
		b.WriteString("\n" + sectStyle.Render("Docs") + "\n")
		for _, l := range w.Links {
			b.WriteString(item("  "+kindGlyph(l.Kind)+" ", l.Title))
			if l.N == m.confirm {
				b.WriteString(waitStyle.Render("    remove this doc? y/n") + "\n")
			}
		}
	}
	if len(w.Attachments) > 0 {
		b.WriteString("\n" + sectStyle.Render("Attachments") + "\n")
		for _, a := range w.Attachments {
			b.WriteString(item("  ", filepath.Base(a.Path)))
		}
	}
	if parent, children := m.related(w); parent != nil || len(children) > 0 {
		b.WriteString("\n" + sectStyle.Render("Related") + "\n")
		draw := func(lead string, o api.Work) {
			b.WriteString(item(lead, o.Summary+" "+rail.Label(o)))
			if o.ID == m.confirmStart {
				b.WriteString(waitStyle.Render("    start this work and show it? y/n") + "\n")
			}
		}
		if parent != nil {
			draw("  from ", *parent)
		}
		for _, c := range children {
			draw("  ↳ ", c)
		}
	}
	if w.Error != "" {
		b.WriteString("\n" + errStyle.Render(wrap(w.Error, width)) + "\n")
	}
	if m.err != "" {
		b.WriteString("\n" + errStyle.Render(m.err) + "\n")
	}
	keys := "j/k move · o open · e edit · a image · l link · b builds on · d remove · x complete"
	if w.Offline {
		keys = "j/k move · o open"
	}
	if m.popup {
		keys += " · q close"
	}
	help := dimStyle.Render(wrap(keys, width))
	text, win := fit(strings.TrimRight(b.String(), "\n"), help, m.height, selFrom, selTo)
	return rendered{text: text, spans: spans, win: win}
}

// itemAt is the item on screen line y, if a click there lands on one.
func (m Model) itemAt(y int) (int, bool) {
	r := m.render()
	line, ok := r.win.bodyLine(y)
	if !ok {
		return 0, false
	}
	for i, sp := range r.spans {
		if line >= sp[0] && line <= sp[1] {
			return i, true
		}
	}
	return 0, false
}

// window is the part of the body a short pane shows: from body line start,
// room lines, with "↑ more" over its first line when start > 0 and
// "↓ more" over its last when more is cut below. room 0 means the whole
// body shows.
type window struct {
	start, room, body int
}

// bodyLine maps a screen line to the body line drawn there, or false for a
// marker, the footer, or past the end.
func (w window) bodyLine(y int) (int, bool) {
	if y < 0 {
		return 0, false
	}
	if w.room == 0 {
		return y, y < w.body
	}
	if y >= w.room || (y == 0 && w.start > 0) || (y == w.room-1 && w.start+w.room < w.body) {
		return 0, false
	}
	return w.start + y, true
}

// fit returns body above footer in at most height lines. When the body
// doesn't fit, it shows a window of it that holds the selected lines
// (from..to; -1 when nothing is selected), and says what's cut off above
// and below. The footer always shows. A height of 0 means no limit.
func fit(body, footer string, height, from, to int) (string, window) {
	lines := strings.Split(body, "\n")
	foot := strings.Split(footer, "\n")
	room := height - len(foot) - 1 // a blank line between body and footer
	if height <= 0 || len(lines) <= room {
		return body + "\n\n" + footer, window{body: len(lines)}
	}
	if room < 3 {
		// Too short for a window with its markers: the footer goes first.
		return strings.Join(lines[:max(room+1, 0)], "\n"), window{room: max(room+1, 0), body: len(lines)}
	}
	start := 0
	if from >= 0 && to >= room-1 {
		// Scroll just far enough that the selection's last line is in view,
		// one row clear of the "more below" marker.
		start = min(to-room+2, len(lines)-room)
		start = min(start, from-1)
	}
	start = max(start, 0)
	shown := append([]string(nil), lines[start:min(start+room, len(lines))]...)
	if start > 0 {
		shown[0] = dimStyle.Render("  ↑ more")
	}
	if start+room < len(lines) {
		shown[len(shown)-1] = dimStyle.Render("  ↓ more")
	}
	return strings.Join(shown, "\n") + "\n\n" + footer, window{start: start, room: room, body: len(lines)}
}

// Run runs the pane for $LASAGNA_WORK until it is killed with its pane, or
// with a work's id, as a popup for that work that q closes.
func Run(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// The alternate screen redraws the pane in place. Drawn inline, a view
	// taller than the pane left its old header lines behind on each update.
	m := Model{id: os.Getenv("LASAGNA_WORK"), exe: exe}
	if len(args) > 0 {
		m.id, m.popup = args[0], true
	}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	go rail.SendAppearance(func(ev api.Event) { p.Send(eventMsg(ev)) })
	go rail.Follow(p, func(ev api.Event) tea.Msg { return eventMsg(ev) }, func(s string) tea.Msg { return errMsg(s) })
	_, err = p.Run()
	return err
}

// changesLine is a repo's changes in a line: "Changes +71 −2 · 2 uncommitted
// · 1 unpushed", or "" when there are none.
func changesLine(d api.RepoDiff) string {
	if d.Added == 0 && d.Removed == 0 && d.Uncommitted == 0 && d.Unpushed == 0 {
		return ""
	}
	line := fmt.Sprintf("Changes +%d −%d", d.Added, d.Removed)
	if d.Uncommitted > 0 {
		line += fmt.Sprintf(" · %d uncommitted", d.Uncommitted)
	}
	if d.Unpushed > 0 {
		line += fmt.Sprintf(" · %d unpushed", d.Unpushed)
	}
	return line
}

// itemLines wraps an item's text to at most two lines of width cells; a
// second line that had to be cut ends with ….
func itemLines(text string, width int) []string {
	width = max(width, 8)
	lines := strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	if len(lines) > 2 {
		last := []rune(lines[1])
		if len(last) >= width {
			last = last[:width-1]
		}
		lines = []string{lines[0], strings.TrimRight(string(last), " ") + "…"}
	}
	return lines
}

// applyTheme recolours the work pane, and the rail's pieces it draws, for
// the theme named id.
func applyTheme(id string) {
	rail.ApplyTheme(id)
	c := rail.Colors()
	headStyle = lipgloss.NewStyle().Bold(true).Foreground(rail.Color(c.Head))
	sectStyle = lipgloss.NewStyle().Bold(true).Foreground(rail.Color(c.Section))
	dimStyle = lipgloss.NewStyle().Foreground(rail.Color(c.Dim))
	goodStyle = lipgloss.NewStyle().Foreground(rail.Color(c.Good))
	badStyle = lipgloss.NewStyle().Foreground(rail.Color(c.Bad))
	waitStyle = lipgloss.NewStyle().Foreground(rail.Color(c.Wait))
	errStyle = lipgloss.NewStyle().Foreground(rail.Color(c.Bad))
	askStyle = lipgloss.NewStyle().Bold(true).Foreground(rail.Color(c.AskFG)).Background(rail.Color(c.AskBG))
	if c.AskReverse {
		askStyle = lipgloss.NewStyle().Bold(true).Foreground(rail.Color(c.AskBG)).Reverse(true)
	}
	boxStyle = lipgloss.NewStyle().Foreground(rail.Color(c.Box))
	mergedStyle = lipgloss.NewStyle().Foreground(rail.Color(c.Merged)).Bold(true)
	closedStyle = lipgloss.NewStyle().Foreground(rail.Color(c.Dim)).Bold(true)
}

var (
	mergedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("141")).Bold(true)
	repoStyle   = lipgloss.NewStyle().Bold(true)
	closedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Bold(true)
)

// prGlyph leads a PR's line: merged and closed PRs say so, an open one
// shows its CI.
func prGlyph(p api.PR) string {
	switch {
	case p.State == "MERGED":
		return mergedStyle.Render("◆")
	case p.State == "CLOSED":
		return closedStyle.Render("✕")
	case p.Draft:
		return dimStyle.Render("◌")
	}
	return ciGlyph(p.CI)
}

// prCounts sums the PRs up for the section header: "  3 open · 4 merged".
func prCounts(rows []prRow) string {
	var open, merged, closed int
	for _, r := range rows {
		switch r.pr.State {
		case "MERGED":
			merged++
		case "CLOSED":
			closed++
		default:
			open++
		}
	}
	var parts []string
	for _, c := range []struct {
		n     int
		label string
	}{{open, "open"}, {merged, "merged"}, {closed, "closed"}} {
		if c.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c.n, c.label))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "  " + strings.Join(parts, " · ")
}

// prText is a PR's line. A merged or closed PR reads as done: its state in
// its colour and the rest dimmed, with no CI or review left to act on. An
// open one shows its review in colour.
func prText(repo string, p api.PR) string {
	// Under a repo heading the repo's name is left out.
	head := fmt.Sprintf("#%d", p.Number)
	if repo != "" {
		head = repo + " " + head
	}
	title := ""
	if p.Title != "" {
		title = " · " + p.Title
	}
	switch {
	case p.State == "MERGED":
		return mergedStyle.Render("merged") + " " + dimStyle.Render(head+title)
	case p.State == "CLOSED":
		return closedStyle.Render("closed") + " " + dimStyle.Render(head+title)
	case p.Draft:
		return dimStyle.Render("draft") + " " + head + title
	}
	review := ""
	switch p.Review {
	case "APPROVED":
		review = " · " + goodStyle.Render("approved")
	case "CHANGES_REQUESTED":
		review = " · " + badStyle.Render("changes requested")
	case "REVIEW_REQUIRED":
		review = " · " + waitStyle.Render("needs review")
	}
	if p.State == "" {
		return head + " …" + title
	}
	return head + review + title
}

// ago says how long ago something was, roughly: "just now", "5m ago",
// "2h ago", "3d ago".
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// activityLine is what the work's box is doing for it now, or "" when
// nothing: "waking the box…", "running 2 commands".
func activityLine(a api.BoxActivity) string {
	switch {
	case a.Waking:
		return "◌ waking " + a.Box + "…"
	case a.Running == 1:
		return "● running a command on " + a.Box
	case a.Running > 1:
		return fmt.Sprintf("● running %d commands on %s", a.Running, a.Box)
	}
	return ""
}

// cmdLine is one of the work's recent heavy commands: "▣ ./gradlew test"
// when it ran on the box, "⌂ npm test" and why when it ran on this Mac.
func cmdLine(c boxCmd, width int) string {
	if c.box != "" {
		lead := "  ▣ "
		if c.running {
			lead = "  ● "
		}
		return boxStyle.Render(lead) + dimStyle.Render(rail.Truncate(c.command, width-4))
	}
	// Why it ran here gets a line of its own: it's the part that matters.
	return dimStyle.Render("  ⌂ "+rail.Truncate(c.command, width-4)) + "\n" +
		dimStyle.Render("    "+rail.Truncate("on this Mac: "+c.local, width-4))
}

// indentWrap wraps s to width under an indent.
func indentWrap(s string, width int, indent string) string {
	lines := strings.Split(wrap(s, width-len(indent)), "\n")
	for i := range lines {
		lines[i] = indent + strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}

// lowerFirst lowers a plan line's first letter: "Tell the agent" reads
// "will tell the agent".
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
