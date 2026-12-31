// Package setup is the node's config, and the checks that the machine can
// run agents in the repos Lasagna knows.
package setup

import (
	"os"
	"path/filepath"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
	"gopkg.in/yaml.v3"
)

// Repo is one main checkout Lasagna knows: learned the first time a work's
// agent edited in it, or cloned there for a work.
type Repo struct {
	Name string `yaml:"name"`
	Path string `yaml:"path"`
	// BuildBox tunes how the repo's commands go to a build box.
	BuildBox RepoBuildBox `yaml:"build_box,omitempty"`
}

// RepoBuildBox is a repo's build box settings: more programs that count as
// heavy (they run on the box), beyond Lasagna's own list.
type RepoBuildBox struct {
	Heavy []string `yaml:"heavy,omitempty"`
}

// Config is the node's config file.
type Config struct {
	DefaultAgent string `yaml:"default_agent,omitempty"`
	// Workdir is where your code lives (Your Lasagna): where Lasagna
	// clones repos and works' agents can look. Empty until chosen.
	Workdir string `yaml:"workdir"`
	Repos   []Repo `yaml:"repos"`
	Jira    Jira   `yaml:"jira,omitempty"`
	// Mouse turns tmux's mouse mode on for Lasagna's server. Unset means
	// on.
	Mouse *bool `yaml:"mouse,omitempty"`
	// Web is the web UI served to your other devices.
	Web Web `yaml:"web,omitempty"`
	// Remote is the main machine this one joined, if any.
	Remote Remote `yaml:"remote,omitempty"`
	// Helpers are the other models works' agents may hand tasks to through
	// brigade.
	Helpers Helpers `yaml:"helpers,omitempty"`
	// BuildBox is which commands run on a work's build box, beside
	// Lasagna's own list.
	BuildBox BuildBox `yaml:"build_box,omitempty"`
	// Appearance is the look every UI on this machine uses.
	Appearance Appearance `yaml:"appearance,omitempty"`
	// Updates is how this machine looks for and installs new versions.
	Updates Updates `yaml:"updates,omitempty"`
	// Use is how this machine's Lasagna is used: Settings > Your Lasagna.
	Use Use `yaml:"use,omitempty"`
	// Voice is the speech-to-text setup: Settings > Voice.
	Voice Voice `yaml:"voice,omitempty"`
	// Workshop is how the workshop spends on build boxes for subtasks.
	Workshop Workshop `yaml:"workshop,omitempty"`
}

// Workshop is the workshop's build-box spending. BoxBudgetPerDay caps what
// boxes Lasagna makes for subtasks may cost in a day, in USD (0 means the
// default, a negative value means none are made); BoxProvider is the cloud
// provider to make them on ("" picks daytona when its key is set).
type Workshop struct {
	BoxBudgetPerDay float64 `yaml:"box_budget_per_day,omitempty"`
	BoxProvider     string  `yaml:"box_provider,omitempty"`
}

// DefaultBoxBudgetPerDay is the daily cap on subtask boxes when unset.
const DefaultBoxBudgetPerDay = 25.0

// BoxBudget is the daily cap on subtask boxes, in USD; 0 makes none.
func (w Workshop) BoxBudget() float64 {
	switch {
	case w.BoxBudgetPerDay < 0:
		return 0
	case w.BoxBudgetPerDay == 0:
		return DefaultBoxBudgetPerDay
	}
	return w.BoxBudgetPerDay
}

// Voice is the Voice setting. Model is the chosen Whisper model; Engine is
// whisper-server's path when it isn't found on its own; IdleMinutes is how
// long whisper-server stays loaded after its last use (zero is two hours).
type Voice struct {
	Model       string `yaml:"model,omitempty"`
	Engine      string `yaml:"engine,omitempty"`
	IdleMinutes int    `yaml:"idle_minutes,omitempty"`
}

// Use is the Your Lasagna setting. Mode is developer (unset) or everyday;
// Show holds only the switches turned away from the mode's preset; Folder
// overrides the default for standalone files (Developer uses Workdir when set).
type Use struct {
	Mode   string          `yaml:"mode,omitempty"`
	Show   map[string]bool `yaml:"show,omitempty"`
	Folder string          `yaml:"folder,omitempty"`
}

// Updates is the update settings every UI on the machine shares, and the
// answers given to the versions offered. AutoCheck unset means on;
// Channel is stable (unset) or beta.
type Updates struct {
	AutoCheck    *bool  `yaml:"auto_check,omitempty"`
	AutoInstall  bool   `yaml:"auto_install,omitempty"`
	Channel      string `yaml:"channel,omitempty"`
	Skipped      string `yaml:"skipped,omitempty"`
	SnoozedUntil int64  `yaml:"snoozed_until,omitempty"`
	Prompted     string `yaml:"prompted,omitempty"`
}

// Checks reports whether the daemon looks for new versions by itself.
func (u Updates) Checks() bool { return u.AutoCheck == nil || *u.AutoCheck }

// Appearance is the machine's look: Mode is system, light or dark (unset
// means system), and Theme a built-in theme's id (unset means Lasagna).
type Appearance struct {
	Mode  string `yaml:"mode,omitempty"`
	Theme string `yaml:"theme,omitempty"`
}

// BuildBox is the person's changes to the heavy-command list: Off turns
// Lasagna's own commands off, Heavy adds more. Every repo's works use it.
type BuildBox struct {
	Off   []string `yaml:"off,omitempty"`
	Heavy []string `yaml:"heavy,omitempty"`
	// EveryTask gives every task a build box of its own, and keeps heavy
	// commands off this Mac.
	EveryTask bool `yaml:"every_task,omitempty"`
	// Image names an image of your own at the provider that new boxes start
	// from (Daytona), with your repos' tools and downloads already in it:
	// setting a box up then only adds what's missing.
	Image string `yaml:"image,omitempty"`
}

// Helpers is the helpers setting: Enabled unset means on wherever brigade
// is installed, and an empty Allowed means every agent of its roster.
type Helpers struct {
	Enabled *bool    `yaml:"enabled,omitempty"`
	Allowed []string `yaml:"allowed,omitempty"`
}

// HelpersOn reports whether works get helpers by default.
func (c Config) HelpersOn() bool { return c.Helpers.Enabled == nil || *c.Helpers.Enabled }

// Web says whether the daemon serves the web UI on every interface, on
// which port, and which host its link names. Enabled is changed with
// `lasagna web on|off` or from the Mac app or web UI.
type Web struct {
	Enabled bool `yaml:"enabled,omitempty"`
	// Port is the port it listens on; zero means the daemon's own, or the
	// next free one.
	Port int `yaml:"port,omitempty"`
	// Host is the name or address the link names; empty means this
	// machine's primary IP address.
	Host string `yaml:"host,omitempty"`
}

// MouseOn reports whether Lasagna's tmux server takes the mouse.
func (c Config) MouseOn() bool { return c.Mouse == nil || *c.Mouse }

// Jira says how this machine reaches Jira and how new tickets are made.
type Jira struct {
	// IssueType is the type a new work's ticket gets; empty means Task.
	IssueType string `yaml:"issue_type,omitempty"`
	// Via is how Jira is reached, found by setup: acli, connector (Claude's
	// Atlassian connector, used by the agents) or none. Empty is a config
	// from before setup looked, which means acli.
	Via string `yaml:"via,omitempty"`
	// Checked is when setup found Via (RFC 3339).
	Checked string `yaml:"checked,omitempty"`
}

// JiraVia is how Jira is reached, with a config from before setup looked
// meaning acli, as Lasagna used then.
func (c Config) JiraVia() string {
	if c.Jira.Via == "" {
		return JiraACLI
	}
	return c.Jira.Via
}

// Repo returns the repo called name.
func (c Config) Repo(name string) (Repo, bool) {
	for _, r := range c.Repos {
		if r.Name == name {
			return r, true
		}
	}
	return Repo{}, false
}

// ConfigPath is the config file in the state dir.
func ConfigPath(home string) string { return filepath.Join(home, "config.yaml") }

// Load reads the config. A missing file is os.ErrNotExist.
func Load(home string) (Config, error) {
	var c Config
	b, err := os.ReadFile(ConfigPath(home))
	if err != nil {
		return c, err
	}
	return c, yaml.Unmarshal(b, &c)
}

// Save writes the config.
func Save(home string, c Config) error {
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	return fsutil.WriteFile(ConfigPath(home), append([]byte("# Lasagna's settings. Change them in the app.\n"), b...), 0o600)
}

// Remote is the main machine this one joined with `lasagna join`. Its daemon
// keeps a connection open to the main's. Empty means it joined none.
type Remote struct {
	Main   string `yaml:"main,omitempty"`
	NodeID string `yaml:"node_id,omitempty"`
	Name   string `yaml:"name,omitempty"`
	Token  string `yaml:"token,omitempty"`
	// CA pins the main's node certificate authority (its SHA-256): the
	// connection is TLS with this node's certificate, checked both ways.
	// Empty for a node that joined before that, which connects over plain
	// HTTP with its token until it joins again.
	CA string `yaml:"ca,omitempty"`
	// Socket is a unix socket tried before Main (a cloud machine's tunnel).
	Socket string `yaml:"socket,omitempty"`
}
