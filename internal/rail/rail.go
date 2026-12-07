// Package rail is the narrow list of works in the left pane of every work's
// tmux window. It is a client of the node daemon.
package rail

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/config"
)

var (
	headStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("11"))
	currentStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	dimStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	webStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	nodeStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("13"))
	warnStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	// boxStyle is a build box's colour, the Mac app's teal.
	boxStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("37"))
	waitStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
)

type eventMsg api.Event
type errMsg string

type model struct {
	// works are in the daemon's order (oldest first). The rail draws
	// shown(): pinned first, then the rest, each in that order, so a
	// work's status never moves it.
	works []api.Work
	// cursor indexes shown().
	cursor  int
	current string
	err     string
	exe     string
	width   int
	height  int
	// latest is a newer release the daemon knows of, or "".
	latest string
	// web is whether the web UI is served to other devices.
	web bool
	// nodes is "connected/total" for the machines joined to this one, or
	// empty when none have.
	nodes string
	// open shows a work in this client: nil means start it if it's queued,
	// then switch to its session. Tests replace it.
	open func(api.Work) error
	// popup opens a lasagna dialog over the panes; nil means Popup. Tests
	// replace it.
	popup func(height int, args ...string)
	// fit gives this window back to this terminal's size; nil means
	// fitWindow. Tests replace it.
	fit func() error
	// note is a one-line message that clears on the next key.
	note string
	// pin pins or unpins a work; nil means the daemon's PATCH. Tests
	// replace it.
	pin func(id string, pinned bool) error
	// boxes is what each work's build box does for it now, from "box"
	// events: waking it, or running its commands.
	boxes map[string]api.BoxActivity
	// query narrows the rail to the works it matches; searching is set
	// while it's being typed.
	query     string
	searching bool
}

// shown is the works as the rail draws them: those the search matches,
// pinned first, then the rest in the daemon's order.
func (m model) shown() []api.Work {
	return Pinned(Filter(m.works, m.query))
}

// Filter keeps the works whose summary, id, tickets or PRs contain query,
// ignoring case, as the Mac app's search does.
func Filter(works []api.Work, query string) []api.Work {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return works
	}
	var out []api.Work
	for _, w := range works {
		hay := []string{w.Summary, w.ID}
		for _, t := range w.Tickets {
			hay = append(hay, t.Key, t.Title)
		}
		for _, p := range w.LinkedPRs {
			hay = append(hay, fmt.Sprintf("#%d", p.Number), p.Title, p.URL)
		}
		for _, r := range w.Repos {
			hay = append(hay, r.Name)
			for _, p := range r.PRs {
				hay = append(hay, fmt.Sprintf("#%d", p.Number), p.Title, p.URL)
			}
		}
		for _, h := range hay {
			if strings.Contains(strings.ToLower(h), q) {
				out = append(out, w)
				break
			}
		}
	}
	return out
}

func (m model) pop(height int, args ...string) {
	if m.popup != nil {
		m.popup(height, args...)
		return
	}
	Popup(m.exe, height, args...)
}

// offline is what the rail says about a work on another machine that
// isn't connected: it can only show what that machine last said.
func offline(w api.Work) string {
	return w.Node + " is offline: showing what it last said"
}

// tmuxHere talks to the server the rail's pane belongs to. TMUX stays set,
// so commands like switch-client act on the client looking at this pane.
func tmuxHere(args ...string) *exec.Cmd {
	return exec.Command("tmux", append([]string{"-L", config.Socket()}, args...)...)
}

// SwitchTo shows a work's session in the client looking at this pane.
func SwitchTo(session string) error {
	return tmuxHere("switch-client", "-t", "="+session).Run()
}

// Popup opens a lasagna dialog floating over the panes: nothing under it is
// resized or hidden, so closing it repaints only what it covered.
func Popup(exe string, height int, args ...string) {
	cmd := exe
	for _, a := range args {
		cmd += " " + a
	}
	_ = tmuxHere("display-popup", "-E", "-w", "84", "-h", itoa(height), cmd).Start()
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		// Redraw from a clear screen: lines drawn at the old size would
		// otherwise stay below the new frame.
		return m, tea.ClearScreen
	case eventMsg:
		switch api.Event(msg).Type {
		case "update":
			m.latest = api.Event(msg).Status
			return m, nil
		case "web":
			m.web = api.Event(msg).Status == "on"
			return m, nil
		case "appearance":
			if a := api.Event(msg).Appearance; a != nil {
				ApplyTheme(a.Theme)
			}
			return m, tea.ClearScreen
		case "nodes":
			m.nodes = api.Event(msg).Status
			return m, nil
		case "notify":
			// A workflow wants the user to see something: shown until the
			// next key.
			if n := api.Event(msg).Notice; n != nil {
				m.note = n.Title
				if n.Body != "" {
					m.note += ": " + n.Body
				}
			}
			return m, nil
		case "box":
			if ev := api.Event(msg); ev.BoxActivity != nil {
				boxes := make(map[string]api.BoxActivity, len(m.boxes)+1)
				for k, v := range m.boxes {
					boxes[k] = v
				}
				boxes[ev.ID] = *ev.BoxActivity
				m.boxes = boxes
			}
			return m, nil
		}
		var at string
		if w, ok := m.selected(); ok {
			at = w.ID
		}
		m.works = Apply(m.works, api.Event(msg))
		m = m.keepCursor(at)
		if api.Event(msg).Type == "snapshot" {
			m = m.keepCursor(m.current)
		}
	case errMsg:
		m.err = string(msg)
	case tea.MouseMsg:
		switch {
		case msg.Button == tea.MouseButtonWheelUp:
			if m.cursor > 0 {
				m.cursor--
			}
		case msg.Button == tea.MouseButtonWheelDown:
			if m.cursor < len(m.shown())-1 {
				m.cursor++
			}
		case msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
			// A click on a card does what Enter does on it.
			if i, ok := m.cardAt(msg.Y); ok {
				m.cursor = i
				m = m.show(m.shown()[i])
			}
		}
	case tea.KeyMsg:
		m.note = ""
		if m.searching {
			return m.search(msg), nil
		}
		switch msg.String() {
		case "f":
			fit := m.fit
			if fit == nil {
				fit = fitWindow
			}
			if err := fit(); err != nil {
				m.err = err.Error()
			} else {
				m.err, m.note = "", "fitted to this screen"
			}
		case "j", "down":
			if m.cursor < len(m.shown())-1 {
				m.cursor++
			}
		case "k", "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "enter":
			if w, ok := m.selected(); ok {
				m = m.show(w)
			}
		case "n":
			Popup(m.exe, 26, "dialog", "new")
		case "a", "e", "l", "x":
			w, ok := m.selected()
			switch {
			case !ok:
			case w.Offline:
				m.err = offline(w)
			case msg.String() == "a":
				m.pop(13, "dialog", "attach", w.ID)
			case msg.String() == "e":
				m.pop(14, "dialog", "edit", w.ID)
			case msg.String() == "l":
				m.pop(14, "dialog", "link", w.ID)
			default:
				// Completing asks first, and says what it removes.
				m.pop(20, "dialog", "complete", w.ID)
			}
		case "p":
			w, ok := m.selected()
			switch {
			case !ok:
			case w.Offline:
				m.err = offline(w)
			default:
				pin := m.pin
				if pin == nil {
					pin = func(id string, pinned bool) error {
						c, err := client.Local()
						if err != nil {
							return err
						}
						_, err = c.SetPinned(id, pinned)
						return err
					}
				}
				if err := pin(w.ID, !w.Pinned); err != nil {
					m.err = err.Error()
				} else if w.Pinned {
					m.note = "unpinned"
				} else {
					m.note = "pinned to the top"
				}
			}
		case "b":
			// Where the work's heavy commands run: this Mac or a build box.
			w, ok := m.selected()
			switch {
			case !ok:
			case w.Offline:
				m.err = offline(w)
			case w.Node != "":
				m.err = "build boxes for " + w.Node + "'s works are set on " + w.Node
			default:
				m.pop(16, "dialog", "box", w.ID)
			}
		case "M":
			m.pop(32, "dialog", "machines")
		case "W":
			m.pop(30, "dialog", "workflows")
		case "T":
			m.pop(30, "dialog", "teammates")
		case "/":
			m.searching = true
		case "esc":
			if m.query != "" {
				at := ""
				if w, ok := m.selected(); ok {
					at = w.ID
				}
				m.query = ""
				m = m.keepCursor(at)
			}
		case "h":
			Popup(m.exe, 24, "dialog", "history")
		case "w":
			Popup(m.exe, 20, "dialog", "web")
		case "t":
			Popup(m.exe, 22, "dialog", "theme")
		case "U":
			if m.latest != "" {
				Popup(m.exe, 30, "update", "--popup")
			}
		case "q":
			_ = tmuxHere("detach-client").Run()
		}
	}
	return m, nil
}

// show puts a work on screen in this client, starting it first when it's
// queued (a queued work has no session yet) and restarting its agent when
// it ended.
func (m model) show(w api.Work) model {
	if w.Offline {
		// Another machine's work while it's away: its details as it last
		// said, read-only, over the panes.
		m.err = offline(w)
		m.pop(30, "workpane", w.ID)
		return m
	}
	open := m.open
	if open == nil {
		open = func(w api.Work) error {
			c, err := client.Local()
			if err != nil {
				return err
			}
			if w.Status == api.StatusQueued || w.Status == api.StatusEnded {
				if w.Status == api.StatusEnded {
					_, err = c.Resume(w.ID)
				} else {
					_, err = c.Start(w.ID)
				}
				if err != nil {
					return fmt.Errorf("starting %s: %w", w.ID, err)
				}
			}
			// Another machine's work shows in a session here that streams
			// it, made on first use.
			session, err := c.SessionFor(w)
			if err != nil {
				return err
			}
			if err := tmuxHere("switch-client", "-t", "="+session).Run(); err != nil {
				return err
			}
			// Unless a web viewer is fitting it, the window follows this
			// terminal's size.
			_ = c.FitWindow(session, false)
			return nil
		}
	}
	if err := open(w); err != nil {
		m.err = err.Error()
	}
	return m
}

func (m model) selected() (api.Work, bool) {
	shown := m.shown()
	if m.cursor < len(shown) {
		return shown[m.cursor], true
	}
	return api.Work{}, false
}

// keepCursor puts the cursor on work id when it's shown, and keeps it
// inside the list either way.
func (m model) keepCursor(id string) model {
	shown := m.shown()
	for i, w := range shown {
		if id != "" && w.ID == id {
			m.cursor = i
		}
	}
	if m.cursor >= len(shown) {
		m.cursor = max(len(shown)-1, 0)
	}
	return m
}

// search takes a key while the search is typed: text narrows the rail as
// it's typed, enter keeps it, esc drops it.
func (m model) search(k tea.KeyMsg) model {
	at := ""
	if w, ok := m.selected(); ok {
		at = w.ID
	}
	switch k.Type {
	case tea.KeyEnter:
		m.searching = false
		return m
	case tea.KeyEsc:
		m.searching, m.query = false, ""
	case tea.KeyBackspace:
		if r := []rune(m.query); len(r) > 0 {
			m.query = string(r[:len(r)-1])
		}
	case tea.KeyRunes, tea.KeySpace:
		m.query += string(k.Runes)
	case tea.KeyUp, tea.KeyDown:
		if k.Type == tea.KeyUp && m.cursor > 0 {
			m.cursor--
		}
		if k.Type == tea.KeyDown && m.cursor < len(m.shown())-1 {
			m.cursor++
		}
		return m
	}
	return m.keepCursor(at)
}

// Apply folds one event into a list of works.
func Apply(works []api.Work, ev api.Event) []api.Work {
	switch ev.Type {
	case "snapshot":
		return ev.Works
	case "created", "updated":
		if ev.Work == nil {
			return works
		}
		for i := range works {
			if works[i].ID == ev.Work.ID {
				works[i] = *ev.Work
				return works
			}
		}
		// The snapshot can already hold a work whose "created" event was
		// still on its way; otherwise it is new.
		return append(works, *ev.Work)
	case "removed":
		for i, w := range works {
			if w.ID == ev.ID {
				return append(works[:i], works[i+1:]...)
			}
		}
	case "status":
		for i := range works {
			if works[i].ID == ev.ID {
				works[i].Status = ev.Status
				works[i].StatusDetail = ev.Detail
			}
		}
	}
	return works
}

// Pinned puts the pinned works first, each part in the order it had.
func Pinned(works []api.Work) []api.Work {
	out := make([]api.Work, 0, len(works))
	for _, w := range works {
		if w.Pinned {
			out = append(out, w)
		}
	}
	for _, w := range works {
		if !w.Pinned {
			out = append(out, w)
		}
	}
	return out
}

// Truncate cuts s to n display cells, ending with … when cut.
func Truncate(s string, n int) string {
	r := []rune(s)
	if n <= 0 {
		return ""
	}
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// summaryLines is the most a card shows of a summary.
const summaryLines = 5

const railHelp = "↵ switch (resumes an ended agent) · n new · e edit · a image · l link · p pin · b builds on · x complete · / search · h history · M machines · w web · t theme · W workflows · T teammates · f fit · q leave · lasagna stop ends everything"

// frame is the rail as drawn: the header, the blocks under it (cards and
// "more" markers), which work each block is (-1 for a marker), and the help.
type frame struct {
	head   string
	blocks []string
	works  []int
	help   string
}

// layout builds the frame. View draws it and cardAt reads it, so a click
// lands on the card it was drawn on.
func (m model) layout() frame {
	width := m.width
	if width == 0 {
		width = 34
	}
	head := headStyle.Render("🍝 lasagna")
	if m.web {
		head += "  " + webStyle.Render("web ●")
	}
	if m.nodes != "" {
		style := dimStyle
		if strings.HasSuffix(m.nodes, "!") {
			// A login ran out on a joined machine.
			style = warnStyle
		}
		head += "  " + style.Render("nodes "+m.nodes)
	}
	if n := Waiting(m.works); n > 0 {
		// Beside the name when it fits, else on a line of its own.
		sep := "  "
		if lipgloss.Width(head)+2+len(itoa(n))+len(" waiting") > width {
			sep = "\n"
		}
		head += sep + waitStyle.Render(itoa(n)+" waiting")
	}
	head += "\n"
	switch {
	case m.searching:
		head += Truncate("/"+m.query+"▏", width) + "\n"
	case m.query != "":
		head += dimStyle.Render(Truncate("/"+m.query+" · esc clears", width)) + "\n"
	}
	if m.latest != "" {
		head += dimStyle.Render(Truncate(UpdateNotice(m.latest), width)) + "\n"
	}
	help := dimStyle.Render(strings.Join(wrapLines(railHelp, width), "\n"))
	var cards []string
	summaries := map[string]string{}
	for _, w := range m.works {
		summaries[w.ID] = w.Summary
	}
	for i, w := range m.shown() {
		cards = append(cards, card(w, width, i == m.cursor, w.ID == m.current, summaries[w.ParentID], m.boxes[w.ID]))
	}
	if len(cards) == 0 {
		empty := "no work yet: n starts one"
		if m.query != "" {
			empty = "nothing matches " + m.query
		}
		return frame{head: head, help: help, works: []int{-1},
			blocks: []string{dimStyle.Render(strings.Join(wrapLines(empty, width), "\n"))}}
	}
	room := 0
	if m.height > 0 {
		room = m.height - lipgloss.Height(head) - lipgloss.Height(help) - 1
	}
	blocks, works := visible(cards, m.cursor, room)
	return frame{head: head, blocks: blocks, works: works, help: help}
}

// View draws one bordered card per work, coloured by what its agent is
// doing, and scrolls so the selected card is always in view.
func (m model) View() string {
	f := m.layout()
	width := m.width
	if width == 0 {
		width = 34
	}
	return f.head + strings.Join(f.blocks, "\n") + "\n" + f.help + m.errLine(width)
}

// cardAt is the index of the work whose card is on screen line y.
func (m model) cardAt(y int) (int, bool) {
	f := m.layout()
	line := strings.Count(f.head, "\n")
	for i, b := range f.blocks {
		h := lipgloss.Height(b)
		if y >= line && y < line+h && f.works[i] >= 0 {
			return f.works[i], true
		}
		line += h
	}
	return 0, false
}

func (m model) errLine(width int) string {
	if m.err == "" {
		if m.note != "" {
			return "\n" + dimStyle.Render(strings.Join(wrapLines(m.note, width), "\n"))
		}
		return ""
	}
	return "\n" + strings.Join(wrapLines(m.err, width), "\n")
}

// fitWindow sizes the window this rail is in to the terminal looking at
// it, taking it back from a web viewer that fitted it to a browser.
func fitWindow() error {
	args := []string{"display-message", "-p"}
	if pane := os.Getenv("TMUX_PANE"); pane != "" {
		args = append(args, "-t", pane)
	}
	out, err := tmuxHere(append(args, "#{session_name}")...).Output()
	if err != nil {
		return fmt.Errorf("which window: %w", err)
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	return c.FitWindow(strings.TrimSpace(string(out)), true)
}

// visible picks the cards that fit in room lines, always including the one
// at cursor, with a line saying how many are out of view above or below. It
// returns the blocks to draw and which card each is (-1 for a marker).
// room 0 means everything fits.
func visible(cards []string, cursor, room int) ([]string, []int) {
	total := 0
	for _, c := range cards {
		total += lipgloss.Height(c)
	}
	if room <= 0 || total <= room {
		idx := make([]int, len(cards))
		for i := range idx {
			idx[i] = i
		}
		return cards, idx
	}
	cursor = min(max(cursor, 0), len(cards)-1)
	// Two lines go to the "more" markers.
	fit := room - 2
	first, last := cursor, cursor
	used := lipgloss.Height(cards[cursor])
	for first > 0 && used+lipgloss.Height(cards[first-1]) <= fit {
		first--
		used += lipgloss.Height(cards[first])
	}
	for last < len(cards)-1 && used+lipgloss.Height(cards[last+1]) <= fit {
		last++
		used += lipgloss.Height(cards[last])
	}
	var out []string
	var idx []int
	if first > 0 {
		out = append(out, dimStyle.Render("↑ "+itoa(first)+" more"))
		idx = append(idx, -1)
	}
	for i := first; i <= last; i++ {
		out = append(out, cards[i])
		idx = append(idx, i)
	}
	if last < len(cards)-1 {
		out = append(out, dimStyle.Render("↓ "+itoa(len(cards)-1-last)+" more"))
		idx = append(idx, -1)
	}
	return out, idx
}

// wrapLines breaks s into lines at most width cells wide.
func wrapLines(s string, width int) []string {
	if width <= 0 {
		return []string{s}
	}
	lines := strings.Split(lipgloss.NewStyle().Width(width).Render(s), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

// statusColor is the colour of a work's card: orange while it works, blue
// when it needs the user, green when it is done and waiting for the next
// prompt, grey otherwise.
func statusColor(status string) lipgloss.TerminalColor {
	switch status {
	case api.StatusWorking:
		return Color(colors.Wait)
	case api.StatusNeedsInput:
		return Color(colors.Section)
	case api.StatusIdle:
		return Color(colors.Good)
	}
	return Color(colors.Dim)
}

// ReadyToComplete reports whether every PR a work opened is merged or
// closed, and it has at least one.
func ReadyToComplete(w api.Work) bool {
	prs := append([]api.PR{}, w.LinkedPRs...)
	for _, r := range w.Repos {
		prs = append(prs, r.PRs...)
	}
	for _, p := range prs {
		if p.State != "MERGED" && p.State != "CLOSED" {
			return false
		}
	}
	return len(prs) > 0
}

// Label is a work's status in words, with what it waits on when it needs
// the user: "✻ working", "? asks permission: Bash", "● done". A work whose
// PRs are all merged or closed says so, unless it needs the user.
func Label(w api.Work) string {
	if w.Offline {
		return "○ offline"
	}
	if w.Status != api.StatusNeedsInput && ReadyToComplete(w) {
		return "✓ ready to complete"
	}
	switch w.Status {
	case api.StatusWorking:
		return "✻ working"
	case api.StatusNeedsInput:
		return "? " + needsWord(w.StatusDetail)
	case api.StatusIdle:
		return "● done"
	case api.StatusStarting:
		return "… starting"
	case api.StatusEnded:
		return "✕ ended · enter resumes"
	case api.StatusQueued:
		return "▷ queued · enter starts it"
	}
	return "· running"
}

// NeedsAnswer is the daemon's detail for a dialog Claude Code showed
// without naming it: a permission or a question, answered in Claude's pane.
const NeedsAnswer = "needs your answer"

// Waiting counts the works that wait on the user, as the Mac app's dock
// badge does. Another machine's offline work can't be answered, so it
// doesn't count.
func Waiting(works []api.Work) int {
	n := 0
	for _, w := range works {
		if w.Status == api.StatusNeedsInput && !w.Offline {
			n++
		}
	}
	return n
}

// needsWord says what a waiting work wants in the Mac app's words: an
// approval (Claude's permission prompt, or Lasagna's OK for a ticket or
// PR), or that it asked something.
func needsWord(detail string) string {
	switch {
	case strings.HasPrefix(detail, "asks permission: "):
		return "approval: " + strings.TrimPrefix(detail, "asks permission: ")
	case strings.HasPrefix(detail, "needs your OK: "):
		return "approval: " + strings.TrimPrefix(detail, "needs your OK: ")
	case detail == "needs your OK":
		return "approval"
	case detail == "has a question for you":
		return "asked a question"
	case detail == api.PlanReadyDetail:
		return "plan ready"
	case detail == NeedsAnswer:
		// A dialog Claude Code didn't name: a permission or a question.
		return NeedsAnswer
	case detail == "":
		return "needs you"
	}
	return detail
}

func statusStyle(status string) lipgloss.Style {
	st := lipgloss.NewStyle().Foreground(statusColor(status))
	if status == api.StatusNeedsInput {
		st = st.Bold(true)
	}
	return st
}

// StatusLine is Label cut to width cells, in the status's colour, bold
// when the work needs the user. Width 0 means no cut.
func StatusLine(w api.Work, width int) string {
	label := Label(w)
	if width > 0 {
		label = Truncate(label, width)
	}
	if w.Offline {
		return dimStyle.Render(label)
	}
	if w.Status != api.StatusNeedsInput && ReadyToComplete(w) {
		return statusStyle(api.StatusIdle).Render(label)
	}
	return statusStyle(w.Status).Render(label)
}

// BoxName is the name of the build box a work's heavy commands run on, or
// "" when they run on this Mac.
func BoxName(w api.Work) string {
	if w.BuildBox == nil || w.BuildBox.ID == "" {
		return ""
	}
	if w.BuildBox.Name != "" {
		return w.BuildBox.Name
	}
	return w.BuildBox.ID
}

// BoxLine says where a work builds and what its box is doing for it, as
// the Mac app's Builds chip and its pill do: "▣ waking crispy-rigatoni…",
// "▣ building on crispy-rigatoni · 2", "▣ builds on crispy-rigatoni". ""
// for a work that builds on this Mac.
func BoxLine(w api.Work, a api.BoxActivity) string {
	name := BoxName(w)
	switch {
	case name == "":
		return ""
	case a.Waking:
		return "▣ waking " + name + "…"
	case a.Running > 1:
		return "▣ building on " + name + " · " + itoa(a.Running)
	case a.Running == 1:
		return "▣ building on " + name
	}
	return "▣ builds on " + name
}

// BoxStyle is BoxLine's colour: bold while the box is busy for the work.
func BoxStyle(a api.BoxActivity) lipgloss.Style {
	if a.Waking || a.Running > 0 {
		return boxStyle.Bold(true)
	}
	return boxStyle
}

// Card is one work in the rail, width cells wide: up to five lines of its
// summary, then its status. The border's colour is the work's status. The
// work this session shows (current) is a filled card with a heavy border
// and ▸; the cursor, when it's on another card, a white double border. A
// work spun off from another names that one (parent, its summary).
func Card(w api.Work, width int, selected, current bool, parent string) string {
	return card(w, width, selected, current, parent, api.BoxActivity{})
}

// card is Card with what the work's build box is doing for it, shown on
// its own line when the work builds on a box.
func card(w api.Work, width int, selected, current bool, parent string, box api.BoxActivity) string {
	inner := max(width-4, 4) // border and padding, two cells each side
	gutter := ""
	if current {
		gutter = "▸ "
	}
	room := inner - len([]rune(gutter))
	lines := wrapLines(w.Summary, room)
	if len(lines) > summaryLines {
		lines = lines[:summaryLines]
		last := []rune(lines[summaryLines-1])
		if len(last) >= room {
			last = last[:room-1]
		}
		lines[summaryLines-1] = strings.TrimRight(string(last), " ") + "…"
	}
	// The work on screen stands out by a filled card and a bright summary;
	// the others step back to a softer one.
	text := lipgloss.NewStyle().Foreground(Color(colors.Text))
	if current {
		text = lipgloss.NewStyle().Bold(true).Foreground(Color(colors.Strong))
	}
	var b strings.Builder
	for i, line := range lines {
		pad := strings.Repeat(" ", len([]rune(gutter)))
		if i == 0 && current {
			pad = currentStyle.Render(gutter)
		}
		b.WriteString(pad + text.Render(line) + "\n")
	}
	if w.ParentID != "" && parent != "" {
		b.WriteString(dimStyle.Render(Truncate("from: "+parent, inner)) + "\n")
	}
	if line := BoxLine(w, box); line != "" {
		b.WriteString(BoxStyle(box).Render(Truncate(line, inner)) + "\n")
	}
	statusRoom := inner
	if w.Pinned {
		// The pin always shows: at least " ⇡" after the status.
		statusRoom -= 2
	}
	line := StatusLine(w, statusRoom)
	if w.Node != "" {
		// Another machine's work says whose it is.
		badge := " ⇢ " + w.Node
		if lipgloss.Width(line)+lipgloss.Width(badge) > inner {
			b.WriteString(line + "\n")
			line = ""
			badge = Truncate(strings.TrimSpace(badge), inner)
		}
		line += nodeStyle.Render(badge)
	}
	switch {
	case w.Pinned && lipgloss.Width(line)+len(" pinned") <= inner:
		line += dimStyle.Render(" pinned")
	case w.Pinned:
		line += dimStyle.Render(" ⇡")
	}
	if len(w.Tickets) > 0 && !strings.Contains(w.Summary, w.Tickets[0].Key) {
		key := " " + w.Tickets[0].Key
		if lipgloss.Width(line)+len(key) <= inner {
			line += dimStyle.Render(key)
		}
	}
	b.WriteString(line)
	// The border's colour is always the work's status, so every card still
	// says at a glance who's waiting. Its weight says which card is which:
	// heavy for the work on screen, white double for where the cursor is
	// when that's another card, thin for the rest.
	border := statusColor(w.Status)
	if w.Offline {
		border = Color(colors.Dim)
	}
	style := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
		Padding(0, 1).Width(inner + 2)
	content := b.String()
	switch {
	case current:
		style = style.Border(lipgloss.ThickBorder())
		if colors.CurrentBG != "" {
			style = style.Background(Color(colors.CurrentBG))
			// Styled pieces inside end with a reset, which would cut holes
			// in the tint; start the tint again after each one.
			content = strings.ReplaceAll(content, ansiReset, ansiReset+currentBgSeq)
		}
	case selected:
		style = style.Border(lipgloss.DoubleBorder()).BorderForeground(Color(colors.Selected))
	}
	return style.Render(content)
}

// currentBgSeq is the tint the work on screen sits on (colors.CurrentBG)
// as a raw escape, to restart it after a styled piece of text ends.
var (
	currentBgSeq = "\x1b[48;5;236m"
	ansiReset    = "\x1b[0m"
)

// Glyph is a work's status at a glance.
func Glyph(status string) string {
	switch status {
	case api.StatusWorking:
		return statusStyle(status).Render("✻")
	case api.StatusNeedsInput:
		return statusStyle(status).Render("?")
	case api.StatusIdle:
		return statusStyle(status).Render("●")
	case api.StatusEnded:
		return dimStyle.Render("✕")
	case api.StatusStarting:
		return dimStyle.Render("…")
	}
	return dimStyle.Render("·")
}

// Follow sends every daemon event to p as onEvent's message, reconnecting
// when the stream drops.
func Follow(p *tea.Program, onEvent func(api.Event) tea.Msg, onErr func(string) tea.Msg) {
	for {
		c, err := client.Local()
		if err == nil {
			err = c.Events(context.Background(), func(ev api.Event) { p.Send(onEvent(ev)) })
		}
		p.Send(onErr("daemon: " + err.Error()))
		time.Sleep(time.Second)
	}
}

// UpdateNotice is the rail header's line while a newer Lasagna is out.
func UpdateNotice(version string) string {
	return "Lasagna " + version + " is out: update from the Mac app or run `lasagna update`"
}

// Run runs the rail until it is killed with its pane.
func Run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p := tea.NewProgram(model{current: os.Getenv("LASAGNA_WORK"), exe: exe}, tea.WithAltScreen(), tea.WithMouseCellMotion())
	// The daemon checks for a newer release once a day; ask what it knows.
	go func() {
		if c, err := client.Local(); err == nil {
			if info, err := c.Info(); err == nil && info.UpdateNotice != "" {
				p.Send(eventMsg(api.Event{Type: "update", Status: info.UpdateNotice}))
			}
			if st, err := c.WebStatus(); err == nil && st.Listening != "" {
				p.Send(eventMsg(api.Event{Type: "web", Status: "on"}))
			}
			if nodes, err := c.Nodes(); err == nil && len(nodes) > 0 {
				p.Send(eventMsg(api.Event{Type: "nodes", Status: api.NodeCount(nodes)}))
			}
		}
	}()
	go SendAppearance(func(ev api.Event) { p.Send(eventMsg(ev)) })
	go Follow(p, func(ev api.Event) tea.Msg { return eventMsg(ev) }, func(s string) tea.Msg { return errMsg(s) })
	_, err = p.Run()
	return err
}
