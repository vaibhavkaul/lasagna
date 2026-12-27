package daemon

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
)

// Which Claude Code the agents run, and what happens when one doesn't
// start.
//
// Agents start by the absolute path the daemon resolved (claudebin), not
// whatever `claude` the tmux server's PATH finds first. An agent that is
// still "starting" after startStall with no hook, nothing on its pane and
// no CPU used (a binary macOS holds at launch for a Gatekeeper dialog sits
// at _dyld_start like that) is restarted once; a second stall ends the
// work with an error that names the binary and the quarantine fix.

// startStall is how long an agent may start before the watchdog looks.
var startStall = 45 * time.Second

// claudeEvery is how often the daemon checks its Claude Code again.
const claudeEvery = 10 * time.Minute

// claudeState is what the daemon knows of its Claude Code, and the starts
// it watches.
type claudeState struct {
	mu      sync.Mutex
	install *api.ClaudeInstall
	starts  map[string]*startWatch
	// failed is why a work's agent didn't start, kept so the poll, which
	// rewrites each work's error, keeps it.
	failed map[string]string
}

// startWatch is one agent start the watchdog follows until its first hook.
type startWatch struct {
	at      time.Time
	command string
	prompt  string
	mode    string
	retried bool
}

var claudeStates sync.Map // *Server -> *claudeState

func (s *Server) claudeState() *claudeState {
	v, _ := claudeStates.LoadOrStore(s, &claudeState{starts: map[string]*startWatch{}, failed: map[string]string{}})
	return v.(*claudeState)
}

// CheckClaude resolves the Claude Code to launch and checks how it's
// installed. The daemon does it when it starts and every claudeEvery; a
// daemon without ClaudeCheck (tests) launches plain claude.
func (s *Server) CheckClaude() *api.ClaudeInstall {
	if s.ClaudeCheck == nil {
		return nil
	}
	in := s.ClaudeCheck()
	claudebin.Set(in.Path)
	st := s.claudeState()
	st.mu.Lock()
	st.install = &in
	st.mu.Unlock()
	return &in
}

// KeepClaude checks the Claude Code again every claudeEvery until ctx
// ends, so an install or `claude update` is picked up without a restart.
func (s *Server) KeepClaude(ctx context.Context) {
	for {
		s.CheckClaude()
		select {
		case <-ctx.Done():
			return
		case <-time.After(claudeEvery):
		}
	}
}

// claudeInstall is the Claude Code as last checked, or nil.
func (s *Server) claudeInstall() *api.ClaudeInstall {
	st := s.claudeState()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.install
}

// claudeCommand puts the resolved path in place of a command's leading
// "claude".
func claudeCommand(command string) string {
	p := claudebin.Path()
	if p == claudebin.Name {
		return command
	}
	rest, ok := strings.CutPrefix(command, claudebin.Name)
	if !ok || (rest != "" && rest[0] != ' ') {
		return command
	}
	return claudebin.Command(p) + rest
}

// watchStart follows a Claude agent just started, until its first hook.
func (s *Server) watchStart(id, command, prompt, mode string) {
	st := s.claudeState()
	st.mu.Lock()
	defer st.mu.Unlock()
	retried := false
	if old := st.starts[id]; old != nil {
		retried = old.retried
	}
	st.starts[id] = &startWatch{at: time.Now(), command: command, prompt: prompt, mode: mode, retried: retried}
	delete(st.failed, id)
}

// started is a work's first hook: its agent is up.
func (s *Server) started(id string) {
	st := s.claudeState()
	st.mu.Lock()
	delete(st.starts, id)
	st.mu.Unlock()
}

// startProblem is why a work's agent didn't start, if it didn't.
func (s *Server) startProblem(id string) string {
	st := s.claudeState()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.failed[id]
}

// watchStarts restarts each agent that stalled while starting, once, and
// ends the work with an error when it stalls again. Watch calls it.
func (s *Server) watchStarts(now time.Time) {
	st := s.claudeState()
	st.mu.Lock()
	var due []string
	for id, w := range st.starts {
		if now.Sub(w.at) >= startStall {
			due = append(due, id)
		}
	}
	st.mu.Unlock()
	for _, id := range due {
		w, err := s.Store.Get(id)
		if err != nil || w.Status != api.StatusStarting {
			s.started(id)
			continue
		}
		pane, err := s.agentPane(w)
		if err != nil {
			s.started(id) // gone: the reaper ends it
			continue
		}
		if !s.startStalled(pane) {
			continue // slow but alive: look again next time
		}
		st.mu.Lock()
		sw := st.starts[id]
		st.mu.Unlock()
		if sw == nil {
			continue
		}
		if !sw.retried {
			s.restartStalled(w, sw)
		} else {
			s.failStart(w)
		}
	}
}

// restartStalled starts a stalled agent again, telling the user so in the
// work's status.
func (s *Server) restartStalled(w api.Work, sw *startWatch) {
	s.changing.Lock()
	defer s.changing.Unlock()
	_, _ = s.Tmux.Run("kill-session", "-t", "="+w.Session)
	st := s.claudeState()
	st.mu.Lock()
	sw.retried = true
	st.mu.Unlock()
	_ = s.setStatus(w.ID, api.StatusStarting, fmt.Sprintf("Claude didn't start in %v; trying once more", startStall))
	if err := s.start(w, sw.command, sw.prompt, sw.mode); err != nil {
		s.failStart(w)
	}
}

// failStart ends a work whose agent stalled twice, with an error that says
// which claude and how to unblock it.
func (s *Server) failStart(w api.Work) {
	_, _ = s.Tmux.Run("kill-session", "-t", "="+w.Session)
	bin := claudebin.Path()
	real := bin
	if r, err := filepath.EvalSymlinks(bin); err == nil {
		real = r
	}
	msg := fmt.Sprintf("Claude didn't start: %s showed nothing and fired no hook, twice. "+
		"If macOS quarantined it, run `xattr -d com.apple.quarantine %s`, then Resume", bin, claudebin.Command(real))
	st := s.claudeState()
	st.mu.Lock()
	delete(st.starts, w.ID)
	st.failed[w.ID] = msg
	st.mu.Unlock()
	_, _ = s.Store.SetError(w.ID, msg)
	_ = s.setStatus(w.ID, api.StatusEnded, "")
	if got, err := s.Store.Get(w.ID); err == nil {
		s.publish("updated", got)
	}
}

var escapes = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// startStalled reports whether an agent's pane shows nothing and its
// processes use no CPU: a start that isn't getting anywhere.
func (s *Server) startStalled(pane string) bool {
	if s.StartStalled != nil {
		return s.StartStalled(pane)
	}
	sc, err := s.capture(pane)
	if err != nil {
		return false
	}
	for _, l := range sc.Text {
		if strings.TrimSpace(escapes.ReplaceAllString(l, "")) != "" {
			return false
		}
	}
	pid, err := s.Tmux.Run("display-message", "-p", "-t", pane, "#{pane_pid}")
	if err != nil {
		return false
	}
	return !treeBusy(atoi(strings.TrimSpace(pid)))
}

// treeBusy reports whether a process or any of its descendants uses CPU.
func treeBusy(root int) bool {
	if root <= 0 {
		return true
	}
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,pcpu=").Output()
	if err != nil {
		return true
	}
	children := map[int][]int{}
	cpu := map[int]float64{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		pid, ppid := atoi(f[0]), atoi(f[1])
		c, _ := strconv.ParseFloat(f[2], 64)
		children[ppid] = append(children[ppid], pid)
		cpu[pid] = c
	}
	total := 0.0
	seen := map[int]bool{}
	for todo := []int{root}; len(todo) > 0; {
		p := todo[0]
		todo = todo[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		todo = append(todo, children[p]...)
		total += cpu[p]
	}
	return total >= 1
}
