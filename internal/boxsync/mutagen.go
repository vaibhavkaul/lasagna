package boxsync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/pidfile"
)

// Ignores are never synced: what builds make (they stay on the box, which
// is what makes it fast), secrets (.env files never leave the Mac), and
// tool settings that run commands or load code (a box can't write them
// into the Mac's worktrees for Claude, direnv or an editor to run).
var Ignores = []string{
	"node_modules", "build", "dist", "target", ".gradle", ".next", ".turbo",
	".venv", "__pycache__", ".pytest_cache", ".mypy_cache", ".parcel-cache",
	".env", ".env.*", "*.env",
	".claude", ".mcp.json", ".envrc", ".vscode", ".idea",
}

// Labels mark Lasagna's sessions, so it lists and changes only its own.
const (
	LabelOwner = "lasagna"
	LabelWork  = "lasagna-work"
	LabelBox   = "lasagna-box"
)

// Mutagen runs the mutagen CLI against Lasagna's own daemon: every call
// sets MUTAGEN_DATA_DIRECTORY to DataDir, so the person's other Mutagen
// sessions (their own, Otto's) are never listed, paused or touched, and
// MUTAGEN_SSH_PATH to SSHPath, so its ssh and scp are Lasagna's wrappers.
type Mutagen struct {
	// Bin is the mutagen program; empty finds it on PATH.
	Bin     string
	DataDir string
	SSHPath string
	// Run runs it; tests replace it. env is the complete environment.
	Run func(ctx context.Context, env []string, bin string, args ...string) ([]byte, error)
}

// Env is the environment every mutagen call gets: the caller's, with
// Lasagna's data directory and ssh path forced over anything already set.
func (m Mutagen) Env() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "MUTAGEN_DATA_DIRECTORY=") || strings.HasPrefix(kv, "MUTAGEN_SSH_PATH=") ||
			strings.HasPrefix(kv, "MUTAGEN_DISABLE_AUTOSTART=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "MUTAGEN_DATA_DIRECTORY="+m.DataDir)
	// Never let the CLI start a daemon itself: with Mutagen registered as a
	// login service (mutagen daemon register), it starts that one, on the
	// default data directory, and Lasagna's calls time out. Lasagna runs
	// its own daemon instead (ensureDaemon).
	env = append(env, "MUTAGEN_DISABLE_AUTOSTART=1")
	if m.SSHPath != "" {
		env = append(env, "MUTAGEN_SSH_PATH="+m.SSHPath)
	}
	return env
}

func (m Mutagen) call(ctx context.Context, args ...string) ([]byte, error) {
	if m.DataDir == "" {
		return nil, fmt.Errorf("mutagen: no data directory set; Lasagna never uses the default one")
	}
	if err := os.MkdirAll(m.DataDir, 0o700); err != nil {
		return nil, err
	}
	bin := m.Bin
	if bin == "" {
		bin = "mutagen"
	}
	run := m.Run
	if run == nil {
		if err := m.ensureDaemon(ctx, bin); err != nil {
			return nil, err
		}
		run = func(ctx context.Context, env []string, bin string, args ...string) ([]byte, error) {
			c := exec.CommandContext(ctx, bin, args...)
			c.Env = env
			var out bytes.Buffer
			c.Stdout, c.Stderr = &out, &out
			err := c.Run()
			if err != nil {
				return out.Bytes(), fmt.Errorf("mutagen %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
			}
			return out.Bytes(), nil
		}
	}
	return run(ctx, m.Env(), bin, args...)
}

// SessionName is a work's sync session for one repo: lasagna-<work>-<repo>,
// in the letters, digits and hyphens Mutagen allows.
func SessionName(workID, repo string) string {
	return "lasagna-" + clean(workID) + "-" + clean(repo)
}

// ForwardName is a box's forwarding session for one remote port.
func ForwardName(boxID string, port int) string {
	return fmt.Sprintf("lasagna-fwd-%s-%d", clean(boxID), port)
}

var notName = regexp.MustCompile(`[^a-z0-9-]+`)

func clean(s string) string {
	s = notName.ReplaceAllString(strings.ToLower(s), "-")
	return strings.Trim(s, "-")
}

// Sync is one repo worktree of a work and where it lives on the box.
type Sync struct {
	Work, Repo, BoxID string
	// Local is the worktree on this Mac; Host is the box's ssh alias and
	// Remote the path there.
	Local, Host, Remote string
}

// CreateArgs are the flags for a work's sync session: two-way with this
// Mac winning conflicts (alpha is the Mac), the ignores, no VCS metadata
// (git stays on the Mac), and Lasagna's labels.
func CreateArgs(s Sync) []string {
	args := []string{"sync", "create",
		"--name", SessionName(s.Work, s.Repo),
		"--mode", "two-way-resolved",
		"--ignore-vcs",
		"--label", LabelOwner + "=1",
		"--label", LabelWork + "=" + clean(s.Work),
		"--label", LabelBox + "=" + clean(s.BoxID),
	}
	for _, ig := range Ignores {
		args = append(args, "--ignore", ig)
	}
	return append(args, s.Local, s.Host+":"+s.Remote)
}

// Ensure makes the session if Lasagna's daemon doesn't have it yet, and
// resumes it if it was paused.
func (m Mutagen) Ensure(ctx context.Context, s Sync) error {
	name := SessionName(s.Work, s.Repo)
	if _, err := m.call(ctx, "sync", "list", name); err != nil {
		_, err := m.call(ctx, CreateArgs(s)...)
		return err
	}
	_, err := m.call(ctx, "sync", "resume", name)
	return err
}

// Flush waits for a work's sessions to settle: every change made on either
// side is across.
func (m Mutagen) Flush(ctx context.Context, work string) error {
	_, err := m.call(ctx, "sync", "flush", "--label-selector", LabelWork+"="+clean(work))
	return err
}

// Pause pauses a work's sessions (the work stopped using the box, or the
// box stopped).
func (m Mutagen) Pause(ctx context.Context, work string) error {
	_, err := m.call(ctx, "sync", "pause", "--label-selector", LabelWork+"="+clean(work))
	return err
}

// Terminate ends a work's sessions (the work was completed, or the box
// deleted).
func (m Mutagen) Terminate(ctx context.Context, selector string) error {
	_, err := m.call(ctx, "sync", "terminate", "--label-selector", selector)
	return err
}

// BoxSelector selects a box's sessions.
func BoxSelector(boxID string) string { return LabelBox + "=" + clean(boxID) }

// Health is a sync session's state as Mutagen reports it.
type Health struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Conflicts int    `json:"conflicts"`
	Error     string `json:"error,omitempty"`
	Paused    bool   `json:"paused"`
	// Cycles counts the session's finished sync cycles: it grows when a
	// change synced, so the box isn't idle.
	Cycles int `json:"cycles,omitempty"`
	// Percent is how far a staging (an upload or download of changed
	// files) has got, by files, or -1 when nothing is staging.
	Percent int `json:"percent"`
}

// Synced reports a session that is up to date and watching for changes.
func (h Health) Synced() bool { return h.Status == "watching" && h.Error == "" && !h.Paused }

// Busy reports a session moving files or catching up, which should keep
// the box awake.
func (h Health) Busy() bool {
	return !h.Paused && h.Status != "watching" && h.Status != "disconnected" && h.Status != "halted-on-root-deletion" &&
		h.Status != "halted-on-root-type-change"
}

// ForWork lists Lasagna's sessions for one work.
func (m Mutagen) ForWork(ctx context.Context, work string) ([]Health, error) {
	out, err := m.call(ctx, "sync", "list", "--label-selector", LabelWork+"="+clean(work), "--template", "{{json .}}")
	if err != nil {
		return nil, err
	}
	return parseList(out)
}

// Resume resumes a work's paused sessions; resuming a running one is a
// no-op.
func (m Mutagen) Resume(ctx context.Context, work string) error {
	_, err := m.call(ctx, "sync", "resume", "--label-selector", LabelWork+"="+clean(work))
	return err
}

// Reset resets one session's history, so a session stuck after a broken
// first upload starts over cleanly. It loses no files: both sides are
// scanned again.
func (m Mutagen) Reset(ctx context.Context, name string) error {
	_, err := m.call(ctx, "sync", "reset", name)
	return err
}

// List reports Lasagna's sessions for a box.
func (m Mutagen) List(ctx context.Context, boxID string) ([]Health, error) {
	out, err := m.call(ctx, "sync", "list", "--label-selector", BoxSelector(boxID), "--template", "{{json .}}")
	if err != nil {
		return nil, err
	}
	return parseList(out)
}

func parseList(out []byte) ([]Health, error) {
	type staging struct {
		ReceivedFiles int `json:"receivedFiles"`
		ExpectedFiles int `json:"expectedFiles"`
	}
	type endpoint struct {
		StagingProgress *staging `json:"stagingProgress"`
	}
	var raw []struct {
		Name             string            `json:"name"`
		Status           string            `json:"status"`
		Paused           bool              `json:"paused"`
		LastError        string            `json:"lastError"`
		Conflicts        []json.RawMessage `json:"conflicts"`
		SuccessfulCycles int               `json:"successfulCycles"`
		Alpha            endpoint          `json:"alpha"`
		Beta             endpoint          `json:"beta"`
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	hs := make([]Health, 0, len(raw))
	for _, r := range raw {
		pct := -1
		for _, p := range []*staging{r.Beta.StagingProgress, r.Alpha.StagingProgress} {
			if p != nil && p.ExpectedFiles > 0 {
				pct = 100 * p.ReceivedFiles / p.ExpectedFiles
				break
			}
		}
		hs = append(hs, Health{Name: r.Name, Status: r.Status, Paused: r.Paused, Error: r.LastError,
			Conflicts: len(r.Conflicts), Cycles: r.SuccessfulCycles, Percent: pct})
	}
	return hs, nil
}

// Forward forwards local to remote (both tcp:host:port) in a forwarding
// session labelled for the box.
func (m Mutagen) Forward(ctx context.Context, boxID, host string, remotePort, localPort int) error {
	_, err := m.call(ctx, "forward", "create",
		"--name", ForwardName(boxID, remotePort),
		"--label", LabelOwner+"=1", "--label", LabelBox+"="+clean(boxID),
		fmt.Sprintf("tcp:localhost:%d", localPort),
		fmt.Sprintf("%s:tcp:localhost:%d", host, remotePort))
	return err
}

// Unforward ends one port's forwarding session.
func (m Mutagen) Unforward(ctx context.Context, boxID string, remotePort int) error {
	_, err := m.call(ctx, "forward", "terminate", ForwardName(boxID, remotePort))
	return err
}

// DataDir is Lasagna's Mutagen data directory under its state dir.
func DataDir(stateDir string) string { return filepath.Join(stateDir, "mutagen") }

// callTimeout bounds one mutagen call; a flush can take a while on a big
// first sync.
const callTimeout = 10 * time.Minute

// Context gives a mutagen call its timeout.
func Context() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), callTimeout)
}

// daemonMu makes one start of Lasagna's Mutagen daemon at a time.
var daemonMu sync.Mutex

// ensureDaemon makes sure Lasagna's own Mutagen daemon is running on its
// data directory, starting `mutagen daemon run` in the background when it
// isn't. Starting it directly, not through `mutagen daemon start`, keeps a
// Mutagen registered as a login service from being started instead.
func (m Mutagen) ensureDaemon(ctx context.Context, bin string) error {
	daemonMu.Lock()
	defer daemonMu.Unlock()
	probe := func() error {
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		c := exec.CommandContext(pctx, bin, "sync", "list")
		c.Env = m.Env()
		out, err := c.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if probe() == nil {
		return nil
	}
	logf, err := os.OpenFile(filepath.Join(m.DataDir, "daemon.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	d := exec.Command(bin, "daemon", "run")
	d.Env = m.Env()
	d.Stdout, d.Stderr = logf, logf
	d.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := d.Start(); err != nil {
		return fmt.Errorf("starting Lasagna's Mutagen daemon: %w", err)
	}
	pidPath := filepath.Join(m.DataDir, "daemon.pid")
	_ = pidfile.Write(pidPath, d.Process.Pid)
	go func() { _ = d.Wait() }()
	var last error
	for i := 0; i < 20; i++ {
		time.Sleep(250 * time.Millisecond)
		if last = probe(); last == nil {
			return nil
		}
	}
	// A daemon that never answered would hold the data directory's lock,
	// so the next try couldn't start one either.
	_ = d.Process.Kill()
	_ = os.Remove(pidPath)
	return fmt.Errorf("Lasagna's Mutagen daemon didn't start (see %s): %v", filepath.Join(m.DataDir, "daemon.log"), last)
}

// StopDaemon stops the Mutagen daemon Lasagna started on its data
// directory, by the pid it saved. Never `mutagen daemon stop`: that stops
// the person's default Mutagen daemon whatever MUTAGEN_DATA_DIRECTORY says.
func (m Mutagen) StopDaemon() error {
	path := filepath.Join(m.DataDir, "daemon.pid")
	if _, ok := pidfile.Read(path); !ok {
		return nil
	}
	pidfile.Signal(path, syscall.SIGTERM, "mutagen", "daemon")
	return os.Remove(path)
}
