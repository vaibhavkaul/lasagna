// Package uninstall removes Lasagna from a machine: its daemon, its tmux
// server, the folders it pre-trusted in Claude Code's config, the works'
// worktrees and branches, its state directory and its binary. It refuses
// while a work holds changes that exist nowhere else.
package uninstall

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/config"
	"github.com/vaibhavkaul/lasagna/internal/pidfile"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/work"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// Options say what to remove. Zero values mean the real locations.
type Options struct {
	Home         string // state directory
	Socket       string // tmux socket
	ClaudeConfig string // Claude Code's ~/.claude.json
	// Binary is removed when it is BinDir/lasagna, the folder install.sh
	// uses; a binary run from anywhere else (a build, go install) is left.
	Binary, BinDir string
	KeepWorks      bool // leave work folders, worktrees and branches
	Force          bool // remove works even with changes found nowhere else
}

// Plan is what Run will do, worked out before anything changes.
type Plan struct {
	Options
	Works []api.Work
	// Unsafe names each worktree holding uncommitted changes or commits
	// that are on no other branch and no remote.
	Unsafe []string
	// RemoveBinary is true when the binary is install.sh's.
	RemoveBinary bool
}

func (o *Options) defaults() {
	if o.Home == "" {
		o.Home = config.Home()
	}
	if o.Socket == "" {
		o.Socket = config.Socket()
	}
	if o.ClaudeConfig == "" {
		o.ClaudeConfig = work.ClaudeConfigPath()
	}
	if o.BinDir == "" {
		h, _ := os.UserHomeDir()
		o.BinDir = filepath.Join(h, ".local", "bin")
	}
	if o.Binary == "" {
		if exe, err := os.Executable(); err == nil {
			o.Binary = exe
		}
	}
}

// Prepare works out the plan and checks every work for changes that would
// be lost.
func Prepare(o Options) (Plan, error) {
	o.defaults()
	p := Plan{Options: o}
	if db, err := openIfThere(o.Home); err != nil {
		return p, err
	} else if db != nil {
		works, err := db.List()
		db.Close()
		if err != nil {
			return p, err
		}
		p.Works = works
	}
	if !o.KeepWorks {
		for _, w := range p.Works {
			for _, r := range w.Repos {
				if why := unsafe(r); why != "" {
					p.Unsafe = append(p.Unsafe, fmt.Sprintf("%s (%s, branch %s): %s", r.Worktree, w.Summary, r.Branch, why))
				}
			}
		}
	}
	p.RemoveBinary = sameFile(o.Binary, filepath.Join(o.BinDir, "lasagna"))
	return p, nil
}

func openIfThere(home string) (*store.Store, error) {
	if _, err := os.Stat(config.DBPath(home)); err != nil {
		return nil, nil
	}
	return store.Open(config.DBPath(home))
}

// unsafe says why removing a worktree would lose work, or "" when it
// wouldn't.
func unsafe(r api.WorkRepo) string { return worktree.Unsaved(r.Path, r.Worktree, r.Branch) }

// Describe prints the plan.
func (p Plan) Describe(w io.Writer) {
	fmt.Fprintln(w, "This removes:")
	fmt.Fprintf(w, "  - the Lasagna daemon and every session on tmux socket %q\n", p.Socket)
	fmt.Fprintf(w, "  - Lasagna's trusted folders in %s (only those under %s)\n", p.ClaudeConfig, p.Home)
	if p.KeepWorks {
		fmt.Fprintf(w, "  - %s, except its work folder, which keeps %d work(s) and their worktrees\n", p.Home, len(p.Works))
	} else {
		for _, wk := range p.Works {
			for _, r := range wk.Repos {
				fmt.Fprintf(w, "  - worktree %s, and branch %s if it is merged\n", r.Worktree, r.Branch)
			}
		}
		fmt.Fprintf(w, "  - %s (%d work(s))\n", p.Home, len(p.Works))
	}
	if p.RemoveBinary {
		fmt.Fprintf(w, "  - %s\n", p.Binary)
	}
	fmt.Fprintln(w, "Your repos' main checkouts, your Claude settings and your conversations are not touched.")
}

// Run carries out the plan. It refuses when a work would lose changes,
// unless Force.
func Run(p Plan, w io.Writer) error {
	if len(p.Unsafe) > 0 && !p.Force {
		return fmt.Errorf("these worktrees hold work that exists nowhere else:\n  %s\npush or remove it first, run with --keep-works to leave works in place, or --force to remove them anyway",
			strings.Join(p.Unsafe, "\n  "))
	}
	var errs []error
	if stopped, err := StopDaemon(p.Home); err != nil {
		errs = append(errs, err)
	} else if stopped {
		fmt.Fprintln(w, "Stopped the daemon.")
	}
	if _, err := (tmux.Tmux{Socket: p.Socket}).Run("kill-server"); err == nil {
		fmt.Fprintf(w, "Ended every session on tmux socket %q.\n", p.Socket)
	} else if !tmux.NoServer(err) && !strings.Contains(err.Error(), "no server") && !strings.Contains(err.Error(), "No such file") {
		errs = append(errs, err)
	}
	if removed, err := work.UnTrustUnder(p.ClaudeConfig, p.Home); err != nil {
		errs = append(errs, err)
	} else if len(removed) > 0 {
		fmt.Fprintf(w, "Removed %d trusted folder(s) from %s.\n", len(removed), p.ClaudeConfig)
	}
	if !p.KeepWorks {
		for _, wk := range p.Works {
			for _, r := range wk.Repos {
				errs = append(errs, removeWorktree(r, p.Force, w))
			}
		}
	}
	if err := removeHome(p.Home, p.KeepWorks); err != nil {
		errs = append(errs, err)
	} else {
		fmt.Fprintf(w, "Removed %s.\n", p.Home)
	}
	if p.RemoveBinary {
		if err := os.Remove(p.Binary); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		} else {
			fmt.Fprintf(w, "Removed %s.\n", p.Binary)
		}
	}
	return errors.Join(errs...)
}

// StopDaemon stops the daemon whose pid file is in home, when that process
// is still a lasagna daemon.
func StopDaemon(home string) (bool, error) {
	proc := pidfile.Signal(config.PIDPath(home), syscall.SIGTERM, "lasagna", "daemon")
	if proc == nil {
		return false, nil // gone, or the pid now belongs to something else
	}
	for i := 0; i < 40; i++ {
		if proc.Signal(syscall.Signal(0)) != nil {
			return true, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true, proc.Signal(syscall.SIGKILL)
}

func removeWorktree(r api.WorkRepo, force bool, w io.Writer) error {
	if _, err := os.Stat(r.Worktree); err == nil {
		args := []string{"worktree", "remove", r.Worktree}
		if force {
			args = append(args, "--force")
		}
		if out, err := gitOut(r.Path, args...); err != nil {
			return fmt.Errorf("git worktree remove %s: %w: %s", r.Worktree, err, strings.TrimSpace(out))
		}
		fmt.Fprintf(w, "Removed worktree %s.\n", r.Worktree)
	}
	_, _ = gitOut(r.Path, "worktree", "prune")
	if _, err := gitOut(r.Path, "branch", "-d", r.Branch); err == nil {
		fmt.Fprintf(w, "Deleted branch %s in %s.\n", r.Branch, r.Path)
	} else if exists, _ := gitOut(r.Path, "branch", "--list", r.Branch); strings.TrimSpace(exists) != "" {
		fmt.Fprintf(w, "Kept branch %s in %s: it isn't merged.\n", r.Branch, r.Path)
	}
	return nil
}

// removeHome removes the state directory, or everything in it but the work
// folder when keep.
func removeHome(home string, keep bool) error {
	if !keep {
		return os.RemoveAll(home)
	}
	entries, err := os.ReadDir(home)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if e.Name() == "work" {
			continue
		}
		errs = append(errs, os.RemoveAll(filepath.Join(home, e.Name())))
	}
	return errors.Join(errs...)
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return string(out), err
}

func sameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}
