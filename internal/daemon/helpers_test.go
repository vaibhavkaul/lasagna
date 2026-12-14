package daemon_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
)

// fakeHelpers puts a fake brigade (whose `agents --json` lists sol and
// neon) and a fake codex first on PATH, and a HOME where Codex is logged
// in. It returns the fake brigade's path.
func fakeHelpers(t *testing.T) string {
	t.Helper()
	bin, home := t.TempDir(), t.TempDir()
	roster := `{"agents":[` +
		`{"name":"sol","description":"GPT-6.2 Sol","best_for":"efficient everyday work","free":true,"routes":[{"account":"codex","harness":"codex","product":"Codex","model":"gpt-6.2-sol","state":"free"}]},` +
		`{"name":"neon","description":"Gemini 4 Neon","best_for":"long research","free":false,"routes":[{"account":"agy","harness":"agy","product":"Antigravity","model":"gemini-4-neon","state":"full"}]}` +
		`],"refresh_failures":[]}`
	brigade := filepath.Join(bin, "brigade")
	script := "#!/bin/sh\n[ \"$1\" = agents ] && [ \"$2\" = --json ] && printf '%s' '" + roster + "' && exit 0\nexit 1\n"
	if err := os.WriteFile(brigade, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	return brigade
}

// The helpers status says which CLIs are here and logged in, lists
// brigade's roster, and keeps the setting it is given.
func TestHelpers(t *testing.T) {
	fakeHelpers(t)
	srv := nodeDaemon(t, t.TempDir(), "", nil)
	h := srv.HelpersStatus()
	tools := map[string]api.HelperTool{}
	for _, tl := range h.Tools {
		tools[tl.Name] = tl
	}
	if !tools["brigade"].Installed || !tools["codex"].Installed || tools["codex"].LoggedIn == nil || !*tools["codex"].LoggedIn {
		t.Fatalf("tools %+v", h.Tools)
	}
	if len(h.Roster) != 2 || h.Roster[0].Name != "sol" || h.Roster[0].Harness != "codex" || !h.Roster[0].Free ||
		h.Roster[1].State != "full" || !h.Enabled || !h.Ready {
		t.Fatalf("helpers %+v", h)
	}
	h, err := srv.SetHelpers(api.SetHelpers{Enabled: false, Allowed: []string{"sol"}})
	if err != nil {
		t.Fatal(err)
	}
	if h.Enabled || h.Ready || strings.Join(h.Allowed, ",") != "sol" {
		t.Fatalf("after turning them off: %+v", h)
	}
}

// A work started with helpers gets brigade's MCP server and the note
// about its helpers in its CLAUDE.md; one started without gets neither.
func TestHelpersReachTheAgent(t *testing.T) {
	brigade := fakeHelpers(t)
	c, _ := start(t)
	dir := stateDir[c.Base]
	check := func(want *bool) bool {
		t.Helper()
		w, err := c.Create(api.CreateWork{Summary: "Cap invoice retries", Command: "claude", Helpers: want})
		if err != nil {
			t.Fatal(err)
		}
		var conf struct {
			MCPServers map[string]struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"mcpServers"`
		}
		readJSON(t, filepath.Join(dir, "mcp", w.ID+".json"), &conf)
		md, _ := os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md"))
		b, ok := conf.MCPServers["brigade"]
		hasNote := strings.Contains(string(md), "## Other models\n")
		if ok != hasNote || (ok && (b.Command != brigade || strings.Join(b.Args, " ") != "mcp")) {
			t.Fatalf("brigade server %+v, note in CLAUDE.md %v", conf.MCPServers, hasNote)
		}
		return ok
	}
	if !check(nil) {
		t.Fatal("a work with the machine's default (on) got no helpers")
	}
	off := false
	if check(&off) {
		t.Fatal("a work that turned helpers off got them")
	}
}

// The main asks a joined machine for its helpers.
func TestHelpersThroughANode(t *testing.T) {
	fakeHelpers(t)
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	if _, err := node.SetHelpers(api.SetHelpers{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	req, _ := http.NewRequest(http.MethodGet, "http://"+main.Addr+"/helpers?node=mini", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var h api.Helpers
	if err := json.NewDecoder(res.Body).Decode(&h); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("status %d, %v", res.StatusCode, err)
	}
	// The node's own setting (off), not the main's (on).
	if h.Enabled || len(h.Roster) != 2 {
		t.Fatalf("node's helpers %+v", h)
	}
}

// appendTurn adds a user turn with text to a Claude Code transcript, as
// Claude Code writes it when a message is submitted.
func appendTurn(path, text string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	line, _ := json.Marshal(map[string]any{"type": "user", "uuid": fmt.Sprintf("u-%d", time.Now().UnixNano()),
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "message": map[string]any{"role": "user", "content": text}})
	_, err = f.Write(append(line, '\n'))
	return err
}

// idleScreen is Claude Code at its empty prompt.
func idleScreen(t *testing.T) []string {
	b, err := os.ReadFile("../chat/testdata/screens/idle.txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// waitDelivered waits until a work has no delivery still sending.
func waitDelivered(t *testing.T, srv *daemon.Server, id string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		list, _ := srv.Store.Deliveries(id, 50)
		sending := false
		for _, d := range list {
			sending = sending || d.State == api.DeliverySending
		}
		if len(list) > 0 && !sending {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("a delivery is still sending")
}
