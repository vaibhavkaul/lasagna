package boxsync

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/hostkeys"
)

// Heavy commands in the work's worktrees go to the box; a line that also
// needs this Mac stays here and says why; LASAGNA_LOCAL keeps one here.
func TestRoute(t *testing.T) {
	tree := "/w/billing-service"
	trees := []string{tree}
	for _, c := range []struct {
		cmd, cwd string
		remote   bool
		reason   string // a substring, "" for none
	}{
		{"./gradlew test", tree, true, ""},
		{"npm test -- --watch=false", tree + "/web", true, ""},
		{"cd web && pnpm install && pnpm build", tree, true, ""},
		{"go test ./...", tree, true, ""},
		{"tsc --noEmit", tree, true, ""},
		{"ls -la", tree, false, ""},
		{"git status", tree, false, ""},
		{"npm view react version", tree, false, ""},
		{"npm test && git push", tree, false, "git"},
		{"./gradlew test > /tmp/x.log", tree, false, "/tmp/x.log"},
		{"pytest ~/scratch/test_x.py", tree, false, "~/scratch"},
		{"LASAGNA_LOCAL=1 npm test", tree, false, ""},
		{"npm test", "/elsewhere", false, ""},
		{"FOO=1 make build", tree, true, ""},
		{"buf generate", tree, false, ""},
		{"bun test", tree, true, ""},
		{"bunx tsc", tree, true, ""},
		{"dotnet build", tree, true, ""},
		{"deno task check", tree, true, ""},
		{"npx react-native run-ios", tree, false, ""},
		{"npx pod-install && npm test", tree, false, ""},
		{"npx -y snyk@latest code test web --json-file-output=/tmp/snyk.json", tree, false, ""},
		{"mise exec -- npx snyk test", tree, false, ""},
		{"npm ci && npx snyk test", tree, false, "snyk"},
		{"npx -y eslint@9 .", tree, true, ""},
		{"python3 -m json.tool x.json", tree, false, ""},
	} {
		d := route(c.cmd, c.cwd, trees, nil, false)
		if d.Remote != c.remote || (c.reason == "") != (d.Reason == "") || (c.reason != "" && !strings.Contains(d.Reason, c.reason)) {
			t.Errorf("route(%q in %s) = %+v, want remote %v reason %q", c.cmd, c.cwd, d, c.remote, c.reason)
		}
	}
	if !route("buf generate", tree, trees, []string{"buf"}, false).Remote {
		t.Error("a repo's extra heavy program didn't go to the box")
	}
	// The person's own list: a default turned off stays here, one they
	// added goes.
	r := Rules{Off: []string{"make"}, Extra: []string{"just"}}
	if RouteWith("make build", tree, trees, r).Remote || !RouteWith("just test", tree, trees, r).Remote {
		t.Error("the person's command list wasn't followed")
	}
}

// Sessions are named and labelled for the work, sync two ways with this
// Mac winning, skip VCS metadata, build output and secrets.
func TestSessions(t *testing.T) {
	if got := SessionName("w-1A2b", "billing_service"); got != "lasagna-w-1a2b-billing-service" {
		t.Fatalf("SessionName = %q", got)
	}
	args := strings.Join(CreateArgs(Sync{Work: "w-1a2b", Repo: "web", BoxID: "sbx_9", Local: "/w/web", Host: "lasagna-box-sbx-9", Remote: "lasagna/w-1a2b/web"}), " ")
	for _, want := range []string{"--mode two-way-resolved", "--ignore-vcs", "--ignore node_modules", "--ignore .env", "--ignore .env.*", "--ignore .claude", "--ignore .mcp.json", "--ignore .envrc",
		"--label lasagna-work=w-1a2b", "--label lasagna-box=sbx-9", "/w/web lasagna-box-sbx-9:lasagna/w-1a2b/web"} {
		if !strings.Contains(args, want) {
			t.Errorf("create args lack %q: %s", want, args)
		}
	}
}

// Every mutagen call runs against Lasagna's own data directory, whatever
// the environment says, and with no data directory nothing runs.
func TestMutagenIsolation(t *testing.T) {
	t.Setenv("MUTAGEN_DATA_DIRECTORY", "/somebody/elses")
	var envs [][]string
	m := Mutagen{DataDir: filepath.Join(t.TempDir(), "mutagen"), SSHPath: "/x/bin",
		Run: func(_ context.Context, env []string, _ string, _ ...string) ([]byte, error) {
			envs = append(envs, env)
			return nil, nil
		}}
	_ = m.Flush(context.Background(), "w-1")
	_ = m.Pause(context.Background(), "w-1")
	for _, env := range envs {
		joined := strings.Join(env, "\n")
		if !strings.Contains(joined, "MUTAGEN_DATA_DIRECTORY="+m.DataDir) || strings.Contains(joined, "/somebody/elses") ||
			!strings.Contains(joined, "MUTAGEN_SSH_PATH=/x/bin") {
			t.Fatalf("env not isolated:\n%s", joined)
		}
	}
	if _, err := (Mutagen{}).call(context.Background(), "sync", "list"); err == nil {
		t.Fatal("a call ran without Lasagna's data directory")
	}
}

// The ssh setup keeps the token-bearing login in Lasagna's own 0600 config,
// and the wrappers Mutagen uses point at it. Host keys are checked
// strictly; a gateway pinned on first use only until its key is stored.
func TestWriteSSH(t *testing.T) {
	dir := t.TempDir()
	if err := WriteSSH(dir, []Host{{Alias: Alias("sbx_9"), Name: "ssh.example.test", Port: 2222, User: "sbx_9#secret", PinOnFirstUse: true},
		{Alias: Alias("i-0a"), Name: "i-0a", Port: 22, User: "admin", IdentityFile: "/keys/lasagna-sample", ProxyCommand: "aws ssm start-session --target %h",
			HostKeyAlias: "i-0a", KnownHostsFile: "/keys/known_hosts"}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(ConfigPath(dir))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config: %v %v", info, err)
	}
	cfg, _ := os.ReadFile(ConfigPath(dir))
	if !strings.Contains(string(cfg), `User "sbx_9#secret"`) || !strings.Contains(string(cfg), "Host lasagna-box-sbx-9") ||
		!strings.Contains(string(cfg), "IdentityFile \"/keys/lasagna-sample\"") || !strings.Contains(string(cfg), "ProxyCommand aws ssm start-session --target %h") ||
		!strings.Contains(string(cfg), "HostKeyAlias i-0a\n\tStrictHostKeyChecking yes\n\tUserKnownHostsFile \"/keys/known_hosts\"") ||
		!strings.Contains(string(cfg), "Port 2222\n\tUser \"sbx_9#secret\"\n\tStrictHostKeyChecking accept-new\n") {
		t.Fatalf("config:\n%s", cfg)
	}
	_, pub, _ := hostkeys.Generate("")
	if err := hostkeys.Pin(KnownHostsPath(dir), "[ssh.example.test]:2222", pub); err != nil {
		t.Fatal(err)
	}
	_ = WriteSSH(dir, []Host{{Alias: Alias("sbx_9"), Name: "ssh.example.test", Port: 2222, User: "sbx_9#secret", PinOnFirstUse: true}})
	if cfg, _ := os.ReadFile(ConfigPath(dir)); !strings.Contains(string(cfg), "StrictHostKeyChecking yes") {
		t.Fatalf("a stored gateway key isn't required:\n%s", cfg)
	}
	for _, p := range []string{"ssh", "scp"} {
		b, err := os.ReadFile(filepath.Join(BinDir(dir), p))
		if err != nil || !strings.Contains(string(b), ConfigPath(dir)) {
			t.Fatalf("%s wrapper: %s %v", p, b, err)
		}
	}
}

// The lines Claude actually wrote in a real work: a gradle run wrapped in
// `zsh -lc` with the Mac's mise setup goes to the box, unwrapped; the same
// line after `docker info` stays here and says why.
func TestRouteUnwrapsShellWrappers(t *testing.T) {
	wt := "/w/appian-server"
	d := route(`zsh -lc 'eval "$(mise activate zsh)"; ./gradlew ktlintFormat -q 2>&1 | tail -20'`, wt, []string{wt}, nil, false)
	if !d.Remote || d.Command != "./gradlew ktlintFormat -q 2>&1 | tail -20" {
		t.Fatalf("wrapped gradle: %+v", d)
	}
	d = route(`bash -c "npm test"`, wt, []string{wt}, nil, false)
	if !d.Remote || d.Command != "npm test" {
		t.Fatalf("bash -c: %+v", d)
	}
	d = route(`docker info >/dev/null 2>&1 && echo docker-ok; zsh -lc 'eval "$(mise activate zsh)"; ./gradlew testClasses'`, wt, []string{wt}, nil, false)
	if d.Remote || d.Reason == "" {
		t.Fatalf("docker plus wrapped gradle should stay here with a reason: %+v", d)
	}
	// On a box with Docker, docker runs there with the build.
	if d := route(`docker compose up -d && ./gradlew test`, wt, []string{wt}, nil, true); !d.Remote {
		t.Fatalf("docker with gradle on a Docker box should go there: %+v", d)
	}
	if d := route(`zsh -lc 'ls -la'`, wt, []string{wt}, nil, false); d.Remote {
		t.Fatalf("a wrapped light command went remote: %+v", d)
	}
}

// With the real mutagen (LASAGNA_REAL_MUTAGEN=1), Lasagna starts its own
// daemon on its own data directory even when Mutagen is registered as a
// login service, and stops it again.
func TestRealMutagenDaemon(t *testing.T) {
	if os.Getenv("LASAGNA_REAL_MUTAGEN") == "" || !mutagenOnPath() {
		t.Skip("set LASAGNA_REAL_MUTAGEN=1 with mutagen installed")
	}
	m := Mutagen{DataDir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := m.call(ctx, "sync", "list"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.DataDir, "daemon", "daemon.lock")); err != nil {
		t.Fatalf("no daemon in Lasagna's data dir: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(m.DataDir, "daemon.pid"))
	if err != nil {
		t.Fatalf("no pid saved for Lasagna's daemon: %v", err)
	}
	pid := strings.TrimSpace(string(b))
	if err := m.StopDaemon(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if exec.Command("kill", "-0", pid).Run() != nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("Lasagna's mutagen daemon is still running after StopDaemon")
}

// route is RouteWith with a repo's heavy commands and whether the box runs
// Docker.
func route(command, cwd string, worktrees, extra []string, docker bool) Decision {
	return RouteWith(command, cwd, worktrees, Rules{Extra: extra, Docker: docker})
}

func mutagenOnPath() bool {
	_, err := exec.LookPath("mutagen")
	return err == nil
}
