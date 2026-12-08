package setup

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Options for one run of setup.
type Options struct {
	Workdir string
	Depth   int
	Home    string // state dir the config goes in
	In      io.Reader
	Out     io.Writer
	// Interactive offers to run fixes that need the person's terminal.
	Interactive bool
	Run         Runner
}

// Run is `lasagna setup`: find the repos, check the machine, offer fixes,
// write the config. Failed checks don't stop it: the config is written and
// the list says what still needs doing.
func Run(o Options) (Config, error) {
	if o.Run == nil {
		o.Run = Exec
	}
	if o.Depth == 0 {
		o.Depth = 2
	}
	dir, err := filepath.Abs(o.Workdir)
	if err != nil {
		return Config{}, err
	}
	repos, err := Discover(dir, o.Depth)
	if err != nil {
		return Config{}, err
	}
	fmt.Fprintf(o.Out, "Work dir %s: %d repos\n", dir, len(repos))
	for _, r := range repos {
		fmt.Fprintf(o.Out, "  %s\n", r.Name)
	}

	checks := Checks(o.Run, repos)
	in := bufio.NewReader(o.In)
	for i, c := range checks {
		if c.OK || len(c.Run) == 0 || !o.Interactive {
			continue
		}
		fmt.Fprintf(o.Out, "\n%s: %s. Run `%s` now? [y/N] ", c.Name, c.Detail, c.Fix)
		answer, _ := in.ReadString('\n')
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(answer)), "y") {
			continue
		}
		cmd := exec.Command(c.Run[0], c.Run[1:]...)
		cmd.Dir = c.Dir
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		_ = cmd.Run()
		checks[i] = recheck(o.Run, repos, c)
	}

	var failing []Check
	for _, c := range checks {
		if !c.OK {
			failing = append(failing, c)
		}
	}
	if len(failing) == 0 {
		fmt.Fprintln(o.Out, "\nReady: tmux, git, Claude and gh are set up for every repo.")
	} else {
		fmt.Fprintln(o.Out, "\nBefore you start:")
		for _, c := range failing {
			fmt.Fprintf(o.Out, "  ✗ %s: %s\n      %s\n", c.Name, c.Detail, c.Fix)
		}
	}

	// A rerun refreshes the work dir and its repos and keeps every other
	// setting: the joined main, helpers, theme, updates and the rest.
	cfg := Config{}
	if prev, err := Load(o.Home); err == nil {
		cfg = prev
	}
	cfg.Workdir, cfg.Repos = dir, repos
	for _, c := range checks {
		if c.Name == "Jira" {
			cfg.Jira.Via, cfg.Jira.Checked = c.Value, time.Now().UTC().Format(time.RFC3339)
			if c.OK {
				fmt.Fprintf(o.Out, "Jira: %s.\n", c.Detail)
			}
		}
	}
	if err := Save(o.Home, cfg); err != nil {
		return cfg, err
	}
	fmt.Fprintf(o.Out, "\nWrote %s. Next: run `lasagna`.\n", ConfigPath(o.Home))
	return cfg, nil
}

// recheck runs the checks again and returns the one named like c.
func recheck(run Runner, repos []Repo, c Check) Check {
	for _, n := range Checks(run, repos) {
		if n.Name == c.Name {
			return n
		}
	}
	return c
}
