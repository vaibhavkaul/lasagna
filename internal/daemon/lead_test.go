package daemon_test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

func leadRequest(t *testing.T, c *client.Client, method, path, body string, status int) []byte {
	t.Helper()
	req, err := http.NewRequest(method, c.Base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != status {
		t.Fatalf("%s %d: %s (%v)", path, res.StatusCode, b, err)
	}
	return b
}

func stubLeads(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"claude", "codex", "muse", "agy"} {
		script := `#!/bin/sh
case "$1" in
--version) echo "CLI 1.2"; exit 0 ;;
login|auth) echo '{"loggedIn":true}';exit 0 ;;
esac
printf '%s\n' "$LASAGNA_LAUNCH_ID" "$LASAGNA_WORK" "$@" > "$LASAGNA_LAUNCH_ID.args"
exec sleep 300
`
		if err := os.WriteFile(filepath.Join(dir, "bin", name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
}

func readLaunch(t *testing.T, w api.Work, last string) (string, string) {
	t.Helper()
	for range 120 {
		files, _ := filepath.Glob(filepath.Join(w.Folder, "*.args"))
		for _, f := range files {
			raw, err := os.ReadFile(f)
			a := strings.SplitN(string(raw), "\n", 3)
			if err == nil && len(a) == 3 && a[0] != "" && a[0] != last && a[1] == w.ID {
				return a[0], a[2]
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("missing launch for %s", w.ID)
	return "", ""
}

func TestLeadLifecycle(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "muse", "agy"} {
		t.Run(agent, func(t *testing.T) {
			c, _, s := startServer(t)
			stubLeads(t, s.StateDir)
			if err := setup.Save(s.StateDir, setup.Config{DefaultAgent: agent}); err != nil {
				t.Fatal(err)
			}
			w, err := c.Create(api.CreateWork{Summary: "My unique prompt ' $(false)", Queue: true})
			if err != nil || w.Agent != agent || w.Status != api.StatusQueued {
				t.Fatal(w, err)
			}
			if err := setup.Save(s.StateDir, setup.Config{DefaultAgent: "claude"}); err != nil {
				t.Fatal(err)
			}
			if _, err = c.Start(w.ID); err != nil {
				t.Fatal(err)
			}
			launch, args := readLaunch(t, w, "")
			if !strings.Contains(args, w.Summary) {
				t.Fatalf("missing prompt %s", args)
			}
			if agent != "claude" {
				if _, err = os.Stat(filepath.Join(w.Folder, "AGENTS.md")); err != nil {
					t.Fatal(err)
				}
				if len(w.Repos) != 0 {
					t.Fatal("eager worktree")
				}
				if _, err = c.Create(api.CreateWork{Agent: agent, PlanMode: true}); err == nil {
					t.Fatal("unsupported plan mode")
				}
				want := 200
				if agent == "agy" {
					want = 409
				}
				leadRequest(t, c, "GET", "/works/"+w.ID+"/chat", "", want)
				s.Reap()
				got, err := c.Get(w.ID)
				if err != nil || got.Status != api.StatusRunning || got.Activity != "active" {
					t.Fatal(got, err)
				}
			}
			child, err := c.Create(api.CreateWork{ParentID: w.ID, Queue: true})
			if err != nil || child.Agent != agent {
				t.Fatal(child, err)
			}
			event := "agent-" + agent
			if agent == "claude" {
				event = "SessionStart"
			}
			report := func(token, id, root string) {
				t.Helper()
				payload := map[string]any{"session_id": id, "conversationId": id, "rootConversationId": root}
				if err := c.Hook(api.Hook{Work: w.ID, LaunchID: token, Event: event, Payload: payload}); err != nil {
					t.Fatal(err)
				}
			}
			report("old", "stale", "stale")
			if agent == "agy" {
				report(launch, "helper", "lead")
			}
			report(launch, "native-123", "native-123")
			report(launch, "wrong", "wrong")
			got, err := c.Get(w.ID)
			if err != nil || got.AgentSessionID != "native-123" {
				t.Fatal(got, err)
			}
			if _, err = s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil {
				t.Fatal(err)
			}
			s.Reap()
			if _, err = c.Resume(w.ID); err != nil {
				t.Fatal(err)
			}
			_, args = readLaunch(t, w, launch)
			if strings.Contains(args, w.Summary) || !strings.Contains(args, "native-123") {
				t.Fatalf("resume %q", args)
			}
		})
	}
}

func TestLeadDiscoveryAndUnknownConversation(t *testing.T) {
	c, _, s := startServer(t)
	stubLeads(t, s.StateDir)
	raw := leadRequest(t, c, "PUT", "/agents", `{"default":"codex"}`, 200)
	var list struct {
		Default string
		Agents  []struct {
			ID        string
			Installed bool
		}
	}
	if err := json.Unmarshal(raw, &list); err != nil || list.Default != "codex" || len(list.Agents) != 4 {
		t.Fatalf("%s: %v", raw, err)
	}
	for _, a := range list.Agents {
		if !a.Installed {
			t.Fatal(a)
		}
	}
	leadRequest(t, c, "PUT", "/agents", `{"default":"custom"}`, 400)
	for _, req := range []api.CreateWork{{Agent: "bad", JiraSpace: "X"}, {Command: "sleep 3", Agent: "agy"}} {
		if _, err := c.Create(req); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	if strings.Contains(calls(t, c), "create") {
		t.Fatal("ticket created before validation")
	}
	w, err := c.Create(api.CreateWork{Summary: "never replay", Hold: true})
	if err != nil || w.Agent != "codex" {
		t.Fatal(w, err)
	}
	if _, err = c.Start(w.ID); err != nil {
		t.Fatal(err)
	}
	launch, _ := readLaunch(t, w, "")
	if _, err = s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil {
		t.Fatal(err)
	}
	s.Reap()
	if _, err = c.Resume(w.ID); err == nil {
		t.Fatal("resumed without ID")
	}
	leadRequest(t, c, "POST", "/works/"+w.ID+"/resume?fresh=1", "{}", 200)
	_, args := readLaunch(t, w, launch)
	if strings.Contains(args, w.Summary) || strings.Contains(args, "--last") {
		t.Fatalf("fresh launch %s", args)
	}
}
