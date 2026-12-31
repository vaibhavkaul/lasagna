package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A saved key is readable by the person only, an env var wins over it,
// and removing it leaves the env var's key.
func TestKeys(t *testing.T) {
	env := map[string]string{}
	k := Keys{Dir: filepath.Join(t.TempDir(), "providers"), Getenv: func(n string) string { return env[n] }}
	if key, src := k.Load("daytona"); key != "" || src != "" {
		t.Fatalf("no key yet: %q %q", key, src)
	}
	if err := k.Save("daytona", "  "); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("empty key saved: %v", err)
	}
	if err := k.Save("daytona", "dtn_sample_123\n"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{k.Dir: 0o700, filepath.Join(k.Dir, "daytona.key"): 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s mode %v, want %v (%v)", path, info.Mode().Perm(), want, err)
		}
	}
	if key, src := k.Load("daytona"); key != "dtn_sample_123" || src != SourceFile {
		t.Fatalf("saved key: %q %q", key, src)
	}
	env["DAYTONA_API_KEY"] = "dtn_from_env"
	if key, src := k.Load("daytona"); key != "dtn_from_env" || src != SourceEnv {
		t.Fatalf("env key: %q %q", key, src)
	}
	if err := k.Remove("daytona"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(k.Dir, "daytona.key")); !os.IsNotExist(err) {
		t.Fatal("key file still there")
	}
	if _, src := k.Load("daytona"); src != SourceEnv {
		t.Fatal("removing the saved key dropped the env one")
	}
}

// fakeDaytona serves the V2 API and toolbox paths Lasagna uses, from the
// contract's shapes, and records what it was sent.
type fakeDaytona struct {
	mu        sync.Mutex
	sandboxes map[string]map[string]any
	created   map[string]any
	calls     []string
	// pageSize is how many sandboxes a search page holds (100 when 0).
	pageSize int
	srv      *httptest.Server
}

func newFake(t *testing.T) *fakeDaytona {
	f := &fakeDaytona{sandboxes: map[string]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDaytona) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "Bearer dtn_sample_123" {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]any{"code": "UNAUTHORIZED", "message": "invalid API key"})
		return
	}
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	path := r.URL.Path
	switch {
	case path == "/api-keys/current":
		reply(200, map[string]any{"id": "k1", "project_id": "p1", "context": map[string]any{"org_id": "org-1", "org_name": "Sample Org", "project_name": "default"}})
	case path == "/orgs/org-1/limits":
		reply(200, map[string]any{"sandbox_resources": map[string]any{"max_cores": 8, "max_memory_mib": 32768}})
	case path == "/sandboxes" && r.Method == http.MethodPost:
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.created = body
		if body["memory_mib"].(float64) > 32768 {
			reply(400, map[string]any{"code": "RESOURCE_LIMIT_EXCEEDED", "message": "memory_mib is over the plan's cap", "limit": "memory_mib", "max": 32768})
			return
		}
		id := "sb-1"
		f.sandboxes[id] = map[string]any{"id": id, "name": "auto-name", "status": "running", "cpu": body["cpu"],
			"memory_mib": body["memory_mib"], "disk_mib": body["disk_mib"], "labels": body["labels"],
			"created_at": "2026-12-02T09:00:00Z", "started_at": "2026-12-02T09:00:05Z",
			"toolbox_proxy_url": f.srv.URL + "/toolbox", "lifecycle_policy": map[string]any{"idle_expiry_seconds": 3600}}
		reply(202, map[string]any{"id": id, "status": "queued"})
	case path == "/sandboxes" && r.Method == http.MethodGet:
		// Retired on Daytona V2.
		reply(410, map[string]any{"code": "GONE", "message": "GET /sandboxes is not served on this deployment; use GET /sandboxes/search", "replacement": "/sandboxes/search"})
	case path == "/sandboxes/search":
		// Label containment, sorted by id, pageSize at a time; the cursor is
		// the last id of the page before, and next_cursor is null on the
		// last page.
		q := r.URL.Query()
		var want map[string]string
		if err := json.Unmarshal([]byte(q.Get("labels")), &want); q.Get("labels") != "" && err != nil {
			reply(400, map[string]any{"code": "BAD_REQUEST", "message": "labels is not a JSON object"})
			return
		}
		var ids []string
		for id, sb := range f.sandboxes {
			labels, _ := sb["labels"].(map[string]any)
			ok := true
			for k, v := range want {
				if labels[k] != v {
					ok = false
				}
			}
			if ok && id > q.Get("cursor") {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		size := f.pageSize
		if size == 0 {
			size = 100
		}
		var next any
		if len(ids) > size {
			ids = ids[:size]
			next = ids[size-1]
		}
		list := []any{}
		for _, id := range ids {
			list = append(list, f.sandboxes[id])
		}
		reply(200, map[string]any{"sandboxes": list, "next_cursor": next, "total": len(list), "total_relation": "eq"})
	case strings.HasPrefix(path, "/sandboxes/"):
		rest := strings.TrimPrefix(path, "/sandboxes/")
		id, action, _ := strings.Cut(rest, "/")
		sb := f.sandboxes[id]
		if sb == nil {
			reply(404, map[string]any{"code": "SANDBOX_NOT_FOUND", "message": "no such sandbox"})
			return
		}
		switch {
		case r.Method == http.MethodGet && action == "":
			reply(200, sb)
		case action == "start":
			sb["status"] = "running"
			reply(202, map[string]any{"id": "op", "status": "pending"})
		case action == "stop":
			sb["status"] = "stopped"
			reply(202, map[string]any{"id": "op", "status": "pending"})
		case r.Method == http.MethodDelete:
			delete(f.sandboxes, id)
			reply(202, map[string]any{"id": "op", "status": "pending"})
		}
	case path == "/images/search" && r.Method == http.MethodGet:
		if r.URL.Query().Get("name") == "team-tools" {
			reply(200, map[string]any{"images": []any{map[string]any{"id": "img_team", "status": "ready"}}, "next_cursor": nil})
			return
		}
		// Lasagna's Docker image isn't registered yet.
		reply(200, map[string]any{"images": []any{}, "next_cursor": nil})
	case path == "/images" && r.Method == http.MethodPost:
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["name"] != DockerImageName || !strings.Contains(body["dockerfile"].(string), "docker.io") {
			reply(400, map[string]any{"message": "unexpected image request"})
			return
		}
		reply(202, map[string]any{"id": "img_sample", "status": "pending"})
	case path == "/images/img_sample" && r.URL.Query().Get("wait") == "ready":
		reply(200, map[string]any{"id": "img_sample", "status": "ready", "error": nil})
	case path == "/toolbox/sb-1/docker/status":
		reply(200, map[string]any{"state": "ready", "owner": "entrypoint"})
	case path == "/toolbox/sb-1/processes" && r.Method == http.MethodPost:
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["shellCommand"] == "" {
			reply(400, map[string]any{"message": "no command"})
			return
		}
		reply(201, map[string]any{"id": "proc-1", "state": "running"})
	case path == "/toolbox/sb-1/processes/proc-1/wait":
		reply(200, map[string]any{"exitCode": 0})
	case path == "/toolbox/sb-1/processes/proc-1/logs":
		if r.URL.Query().Get("cursor") == "" {
			reply(200, map[string]any{"frames": []any{map[string]any{"channel": "stdout", "data": "hello "}}, "nextCursor": "c1", "eof": false})
		} else {
			reply(200, map[string]any{"frames": []any{map[string]any{"channel": "stdout", "data": "box\n"}}, "nextCursor": "c2", "eof": true})
		}
	default:
		reply(404, map[string]any{"message": "not in the fake: " + r.Method + " " + path})
	}
}

// Check, create (sized in cores and MiB, persistent, labelled, stopping
// when idle), list, a command, stop, start and delete, against the V2
// shapes; the provider's own error comes back as it is.
func TestDaytona(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	d := &Daytona{Key: "dtn_sample_123", BaseURL: f.srv.URL}

	if _, err := (&Daytona{Key: "wrong", BaseURL: f.srv.URL}).Check(ctx); err == nil || !strings.Contains(err.Error(), "invalid API key") {
		t.Fatalf("a bad key: %v", err)
	}
	acct, err := d.Check(ctx)
	if err != nil || acct.Name != "Sample Org / default" || acct.MaxVCPU != 16 || acct.MaxMemoryGiB != 32 {
		t.Fatalf("check: %+v %v", acct, err)
	}

	_, err = d.Create(ctx, Spec{Name: "api-box", VCPU: 8, MemoryGiB: 64})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !strings.Contains(err.Error(), "over the plan's cap") || !strings.Contains(err.Error(), "limit memory_mib: 32768") {
		t.Fatalf("too big: %v", err)
	}

	m, err := d.Create(ctx, Spec{Name: "api-box", VCPU: 8, MemoryGiB: 16, AutoStopMinutes: 30, Labels: map[string]string{LabelRepos: "api,web"}})
	if err != nil || m.ID != "sb-1" || m.State != Starting {
		t.Fatalf("create: %+v %v", m, err)
	}
	body := f.created
	lp, _ := body["lifecycle_policy"].(map[string]any)
	labels, _ := body["labels"].(map[string]any)
	if body["cpu"] != 4.0 || body["memory_mib"] != 16384.0 || body["disk_mib"] != float64(DefaultDiskGiB*1024) ||
		body["persistent"] != true || lp["idle_expiry_seconds"] != 1800.0 || lp["on_idle_timeout"] != "stop" || lp["timeout_seconds"] != 86400.0 || lp["on_timeout"] != "stop" ||
		labels[Label] != "1" || labels[LabelName] != "api-box" || labels[LabelRepos] != "api,web" {
		t.Fatalf("create body: %v", body)
	}

	list, err := d.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "api-box" || list[0].VCPU != 8 || list[0].MemoryGiB != 16 ||
		list[0].State != Running || list[0].AutoStopMinutes != 60 || list[0].StartedAt.IsZero() {
		t.Fatalf("list: %+v %v", list, err)
	}

	// A box with Docker boots Lasagna's Docker image, registered from its
	// Dockerfile the first time and waited for, and reports the engine.
	if _, err := d.Create(ctx, Spec{Name: "dind-box", VCPU: 2, MemoryGiB: 4, Docker: true}); err != nil || f.created["image"] != "img_sample" {
		t.Fatalf("create with docker: %v %v", f.created["image"], err)
	}
	// An image of your own comes first, unless the provider hasn't got it.
	for name, want := range map[string]string{"team-tools": "img_team", "gone": "img_sample"} {
		if _, err := d.Create(ctx, Spec{Name: "own-box", VCPU: 2, MemoryGiB: 4, Docker: true, Image: name}); err != nil || f.created["image"] != want {
			t.Fatalf("create from %s: %v %v", name, f.created["image"], err)
		}
	}
	if st, _, err := d.DockerState(ctx, "sb-1"); err != nil || st != "ready" {
		t.Fatalf("docker state: %q %v", st, err)
	}

	res, err := d.Run(ctx, "sb-1", "echo hello box", time.Minute)
	if err != nil || res.ExitCode != 0 || res.Output != "hello box\n" {
		t.Fatalf("run: %+v %v", res, err)
	}

	if err := d.Stop(ctx, "sb-1"); err != nil {
		t.Fatal(err)
	}
	if m, _ := d.Get(ctx, "sb-1"); m.State != Stopped {
		t.Fatalf("after stop: %s", m.State)
	}
	if err := d.Start(ctx, "sb-1"); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(ctx, "sb-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get(ctx, "sb-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if got := d.Price(8, 16, 20); got < 0.66 || got > 0.67 {
		t.Fatalf("price for 8 vCPU / 16 GiB: %v", got)
	}
}

// The install takes each tool at its version through mise and each
// service through apt; anything that could break the shell is skipped.
func TestBootstrap(t *testing.T) {
	s := Bootstrap([]api.Need{
		{Kind: "tool", Name: "node", Version: "22"},
		{Kind: "tool", Name: "java", Version: "21"},
		{Kind: "tool", Name: "pnpm"},
		{Kind: "tool", Name: "uv", Version: "0.13.4"},
		{Kind: "tool", Name: "go", Version: "1.26; rm -rf /"},
		{Kind: "tool", Name: "zig", Version: "0.13"},
		{Kind: "service", Name: "postgres", Version: "16"},
		{Kind: "service", Name: "redis"},
	})
	for _, want := range []string{
		"mise use -g --yes node@22\n",
		"mise use -g --yes java@21\n",
		"mise use -g --yes pnpm@latest\n",
		"mise use -g --yes uv@0.13.4\n",
		"echo '3/8 installing node 22' > " + SetupDir + "/step",
		"> " + SetupDir + "/versions",
		"apt-get install -y -qq postgresql postgresql-contrib redis-server",
		"$SUDO service postgresql start",
		"skipped (not installed automatically): go zig",
		"touch " + ReadyMarker,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "rm -rf") {
		t.Fatal("an unsafe version reached the script")
	}
	if strings.Contains(Bootstrap(nil), "apt-get install -y -qq postgresql") {
		t.Fatal("services installed with none asked for")
	}
}

// The install starts detached and returns at once; its step and exit code
// are read back from what it leaves on the box.
func TestSetupProtocol(t *testing.T) {
	start := StartSetup("echo hi\n")
	for _, want := range []string{"base64 -d > " + SetupDir + "/setup.sh", "nohup bash -c", "echo $? > " + SetupDir + "/exit", "&)"} {
		if !strings.Contains(start, want) {
			t.Errorf("start is missing %q: %s", want, start)
		}
	}
	if st := ParseSetup("STEP:2/5 installing mise\nEXIT:running\n"); st.Done || st.Step != "2/5 installing mise" {
		t.Fatalf("running: %+v", st)
	}
	if st := ParseSetup("STEP:5/5 checking versions\nEXIT:100\n"); !st.Done || st.ExitCode != 100 {
		t.Fatalf("ended: %+v", st)
	}
}

// List searches (GET /sandboxes is retired) for Lasagna's label only,
// follows next_cursor to the last page, and leaves out deleted boxes.
func TestDaytonaListPages(t *testing.T) {
	f := newFake(t)
	f.pageSize = 2
	box := func(id, status string, labels map[string]any) {
		f.sandboxes[id] = map[string]any{"id": id, "name": id, "status": status, "cpu": 1.0,
			"memory_mib": 2048, "disk_mib": 20480, "labels": labels, "created_at": "2026-12-01T10:00:00Z"}
	}
	for i, name := range []string{"toasty-macaroni", "crispy-gnocchi", "saucy-orzo", "zesty-farfalle"} {
		box(fmt.Sprintf("sb-%d", i+1), "running", map[string]any{Label: "1", LabelName: name})
	}
	box("sb-5", "running", map[string]any{"team": "data"})
	box("sb-6", "deleted", map[string]any{Label: "1", LabelName: "stale-rigatoni"})
	d := &Daytona{Key: "dtn_sample_123", BaseURL: f.srv.URL}

	list, err := d.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range list {
		names = append(names, m.Name)
	}
	if strings.Join(names, ",") != "toasty-macaroni,crispy-gnocchi,saucy-orzo,zesty-farfalle" {
		t.Fatalf("listed %v", names)
	}
	searches := 0
	for _, c := range f.calls {
		if c == "GET /sandboxes" {
			t.Fatal("listed with the retired GET /sandboxes")
		}
		if c == "GET /sandboxes/search" {
			searches++
		}
	}
	if searches != 3 {
		t.Fatalf("%d search pages, want 3", searches)
	}
}

// Temporary keys come with a session token, often over 1000 characters: it
// is checked without panicking, and one with a space is refused.
func TestPasteKeysWithASessionToken(t *testing.T) {
	dir := t.TempDir()
	f := AWSFiles{Config: filepath.Join(dir, "config"), Credentials: filepath.Join(dir, "credentials")}
	k := AWSKeys{AccessKeyID: "ASIAEXAMPLEKEY123456", SecretAccessKey: "wJalrXUtnFEMIK7MDENGbPxRfiCYEXAMPLEKEY", Region: "us-east-1",
		SessionToken: strings.Repeat("IQoJb3JpZ2luX2VjE", 80)}
	if err := f.PasteKeys(k); err != nil {
		t.Fatal(err)
	}
	k.SessionToken = "two words"
	if err := f.PasteKeys(k); err == nil {
		t.Error("a token with a space was taken")
	}
}

// A tool name read from a repo's files is only ever echoed as text: one
// that looks like a command doesn't run on the box.
func TestBootstrapQuotesSkippedNames(t *testing.T) {
	script := Bootstrap([]api.Need{{Kind: "tool", Name: "$(touch pwned)", Version: "1"}, {Kind: "tool", Name: "it's"}})
	dir := t.TempDir()
	line := ""
	for _, l := range strings.Split(script, "\n") {
		if strings.Contains(l, "skipped (not installed automatically)") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("no skipped line in:\n%s", script)
	}
	cmd := exec.Command("sh", "-c", line)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Fatal("the name ran as a command")
	}
	if got := strings.TrimSpace(string(out)); got != "skipped (not installed automatically): $(touch pwned) it's" {
		t.Errorf("echoed %q", got)
	}
}

// A release installs with install.sh as tagged for it, never main's; a
// test build installs nothing (the daemon uploads it).
func TestMachineInstallsPreviewDependency(t *testing.T) {
	for _, agent := range []string{"codex", "muse"} {
		found := false
		for _, step := range MachineSteps("dev", "", agent) {
			for _, line := range strings.Split(step.Script, "\n") {
				if strings.Contains(line, "apt-get install") && strings.Contains(line, " lsof ") {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("%s machine missing lsof for development server discovery and previews", agent)
		}
	}
}

func TestMachineStepsPinInstallScript(t *testing.T) {
	all := func(v string) string {
		var b strings.Builder
		for _, s := range MachineSteps(v, "", "") {
			b.WriteString(s.Script)
		}
		return b.String()
	}
	if got := all("v1.2.3"); !strings.Contains(got, "/vaibhavkaul/lasagna/v1.2.3/install.sh") || strings.Contains(got, "/main/install.sh") {
		t.Fatalf("release steps:\n%s", got)
	}
	if got := all("v1.2.3-dev.4"); strings.Contains(got, "install.sh | LASAGNA_VERSION") {
		t.Fatalf("test build steps install a release:\n%s", got)
	}
}

func TestMachineAgentInstall(t *testing.T) {
	for _, tc := range []struct {
		agent, cli, url, claudeVersion, verifyInstaller string
	}{
		{"", "claude", "https://claude.ai/install.sh", "2.1.89", `test "$*" = 2.1.89`},
		{"claude", "claude", "https://claude.ai/install.sh", "$(exit 91)", `test "$#" -eq 0`},
		{"muse", "muse", "https://dev.meta.ai/install.sh", "2.1.89", `test "$#" -eq 0
test "$MUSE_LOGIN" = 0
test "$MUSE_INSTALL_DIR" = "$HOME/.local/bin"`},
		{"codex", "codex", "https://chatgpt.com/codex/install.sh", "2.1.89", `test "$#" -eq 0
test "$CODEX_NON_INTERACTIVE" = 1
test "$CODEX_INSTALL_DIR" = "$HOME/.local/bin"`},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			home := t.TempDir()
			bin := filepath.Join(home, "bin")
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			writeScript := func(path, body string) {
				t.Helper()
				if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body+"\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			writeScript(filepath.Join(bin, tc.cli), "exit 1")
			writeScript(filepath.Join(bin, "curl"), `
test "$6" = "$WANT_URL"
echo "$5" >> "$HOME/downloads"
cp "$HOME/installer" "$5"
test "${DOWNLOAD_FAIL:-0}" = 0
`)
			installer := filepath.Join(home, "installer")
			writeScript(installer, tc.verifyInstaller+`
mkdir -p "$HOME/.local/bin"
cat > "$HOME/.local/bin/$AGENT" <<'CLI'
#!/bin/sh
test "$1" = --version || exit 1
printf '%s 1.2.3\n' "$AGENT"
CLI
chmod +x "$HOME/.local/bin/$AGENT"
`)
			steps := MachineSteps("dev", tc.claudeVersion, tc.agent)
			script := steps[len(steps)-1].Script
			run := func(env ...string) (string, error) {
				cmd := exec.Command("sh", "-eu", "-c", script)
				cmd.Env = append([]string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin", "AGENT=" + tc.cli, "WANT_URL=" + tc.url}, env...)
				out, err := cmd.CombinedOutput()
				return strings.TrimSpace(string(out)), err
			}
			if out, err := run("DOWNLOAD_FAIL=1"); err == nil || !strings.Contains(out, "Could not download the agent installer") {
				t.Fatalf("failed download: %q, %v", out, err)
			}
			if _, err := os.Stat(filepath.Join(home, ".local", "bin", tc.cli)); !os.IsNotExist(err) {
				t.Fatalf("executed the installer after a failed download: %v", err)
			}
			for range 2 {
				if out, err := run(); err != nil || out != tc.cli+" 1.2.3" {
					t.Fatalf("installed version: %q, %v", out, err)
				}
			}
			downloads, err := os.ReadFile(filepath.Join(home, "downloads"))
			if err != nil {
				t.Fatal(err)
			}
			paths := strings.Fields(string(downloads))
			if len(paths) != 2 {
				t.Fatalf("expected one failed download and one successful download, got %d", len(paths))
			}
			for _, path := range paths {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("installer file left at %q: %v", path, err)
				}
			}
		})
	}
	for _, agent := range []string{"agy", "$(exit 0)"} {
		steps := MachineSteps("dev", "", agent)
		cmd := exec.Command("sh", "-eu", "-c", steps[len(steps)-1].Script)
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "A remote machine requires") {
			t.Fatalf("unsupported agent %q: %q, %v", agent, out, err)
		}
	}
}

func TestMachineSignOut(t *testing.T) {
	for _, tc := range []struct {
		agent, logout string
	}{
		{"", "claude auth logout"},
		{"claude", "claude auth logout"},
		{"muse", "muse logout"},
		{"codex", "codex logout"},
		{"agy", ""},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			home := t.TempDir()
			for _, dir := range []string{".local/bin", ".lasagna", ".claude"} {
				if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, cli := range []string{"gh", "claude", "muse", "codex", "agy"} {
				script := "#!/bin/sh\nprintf '%s %s\\n' '" + cli + "' \"$*\" >> \"$HOME/calls\"\nexit 1\n"
				if err := os.WriteFile(filepath.Join(home, ".local", "bin", cli), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			creds := []string{".lasagna/env", ".lasagna/node.pem", ".claude/.credentials.json"}
			for _, file := range creds {
				if err := os.WriteFile(filepath.Join(home, file), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", "-eu", "-c", MachineSignOutScript(tc.agent))
			cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
			if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "signed out" {
				t.Fatalf("sign out: %q, %v", out, err)
			}
			calls, err := os.ReadFile(filepath.Join(home, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			want := "gh auth logout -h github.com"
			if tc.logout != "" {
				want += "\n" + tc.logout
			}
			if got := strings.TrimSpace(string(calls)); got != want {
				t.Errorf("logout commands: %q, want %q", got, want)
			}
			for _, file := range creds {
				_, err := os.Stat(filepath.Join(home, file))
				if file == ".claude/.credentials.json" && tc.logout != "claude auth logout" {
					if err != nil {
						t.Errorf("preserving %s: %v", file, err)
					}
				} else if !os.IsNotExist(err) {
					t.Errorf("removing %s: %v", file, err)
				}
			}
		})
	}
}

func TestMachineSetupUsesSelectedAgentForNewConfig(t *testing.T) {
	for _, tc := range []struct{ agent, flag string }{
		{"", ""}, {"claude", ""}, {"muse", " --agent muse"}, {"codex", " --agent codex"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "remote user")
			bin := filepath.Join(home, ".local", "bin")
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			script := `#!/bin/sh
set -eu
case "$1" in
  setup)
    printf '%s\n' "$*" >> "$HOME/setup-calls"
    mkdir -p "$HOME/.lasagna"
    touch "$HOME/.lasagna/config.yaml"
    ;;
  version) echo "lasagna 1.2.3" ;;
  *) exit 1 ;;
esac
`
			if err := os.WriteFile(filepath.Join(bin, "lasagna"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				cmd := exec.Command("sh", "-eu", "-c", MachineSetupScript(tc.agent))
				cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
				if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "lasagna 1.2.3" {
					t.Fatalf("machine setup: %q, %v", out, err)
				}
			}
			calls, err := os.ReadFile(filepath.Join(home, "setup-calls"))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := strings.TrimSpace(string(calls)), "setup --code-folder "+filepath.Join(home, MachineWorkdir)+tc.flag; got != want {
				t.Errorf("setup calls: %q, want %q", got, want)
			}
		})
	}
}
