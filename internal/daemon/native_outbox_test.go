package daemon_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestNativeOutbox(t *testing.T) {
	c, _, s := startServer(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	const session = "01234567-89ab-4def-8000-000000000006"
	const script = `#!/bin/sh
stty -echo
rule=──────────────────────────────────────────────
printf 'Waiting for approval'
while ! test -e ready; do sleep .03; done
printf '\033[2J\033[H• Working (19s • esc to interrupt)\n%s\n› Ask Codex to do anything\n%s\n  probe default · /tmp/work\n  ? for shortcuts\033[3;3H' "$rule" "$rule"
while IFS= read -r text; do
 printf '%s\n' "$text" >> received
 printf '\033[2J\033[H%s\n› Ask Codex to do anything\n%s\n  probe default · /tmp/work\n  ? for shortcuts\033[2;3H' "$rule" "$rule"
done
`
	if err := os.WriteFile(filepath.Join(s.StateDir, "bin", "codex"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetAgentSessionID(w.ID, session); err != nil {
		t.Fatal(err)
	}
	url := "/works/" + w.ID
	send := func(text string, status int) string {
		t.Helper()
		body := fmt.Sprintf(`{"native_chat":true,"queue_if_busy":true,"agent_session_id":%q,"enter":true,"text":%q}`, session, text)
		return string(leadRequest(t, c, "POST", url+"/send", body, status))
	}
	enqueue := func(text string) string {
		t.Helper()
		var res struct{ Queued string }
		if json.Unmarshal([]byte(send(text, 202)), &res) != nil || res.Queued == "" {
			t.Fatal("missing receipt")
		}
		return url + "/outbox/" + res.Queued
	}
	check := func(method, path, state string) {
		t.Helper()
		var res struct{ State string }
		if json.Unmarshal(leadRequest(t, c, method, path, "", 200), &res) != nil || res.State != state {
			t.Fatalf("%s got %s, want %s", method, res.State, state)
		}
	}
	send("/model", 409)
	first := enqueue("first")
	cancel := enqueue("withdraw")
	last := enqueue("/Users/test/file.png")
	check("DELETE", cancel, "cancelled")
	var page api.ChatPage
	if err := json.Unmarshal(leadRequest(t, c, "GET", url+"/chat", "", 200), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Outbox) != 2 || page.Outbox[0].Text != "first" || page.Outbox[0].Session != session || !strings.HasSuffix(first, page.Outbox[0].ID) || !strings.HasSuffix(last, page.Outbox[1].ID) {
		t.Fatalf("reopened chat: %+v", page.Outbox)
	}
	s.Reap()
	check("GET", first, "queued")
	if _, err := os.Stat(filepath.Join(w.Folder, "received")); !os.IsNotExist(err) {
		t.Fatal("typed into approval")
	}
	if err := os.WriteFile(filepath.Join(w.Folder, "ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	received := func(want string) {
		t.Helper()
		eventually(t, "only submitted messages in order", func() bool {
			s.Reap()
			got, _ := os.ReadFile(filepath.Join(w.Folder, "received"))
			return string(got) == want
		})
	}
	received("first\n/Users/test/file.png\n")
	check("GET", first, "sent")
	check("DELETE", last, "sent")
	check("GET", cancel, "cancelled")
	if res := send("/model", 200); !strings.Contains(res, `"terminal":true`) {
		t.Fatal(res)
	}
	received("first\n/Users/test/file.png\n/model\n")
	if _, err := s.Tmux.Run("copy-mode", "-t", "="+w.Session+":"); err != nil {
		t.Fatal(err)
	}
	old := enqueue("only for original")
	if err := s.Store.BeginAgentLaunch(w.ID, "replacement"); err != nil {
		t.Fatal(err)
	}
	s.Reap()
	check("GET", old, "failed")
}

func TestNativeCommandMenus(t *testing.T) {
	c, _, s := startServer(t)
	stubLeads(t, s.StateDir)
	for _, agent := range []string{"codex", "muse"} {
		w, err := c.Create(api.CreateWork{Agent: agent})
		if err != nil {
			t.Fatal(err)
		}
		cmds, err := c.Commands(w.ID)
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, cmd := range cmds {
			names[cmd.Name] = cmd.Interactive
		}
		if !names["model"] || !names["mcp"] || names["review"] != (agent == "codex") || names["effort"] != (agent == "muse") {
			t.Fatal(agent, names)
		}
	}
}
