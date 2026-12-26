package daemon_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A real isolated tmux pane accepts one model command and then displays a
// new model or a dialog. No vendor account or live model is involved.
func TestNativeModels(t *testing.T) {
	for _, agent := range []string{"codex", "muse"} {
		t.Run(agent, func(t *testing.T) {
			c, _, s := startServer(t)
			stubLeads(t, s.StateDir)
			dir := t.TempDir()
			t.Setenv("CODEX_HOME", dir)
			t.Setenv("XDG_DATA_HOME", dir)
			cache := filepath.Join(dir, "models_cache.json")
			catalog := `{"models":[{"slug":"one","visibility":"list"},{"slug":"two","visibility":"list"},{"slug":"hidden","visibility":"hide"}]}`
			if agent == "muse" {
				cache = filepath.Join(dir, "muse", "model-catalog", "test.json")
				catalog = `{"schema_version":3,"rows":[{"model_id":"one","visibility":"visible"},{"model_id":"two","visibility":"visible"},{"model_id":"hidden","visibility":"hidden"}]}`
			}
			if err := os.MkdirAll(filepath.Dir(cache), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cache, []byte(catalog), 0600); err != nil {
				t.Fatal(err)
			}
			script := `#!/bin/sh
case "$1" in
--version) echo "CLI 1.2"; exit 0 ;;
login|auth) echo '{"loggedIn":true}';exit 0 ;;
esac
stty -echo
rule=────────────────────────────────────
draw() {
  printf '\033[2J\033[H'
  if [ "$(basename "$0")" = codex ]; then
    printf '%s\n› Ask Codex to do anything\n%s\n  %s high · /tmp/work\n  ? for shortcuts' "$rule" "$rule" "$1"
  else
    printf '%s\n❯\n%s\n  %s · high · /tmp/work · Auto-review' "$rule" "$rule" "$1"
  fi
  printf '\033[2;3H'
}
draw one
while IFS= read -r input; do
  printf '%s\n' "$input" >> commands.log
  case "$input" in
    '/model two') draw two ;;
    *) printf '\033[2J\033[HPlease choose an option' ;;
  esac
done
`
			if err := os.WriteFile(filepath.Join(s.StateDir, "bin", agent), []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			w, err := c.Create(api.CreateWork{Agent: agent})
			if err != nil {
				t.Fatal(err)
			}
			path := "/works/" + w.ID + "/models"
			type response struct {
				Current  string               `json:"current"`
				Session  *string              `json:"agent_session_id"`
				Choices  []agents.ModelChoice `json:"choices"`
				Terminal bool                 `json:"terminal"`
			}
			read := func(method, body string) response {
				t.Helper()
				var r response
				if err := json.Unmarshal(leadRequest(t, c, method, path, body, 200), &r); err != nil {
					t.Fatal(err)
				}
				return r
			}
			state := read("GET", "")
			for i := 0; i < 30 && state.Current == ""; i++ {
				time.Sleep(30 * time.Millisecond)
				state = read("GET", "")
			}
			if state.Current != "one" || state.Session == nil || *state.Session != "" || len(state.Choices) != 2 {
				t.Fatalf("model state %+v", state)
			}
			leadRequest(t, c, "POST", path, `{"model":"two"}`, 400)
			leadRequest(t, c, "POST", path, `{"agent_session_id":"other","model":"two"}`, 409)
			leadRequest(t, c, "POST", path, `{"agent_session_id":"","model":"hidden"}`, 400)
			leadRequest(t, c, "POST", path, `{"agent_session_id":"","model":"two\n/clear"}`, 400)
			read("POST", `{"agent_session_id":"","model":"one"}`)
			state = read("POST", `{"agent_session_id":"","model":"two"}`)
			if state.Current != "two" || state.Terminal {
				t.Fatalf("model change %+v", state)
			}
			state = read("POST", `{"agent_session_id":"","model":"one"}`)
			if state.Current != "two" || !state.Terminal {
				t.Fatalf("unconfirmed change %+v", state)
			}
			leadRequest(t, c, "POST", path, `{"agent_session_id":"","model":"two"}`, 409)
			if data, err := os.ReadFile(filepath.Join(w.Folder, "commands.log")); err != nil || strings.TrimSpace(string(data)) != "/model two\n/model one" {
				t.Fatalf("received %q %v", data, err)
			}
		})
	}
}
