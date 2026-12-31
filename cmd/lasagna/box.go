package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxlog"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/shell"
)

// sshPath is the ssh `lasagna box exec` runs (tests swap it).
var sshPath = "/usr/bin/ssh"

// runBox is `lasagna box exec --work <id> -- <command>`: run one command on
// the work's build box, where Lasagna's guard sends heavy commands. The
// daemon gets the box ready (wakes it, syncs this Mac's edits across);
// the command runs over ssh in the same place on the box as the current
// directory here, with its output streamed and its exit code returned;
// then files the box wrote come back before it returns.
func runBox(args []string) error {
	if len(args) > 0 && args[0] == "cat" {
		return boxCat(args[1:])
	}
	if len(args) < 1 || args[0] != "exec" {
		return errors.New("usage: lasagna box exec --work <id> -- <command> | lasagna box cat [--work <id>] <path>")
	}
	args = args[1:]
	work := ""
	for len(args) > 0 && args[0] != "--" {
		switch {
		case args[0] == "--work" && len(args) > 1:
			work, args = args[1], args[2:]
		case strings.HasPrefix(args[0], "--work="):
			work, args = strings.TrimPrefix(args[0], "--work="), args[1:]
		default:
			return fmt.Errorf("unknown flag %s", args[0])
		}
	}
	if len(args) > 0 {
		args = args[1:]
	}
	if work == "" {
		work = os.Getenv("LASAGNA_WORK")
	}
	if work == "" || len(args) == 0 {
		return errors.New("usage: lasagna box exec --work <id> -- <command>")
	}
	command := strings.Join(args, " ")
	c, err := client.Local()
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	code, err := boxExec(c, work, command, cwd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "lasagna:", err)
		os.Exit(1)
	}
	os.Exit(code)
	return nil
}

// boxCat is `lasagna box cat [--work <id>] <path>`: print a file from the
// work's build box (build output stays there), numbered and capped as the
// box_read tool gives it.
func boxCat(args []string) error {
	work := os.Getenv("LASAGNA_WORK")
	if len(args) > 1 && args[0] == "--work" {
		work, args = args[1], args[2:]
	}
	if work == "" || len(args) != 1 {
		return errors.New("usage: lasagna box cat [--work <id>] <path>")
	}
	p := args[0]
	if !filepath.IsAbs(p) {
		if cwd, err := os.Getwd(); err == nil {
			p = filepath.Join(cwd, p)
		}
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	out, err := c.BoxLook(work, api.BoxLook{Op: api.BoxRead, Path: p})
	if err != nil {
		return err
	}
	if out.Error != "" {
		return errors.New(out.Error)
	}
	fmt.Print(out.Text)
	return nil
}

// boxExec runs command for work and returns its exit code.
func boxExec(c *client.Client, work, command, cwd string) (int, error) {
	stop := showProgress(c, work)
	p, waking, err := c.PrepareBox(work, false)
	if err == nil && waking {
		fmt.Fprintf(os.Stderr, "Waking %s… (about 30s)\n", firstOf(p.Box.Name, p.Box.ID))
		p, _, err = c.PrepareBox(work, true)
	}
	stop()
	if err != nil {
		return 0, err
	}
	if p.Local {
		if p.Reason != "" && p.Box.ID != "" {
			fmt.Fprintf(os.Stderr, "Build box %s isn't available (%s); running this on this Mac.\n", firstOf(p.Box.Name, p.Box.ID), p.Reason)
		}
		return runHere(command, cwd), nil
	}
	remote, ok := RemoteCwd(cwd, p.Dirs)
	if !ok {
		_ = c.DoneBox(work, p.Run)
		return 0, fmt.Errorf("%s isn't in one of this work's worktrees, so it isn't on the box", cwd)
	}
	stopRenew := renewRun(c, work, p.Run)
	// A copy of the output goes to the task's box log, for the app.
	log, lerr := boxlog.Begin(work, command)
	var code int
	if lerr == nil {
		code = runRemote(p, remote, command, log)
		boxlog.End(log, code)
	} else {
		code = runRemote(p, remote, command, nil)
	}
	stopRenew()
	if err := c.DoneBox(work, p.Run); err != nil {
		fmt.Fprintln(os.Stderr, "lasagna: syncing back from the box:", err)
	}
	return code, nil
}

// renewEvery is how often the CLI tells the daemon a box command still
// runs. The daemon holds a run for ten minutes from each renewal, so a
// command killed before it can say it's done stops holding the box soon
// after.
var renewEvery = time.Minute

// renewRun renews a command's run until the returned stop is called.
func renewRun(c *client.Client, work, run string) (stop func()) {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(renewEvery)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				_ = c.RenewBox(work, run)
			}
		}
	}()
	return func() { close(done) }
}

// progressEvery is how often the CLI asks the daemon what a box command
// waits for; a note is printed when it changes, at most every few seconds.
var progressEvery = time.Second

// showProgress prints, on stderr, what the work's box command is waiting
// for (the sync's progress) while it prepares, until the returned stop is
// called.
func showProgress(c *client.Client, work string) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		last, lastAt := "", time.Time{}
		for {
			select {
			case <-done:
				return
			case <-time.After(progressEvery):
			}
			note, err := c.BoxProgress(work)
			if err != nil || note == "" || note == last {
				continue
			}
			if time.Since(lastAt) < 3*progressEvery && sameStem(note, last) {
				continue
			}
			fmt.Fprintln(os.Stderr, note)
			last, lastAt = note, time.Now()
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// sameStem says two progress notes differ only in their counter (the part
// after "…").
func sameStem(a, b string) bool {
	ai, bi := strings.LastIndex(a, "…"), strings.LastIndex(b, "…")
	return ai >= 0 && bi >= 0 && a[:ai] == b[:bi]
}

// RemoteCwd maps a directory in one of the work's worktrees here to the
// same place on the box (dirs maps each worktree to its directory there).
func RemoteCwd(cwd string, dirs map[string]string) (string, bool) {
	cwd = filepath.Clean(cwd)
	best, bestRemote := "", ""
	for local, remote := range dirs {
		l := filepath.Clean(local)
		if (cwd == l || strings.HasPrefix(cwd, l+string(filepath.Separator))) && len(l) > len(best) {
			best, bestRemote = l, remote
		}
	}
	if best == "" {
		return "", false
	}
	rel, _ := filepath.Rel(best, cwd)
	return filepath.ToSlash(filepath.Join(bestRemote, rel)), true
}

// RemoteScript is what runs on the box: note this shell's pid (so a stop
// here can stop the command there), go to the directory and run the
// command in a login shell, which has the tools the box's setup installed.
func RemoteScript(run, dir, command string) string {
	pidFile := "$HOME/.lasagna-runs/" + run
	// The box only holds this Mac's own worktrees, so mise trusts their
	// config files (mise refuses an untrusted mise.toml).
	return "mkdir -p \"$HOME/.lasagna-runs\" && echo $$ > " + pidFile +
		" && export MISE_TRUSTED_CONFIG_PATHS=\"$HOME/lasagna\"" +
		// Without a UTF-8 locale Java can't open non-ASCII file names.
		" && export LANG=C.UTF-8 LC_ALL=C.UTF-8" +
		" && cd " + shell.Quote(dir) + " && exec bash -lc " + shell.Quote(command)
}

func runRemote(p api.BoxPrepare, dir, command string, log io.Writer) int {
	cmd := exec.Command(sshPath, "-F", p.SSHConfig, "-o", "BatchMode=yes", p.Alias, RemoteScript(p.Run, dir, command))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if log != nil {
		// One writer for both, so the log keeps their order.
		lw := &lockedWriter{w: log}
		cmd.Stdout, cmd.Stderr = io.MultiWriter(os.Stdout, lw), io.MultiWriter(os.Stderr, lw)
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "lasagna: ssh:", err)
		return 255
	}
	// A stop here (Claude interrupting it, or stopping a background
	// server) stops the command on the box too.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		select {
		case <-sigs:
			pidFile := "$HOME/.lasagna-runs/" + p.Run
			_ = exec.Command(sshPath, "-F", p.SSHConfig, "-o", "BatchMode=yes", p.Alias,
				"pid=$(cat "+pidFile+" 2>/dev/null) && kill -TERM -- -$pid 2>/dev/null; kill -TERM $pid 2>/dev/null; rm -f "+pidFile).Run()
			_ = cmd.Process.Signal(syscall.SIGTERM)
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	signal.Stop(sigs)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() == 255 {
			fmt.Fprintln(os.Stderr, "lasagna: couldn't reach the build box over ssh")
		}
		return exit.ExitCode()
	}
	if err != nil {
		return 255
	}
	return 0
}

// lockedWriter lets stdout and stderr share one log.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(b)
}

func runHere(command, cwd string) int {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir = cwd
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		return 127
	}
	return 0
}

func firstOf(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
