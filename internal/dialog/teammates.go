package dialog

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// TeammatesClient is the part of the daemon's API the teammates popup uses.
type TeammatesClient interface {
	Teammates() (api.TeammateList, error)
	RefreshTeammate(login string, req api.RefreshTeammate) (api.Teammate, error)
	StopTeammate(login string) error
	RemoveTeammate(login string) error
}

// teammatesModel is the Teammates popup: each profile with what it was
// built from, its top asks or its build's progress, and keys to open one,
// refresh, stop or remove it.
type teammatesModel struct {
	c       TeammatesClient
	list    []api.Teammate
	cursor  int
	width   int
	err     string
	note    string
	open    bool // the cursor's profile is shown in full
	confirm bool
}

// teammatesTick reloads the list while a profile builds.
type teammatesTick struct{}

// NewTeammatesModel is the popup for c.
func NewTeammatesModel(c TeammatesClient) tea.Model {
	m := teammatesModel{c: c}
	return m.reload()
}

func (m teammatesModel) reload() teammatesModel {
	l, err := m.c.Teammates()
	if err != nil {
		m.err = err.Error()
		return m
	}
	m.list = l.Teammates
	if m.cursor >= len(m.list) {
		m.cursor = max(len(m.list)-1, 0)
	}
	return m
}

func (m teammatesModel) building() bool {
	for _, t := range m.list {
		if t.Build != nil {
			return true
		}
	}
	return false
}

func tick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return teammatesTick{} })
}

func (m teammatesModel) Init() tea.Cmd {
	if m.building() {
		return tick()
	}
	return nil
}

func (m teammatesModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case teammatesTick:
		m = m.reload()
		if m.building() {
			return m, tick()
		}
	case tea.KeyMsg:
		m.err, m.note = "", ""
		if m.confirm {
			m.confirm = false
			if msg.String() == "y" && m.cursor < len(m.list) {
				t := m.list[m.cursor]
				if err := m.c.RemoveTeammate(t.Login); err != nil {
					m.err = err.Error()
				} else {
					m.note = "Removed " + tmName(t) + "."
					m.open = false
				}
				m = m.reload()
			}
			return m, nil
		}
		switch msg.String() {
		case "esc", "ctrl+c", "q":
			if m.open && msg.String() == "esc" {
				m.open = false
				return m, nil
			}
			return m, tea.Quit
		case "j", "down":
			if m.cursor < len(m.list)-1 {
				m.cursor++
			}
		case "k", "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "enter", " ":
			m.open = !m.open && m.cursor < len(m.list)
		case "r":
			if m.cursor < len(m.list) {
				if _, err := m.c.RefreshTeammate(m.list[m.cursor].Login, api.RefreshTeammate{}); err != nil {
					m.err = err.Error()
				}
				m = m.reload()
				return m, tick()
			}
		case "s":
			if m.cursor < len(m.list) {
				if err := m.c.StopTeammate(m.list[m.cursor].Login); err != nil {
					m.err = err.Error()
				}
				m = m.reload()
			}
		case "d":
			if m.cursor < len(m.list) {
				m.confirm = true
			}
		}
	}
	return m, nil
}

func tmName(t api.Teammate) string {
	if t.Name != "" {
		return t.Name
	}
	return t.Login
}

func tmFirst(t api.Teammate) string {
	if f := strings.Fields(t.Name); len(f) > 0 {
		return f[0]
	}
	return t.Login
}

func tmAgo(unix int64) string {
	d := time.Since(time.Unix(unix, 0))
	switch {
	case d < time.Hour:
		return "just now"
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// TeammateLines is a teammate as the popup lists them: name and login,
// what the profile was built from or how far its build got, and their top
// asks.
func TeammateLines(t api.Teammate) (head string, detail []string) {
	head = fmt.Sprintf("%s @%s", tmName(t), t.Login)
	if t.Source == api.SourceGuest {
		head += " GUEST"
	}
	if len(t.Repos) > 0 {
		head += " · " + strings.Join(t.Repos, ", ")
	}
	switch {
	case t.Build != nil:
		detail = append(detail, "building: "+t.Build.Message)
	case t.Error != "":
		detail = append(detail, t.Error)
	case t.Updated > 0 && t.Source == api.SourceGuest:
		d := fmt.Sprintf("guest · simulated from %d public review comments · updated %s", t.ReadComments, tmAgo(t.Updated))
		if t.Strength != "" {
			d += " · " + t.Strength + " profile"
		}
		detail = append(detail, d)
	case t.Updated > 0:
		detail = append(detail, fmt.Sprintf("from %d review comments and %d PRs · updated %s", t.ReadComments, t.ReadPRs, tmAgo(t.Updated)))
	}
	var asks []string
	for i, l := range t.Asks {
		if i == 3 {
			break
		}
		asks = append(asks, l.Text)
	}
	if len(asks) > 0 {
		detail = append(detail, "asks: "+strings.Join(asks, " · "))
	}
	return head, detail
}

func (m teammatesModel) View() string {
	f := Form{Title: "Teammates", Width: m.width, Err: m.err}
	inner := f.inner()
	if inner <= 0 {
		inner = 76
	}
	var lines []string
	add := func(s string) { lines = append(lines, wrap(s, inner)...) }
	if m.open && m.cursor < len(m.list) {
		t := m.list[m.cursor]
		head, detail := TeammateLines(t)
		lines = append(lines, selStyle.Render(head))
		for _, d := range detail[:min(1, len(detail))] {
			lines = append(lines, dimStyle.Render(d))
		}
		section := func(title string, ls []api.ProfileLine) {
			lines = append(lines, "", title)
			if len(ls) == 0 {
				lines = append(lines, dimStyle.Render("  nothing yet"))
			}
			for _, l := range ls {
				text := l.Text
				if l.Count > 0 {
					text = fmt.Sprintf("%d  %s", l.Count, text)
				}
				if l.Mine {
					text += " (your edit)"
				}
				for _, w := range wrap(text, inner-4) {
					lines = append(lines, "  "+w)
				}
			}
		}
		section("What "+tmFirst(t)+" asks for in reviews", t.Asks)
		section("How "+tmFirst(t)+" writes code", t.Style)
		section("Has blocked a PR for", t.Blocks)
		if t.Source == api.SourceGuest {
			if len(t.Reviews) > 0 {
				section("What "+tmFirst(t)+" reviews", t.Reviews)
			}
			if len(t.Expertise) > 0 {
				var names []string
				for _, e := range t.Expertise {
					names = append(names, e.Name)
				}
				lines = append(lines, "", "Expertise")
				for _, w := range wrap(strings.Join(names, " · "), inner-4) {
					lines = append(lines, "  "+w)
				}
			}
			if len(t.Fits) > 0 {
				lines = append(lines, "", "Where "+tmFirst(t)+" fits your code")
				for _, fit := range t.Fits {
					mark := "good fit"
					if !fit.Fit {
						mark = "outside their expertise"
					}
					for _, w := range wrap(fit.Repo+": "+fit.Why+" ("+mark+")", inner-4) {
						lines = append(lines, "  "+w)
					}
				}
			}
			lines = append(lines, "", dimStyle.Render("Guest: simulated from public reviews. Lasagna never posts, mentions or contacts them."))
		}
		lines = append(lines, "", dimStyle.Render("edit lines in the app or the web UI · r refresh · esc back"))
		f.Help = strings.Join(lines, "\n")
		return f.View()
	}
	add("How the people you work with review and write code.")
	lines = append(lines, "")
	if len(m.list) == 0 {
		lines = append(lines, dimStyle.Render("No teammates yet: lasagna teammate add <login>, or Add teammate in the app."))
	}
	for i, t := range m.list {
		head, detail := TeammateLines(t)
		lead := "  "
		if i == m.cursor {
			lead = selStyle.Render("> ")
			head = selStyle.Render(head)
		}
		lines = append(lines, lead+head)
		for _, d := range detail {
			for _, l := range wrap(d, inner-4) {
				lines = append(lines, "    "+dimStyle.Render(l))
			}
		}
		if i == m.cursor && m.confirm {
			lines = append(lines, warnStyle.Render("    remove this teammate? y/n"))
		}
	}
	if m.note != "" {
		lines = append(lines, "", m.note)
	}
	lines = append(lines, "", dimStyle.Render("Built only from what your GitHub login can already see, and kept on this Mac. Profiles describe how someone reviews and writes code; they don't rate anyone."))
	lines = append(lines, "", "enter open · r refresh · s stop · d remove · j/k move · esc close")
	f.Help = strings.Join(lines, "\n")
	return f.View()
}
