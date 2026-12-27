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
	// Agent sets the initial default for a managed machine.
	Agent string
	// CodeFolder, when set, is saved as where your code lives (a machine
	// set up without its apps, like a cloud machine, says it here).
	CodeFolder string
	Home       string // state dir the config goes in
	In         io.Reader
	Out        io.Writer
	// Interactive offers to run fixes that need the person's terminal.
	Interactive bool
	Run         Runner
}

// Run is `lasagna setup`: check the machine and the repos Lasagna knows,
// offer fixes, and note how Jira is reached. It doesn't look for repos:
// Lasagna learns each one the first time a work's agent edits in it.
// Failed checks don't stop it: the config is written and the list says
// what still needs doing.
func Run(o Options) (Config, error) {
	if o.Run == nil {
		o.Run = Exec
	}
	// Every other setting is kept: the joined main, helpers, theme,
	// updates and the rest.
	cfg, err := Load(o.Home)
	if err != nil && !os.IsNotExist(err) {
		return Config{}, fmt.Errorf("reading existing Lasagna settings: %w", err)
	}
	if o.CodeFolder != "" {
		folder := o.CodeFolder
		if folder == "~" || strings.HasPrefix(folder, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return Config{}, err
			}
			folder = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(folder, "~"), "/"))
		}
		dir, err := filepath.Abs(folder)
		if err != nil {
			return Config{}, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Config{}, err
		}
		cfg.Workdir = dir
		if cfg.Use.Mode == "" {
			cfg.Use.Mode = "developer"
		}
	}
	repos := cfg.Repos
	if cfg.Workdir != "" {
		fmt.Fprintf(o.Out, "Your code lives in %s.\n", cfg.Workdir)
	}
	fmt.Fprintf(o.Out, "Lasagna knows %d repos.\n", len(repos))

	if o.Agent != "" {
		cfg.DefaultAgent = o.Agent
	}
	opts := CheckOptions{Agent: o.Agent}
	checks := ChecksWith(o.Run, repos, opts)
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
		checks[i] = recheck(o.Run, repos, c, opts)
	}

	var failing []Check
	for _, c := range checks {
		if c.Name == "lead agent" {
			fmt.Fprintln(o.Out, c.Detail)
		}
		if !c.OK {
			failing = append(failing, c)
		}
	}
	if len(failing) == 0 {
		fmt.Fprintln(o.Out, "\nReady: the machine and repo checks passed.")
	} else {
		fmt.Fprintln(o.Out, "\nBefore you start:")
		for _, c := range failing {
			fmt.Fprintf(o.Out, "  ✗ %s: %s\n      %s\n", c.Name, c.Detail, c.Fix)
		}
	}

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
func recheck(run Runner, repos []Repo, c Check, opts CheckOptions) Check {
	for _, n := range ChecksWith(run, repos, opts) {
		if n.Name == c.Name {
			return n
		}
	}
	return c
}
