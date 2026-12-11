package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/config"
	"github.com/vaibhavkaul/lasagna/internal/macapp"
	"github.com/vaibhavkaul/lasagna/internal/release"
	"github.com/vaibhavkaul/lasagna/internal/selfupdate"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/uninstall"
	"github.com/vaibhavkaul/lasagna/internal/update"
)

// notesLines is how much of a release's notes update shows.
const notesLines = 20

func runUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	var o updateOpts
	fs.BoolVar(&o.force, "force", false, "install even from a dev build, or with approvals waiting")
	fs.BoolVar(&o.restartOnly, "restart-only", false, "don't download: restart the daemon and Lasagna's panes on this binary")
	fs.BoolVar(&o.downloadOnly, "download-only", false, "download and check the latest release, ready to install, and stop there")
	fs.BoolVar(&o.revert, "revert", false, "go back to the version the last update replaced")
	fs.BoolVar(&o.json, "json", false, "report progress as JSON, one event per line (for the Mac app)")
	popup := fs.Bool("popup", false, "wait for Enter at the end (the rail's U popup)")
	_ = fs.Parse(args)
	r := &reporter{out: os.Stdout, json: o.json}
	err := doUpdate(o, r)
	if err != nil && o.json {
		r.event(selfupdate.Event{Stage: selfupdate.StageError, Error: err.Error()})
	}
	if *popup {
		if err != nil {
			fmt.Println("\nlasagna:", err)
		}
		fmt.Print("\nPress Enter to close.")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		return nil
	}
	return err
}

type updateOpts struct {
	force, restartOnly, downloadOnly, revert, json bool
}

// reporter is where an update says how it goes: lines of text, or with
// --json one selfupdate.Event per line.
type reporter struct {
	out   io.Writer
	json  bool
	stage string
}

// say is a line of news.
func (r *reporter) say(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if r.json {
		r.event(selfupdate.Event{Stage: selfupdate.StageInfo, Message: strings.TrimSpace(msg)})
		return
	}
	fmt.Fprintln(r.out, msg)
}

// event reports a stage: every event as JSON, or a line of text when the
// stage (or the file downloading) changes.
func (r *reporter) event(e selfupdate.Event) {
	if r.json {
		b, _ := json.Marshal(e)
		fmt.Fprintln(r.out, string(b))
		return
	}
	// Download progress repeats its stage and file: one line each.
	key := e.Stage + " " + e.Message
	if r.stage == key || e.Stage == selfupdate.StageInfo {
		return
	}
	r.stage = key
	switch e.Stage {
	case selfupdate.StageDownloading:
		fmt.Fprintf(r.out, "Downloading %s…\n", e.Message)
	case selfupdate.StageVerifying:
		fmt.Fprintf(r.out, "Checking %s against the release's checksums.\n", e.Message)
	case selfupdate.StageInstalling:
		if e.Message != "" {
			fmt.Fprintln(r.out, e.Message+".")
		}
	}
}

// updatePaths is where this machine's update goes: the state directory,
// this binary, and ~/Applications for the app (unless it's left alone).
func updatePaths(exe string) selfupdate.Paths {
	p := selfupdate.Paths{Home: config.Home(), Exe: exe}
	if !macapp.Skipped() {
		p.AppDir = macapp.Dir()
	}
	return p
}

// doUpdate installs the latest release on this machine's channel over this
// binary and restarts Lasagna's own parts on it: the daemon, and every
// rail, work pane and welcome pane. Agents keep running. The release is
// downloaded and checked in full before anything is replaced.
func doUpdate(o updateOpts, r *reporter) error {
	unlock, err := updateLock(config.Home())
	if err != nil {
		return err
	}
	defer unlock()
	exe, err := release.Executable()
	if err != nil {
		return err
	}
	paths := updatePaths(exe)
	tag := version
	switch {
	case o.revert:
		tag = selfupdate.Previous(paths.Home)
		if tag == "" {
			return errors.New("there's no previous version to go back to")
		}
		r.say("Going back from lasagna %s to %s.", version, tag)
	case !o.restartOnly:
		cfg, _ := setup.Load(paths.Home)
		channel := release.NormalizeChannel(cfg.Updates.Channel)
		r.event(selfupdate.Event{Stage: selfupdate.StageChecking, Message: channel})
		rel, err := release.LatestOn(channel)
		if err != nil {
			return err
		}
		newer, ok := release.Newer(rel.Tag, version)
		older, _ := release.Newer(version, rel.Tag)
		switch {
		case ok && older:
			// GitHub can answer with the previous release for a while after
			// a new one is out, and a test build is labelled ahead of the
			// release. Never go backwards, even with --force: --revert is
			// the way back.
			if r.json {
				r.event(selfupdate.Event{Stage: selfupdate.StageUpToDate, Version: version})
			} else {
				fmt.Fprintf(r.out, "lasagna %s is newer than the latest release GitHub reports (%s); nothing to install. If a release just came out, try again in a few minutes.\n", version, rel.Tag)
			}
			return nil
		case !ok && !o.force:
			return fmt.Errorf("this lasagna is a %q build, which can't be compared with %s; run `lasagna update --force` to install %s", version, rel.Tag, rel.Tag)
		case ok && !newer && !o.force:
			if r.json {
				r.event(selfupdate.Event{Stage: selfupdate.StageUpToDate, Version: version})
			} else {
				fmt.Fprintf(r.out, "lasagna %s is the latest release.\n", version)
			}
			if macapp.Missing() && !o.downloadOnly {
				if msg := macapp.Update(rel.Tag); msg != "" {
					r.say("%s", msg)
				}
			}
			return nil
		}
		tag = rel.Tag
		if o.downloadOnly {
			_, err := selfupdate.Prepare(paths, tag, r.event)
			return err
		}
		r.say("Updating lasagna %s -> %s\n", version, rel.Tag)
		if !r.json {
			if notes := trimLines(rel.Body, notesLines); notes != "" {
				fmt.Fprintln(r.out, notes)
			} else if rel.URL != "" {
				fmt.Fprintln(r.out, "What's new:", rel.URL)
			}
			fmt.Fprintln(r.out)
		}
	}

	// An agent waiting on the user's yes would lose its request when the
	// daemon restarts.
	if c, err := client.Local(); err == nil && c.Health() == nil {
		if works, err := c.List(); err == nil {
			if pending := update.Pending(works); len(pending) > 0 && !o.force {
				return errors.New("approvals are waiting; answer them first, or run with --force:\n  " + strings.Join(pending, "\n  "))
			}
		}
	}

	var res selfupdate.Result
	switch {
	case o.revert:
		_, res, err = selfupdate.Revert(paths, version, r.event)
		if err != nil {
			return err
		}
		// Going back means the version left isn't wanted: don't offer it
		// again (a newer one still is).
		if cfg, err := setup.Load(paths.Home); err == nil {
			cfg.Updates.Skipped, cfg.Updates.Prompted = version, version
			_ = setup.Save(paths.Home, cfg)
		}
	case !o.restartOnly:
		// Download and check everything first: a failure here leaves the
		// installed version as it was.
		staged, err := selfupdate.Prepare(paths, tag, r.event)
		if err != nil {
			return err
		}
		res, err = selfupdate.Install(paths, staged, version, r.event)
		if err != nil {
			return err
		}
	}
	if !o.restartOnly {
		r.say("Installed %s to %s.", tag, exe)
		switch {
		case res.AppError != nil:
			r.say("lasagna: warning: the Mac app wasn't updated: %v", res.AppError)
		case res.AppWaiting:
			r.say("Lasagna.app %s is ready: quit Lasagna.app to finish updating.", tag)
		case res.AppInstalled:
			r.say("Installed Lasagna.app %s to %s.", tag, filepath.Join(macapp.Dir(), macapp.Name))
		}
	}

	r.event(selfupdate.Event{Stage: selfupdate.StageRestarting, Version: tag, Message: "Restarting the daemon; agents keep running"})
	t := tmux.Tmux{Socket: config.Socket()}
	panes, err := update.Panes(t)
	if err != nil {
		return err
	}
	stopped, err := uninstall.StopDaemon(config.Home())
	if err != nil {
		return fmt.Errorf("stopping the daemon: %w", err)
	}
	restarted := false
	if stopped || len(panes) > 0 {
		// The new daemon reads the same database and socket, and finds the
		// works' sessions where the old one left them.
		if _, err := ensureDaemon(); err != nil {
			return err
		}
		restarted = true
	}
	n, err := update.Respawn(t, func(role string) string { return tmux.Quote(exe) + " " + role })
	if err != nil {
		return fmt.Errorf("restarting Lasagna's panes: %w", err)
	}

	msg := fmt.Sprintf("lasagna %s.", tag)
	if !o.restartOnly {
		msg = fmt.Sprintf("lasagna %s -> %s.", version, tag)
	}
	if restarted {
		msg += " Daemon restarted."
	}
	msg += fmt.Sprintf(" %d Lasagna pane%s refreshed; agents untouched.", n, plural(n))
	if r.json {
		if res.AppWaiting {
			r.event(selfupdate.Event{Stage: selfupdate.StageRelaunch, Version: tag, Message: "Lasagna.app waits beside the running app"})
		}
		r.event(selfupdate.Event{Stage: selfupdate.StageDone, Version: tag, Message: msg})
	} else {
		fmt.Fprintln(r.out, "\n"+msg)
	}
	return nil
}

// updateLock makes sure one update runs at a time on this machine, whether
// it was started here, from the rail or from the main machine: it holds an
// exclusive lock on <home>/update.lock until the update ends.
func updateLock(home string) (func(), error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(home, "update.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("an update is already running on this machine")
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

func trimLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
