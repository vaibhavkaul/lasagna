package daemon_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

type interactionHTTPPanel struct {
	State   string
	Kind    string
	Title   string
	Body    string
	Seen    string
	Actions []struct {
		Key      string
		Label    string
		Selected bool
	}
}

const interactionApproval = "Would you like to run the following command?"

// interactionTmux is a terminal capture fixture. Only the work daemon's
// socket can move the highlight or close the prompt.
func interactionTmux(t *testing.T) (tmux.Tmux, string) {
	t.Helper()
	dir := t.TempDir()
	const script = `#!/bin/sh
test "$1 $2" = "-L interaction-fixture" || exit 1
shift 2
if [ "$1" = "-u" ]; then shift; fi
cd "$LASAGNA_TEST_INTERACTION" || exit 1
case "$1" in
  has-session) test "$3" = "=approval-session" ;;
  show-options) printf '%%1\n' ;;
  display-message)
    x=0 y=0
    if [ ! -f command ]; then x=2 y=1; fi
    sed -e 's/#{session_name}/approval-session/g' -e 's/#{pane_id}/%1/g' \
        -e "s/#{pane_pid}/$(cat pid)/g" -e 's/#{pane_in_mode}/0/g' \
        -e "s/#{cursor_x}/$x/g" -e "s/#{cursor_y}/$y/g" \
        -e 's/#{pane_current_command}/codex/g' <<EOF
$5
EOF
    if [ -f command ]; then
      printf 'Would you like to run the following command?\n\n$ %s\n\n' "$(cat command)"
      if [ -f second ]; then
        printf '  1. Yes, proceed (y)\n› 2. No, and tell Codex what to do differently (esc)\n'
      else
        printf '› 1. Yes, proceed (y)\n  2. No, and tell Codex what to do differently (esc)\n'
      fi
      printf '\nPress enter to confirm or esc to cancel\n'
    else
      rule=──────────────────────────────────────────────
      printf '%s\n› Ask Codex to do anything\n%s\n  probe default · /tmp/work\n  ? for shortcuts\n' "$rule" "$rule"
    fi
    ;;
  send-keys)
    test "$3" = "%1" || exit 1
    for key do :; done
    printf '%s\n' "$key" >> keys
    case "$key" in
      Down) touch second ;;
      Up) rm -f second ;;
      Enter|Escape) rm -f command second ;;
      *) exit 1 ;;
    esac
    ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LASAGNA_TEST_INTERACTION", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return tmux.Tmux{Socket: "interaction-fixture"}, dir
}

func TestNativeInteractionHTTP(t *testing.T) {
	for _, remote := range []bool{false, true} {
		scope := "local"
		if remote {
			scope = "remote"
		}
		t.Run(scope, func(t *testing.T) {
			tm, dir := interactionTmux(t)
			write := func(name, contents string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			checkKeys := func(want string) {
				t.Helper()
				keys, err := os.ReadFile(filepath.Join(dir, "keys"))
				if string(keys) != want || err != nil && !os.IsNotExist(err) {
					t.Fatalf("tmux keys = %q, want %q (%v)", keys, want, err)
				}
			}
			main := nodeDaemon(t, t.TempDir(), "", nil)
			host := main
			if remote {
				host = nodeDaemon(t, t.TempDir(), "", nil)
			}
			host.Tmux = tm
			w, err := host.Store.Insert(api.Work{ID: "approval", Agent: "codex", Session: "approval-session", Status: api.StatusRunning})
			if err != nil {
				t.Fatal(err)
			}
			id := w.ID
			if remote {
				id = join(t, main, host).Name + ":" + id
			}
			c := clientOf(main)
			path := "/works/" + id + "/interaction"
			decode := func(body []byte) interactionHTTPPanel {
				t.Helper()
				var p interactionHTTPPanel
				if err := json.Unmarshal(body, &p); err != nil {
					t.Fatalf("interaction response %q: %v", body, err)
				}
				return p
			}
			get := func() interactionHTTPPanel {
				t.Helper()
				return decode(leadRequest(t, c, http.MethodGet, path, "", http.StatusOK))
			}
			post := func(seen, action string, status int) interactionHTTPPanel {
				t.Helper()
				body := fmt.Sprintf(`{"seen":%q,"action":%q}`, seen, action)
				result := leadRequest(t, c, http.MethodPost, path, body, status)
				if status == http.StatusOK {
					return decode(result)
				}
				return interactionHTTPPanel{}
			}
			action := func(p interactionHTTPPanel, key string, selected bool) {
				t.Helper()
				for _, a := range p.Actions {
					if a.Key == key {
						if a.Selected != selected || a.Label == "" {
							t.Fatalf("interaction action %q = %+v, want selected %v and a label", key, a, selected)
						}
						return
					}
				}
				t.Fatalf("interaction action %q missing from %+v", key, p.Actions)
			}

			write("pid", "1234")
			write("command", "printf QA")
			initial := get()
			if initial.State != "waiting" || initial.Kind != "permission" || initial.Title != interactionApproval ||
				!strings.Contains(initial.Body, "$ printf QA") || initial.Seen == "" {
				t.Fatalf("initial interaction = %+v", initial)
			}
			action(initial, "row-0", true)
			action(initial, "row-1", false)
			action(initial, "confirm", false)
			action(initial, "cancel", false)
			if seen := get().Seen; seen != initial.Seen {
				t.Fatal("unchanged prompt got a different token")
			}
			post(initial.Seen, "Enter", http.StatusConflict)
			// A remote prompt can change while Chat still shows the last
			// connected screen. Neither attempt may send a key to the new prompt.
			if remote {
				host.StopRemote()
				eventually(t, "node went offline", func() bool { return !connected(main)() })
				post(initial.Seen, "confirm", http.StatusServiceUnavailable)
				checkKeys("")
			}
			write("command", "printf QB")
			if remote {
				host.RestoreRemote()
				eventually(t, "node reconnected", connected(main))
			}
			post(initial.Seen, "confirm", http.StatusConflict)
			changed := get()
			write("pid", "5678")
			post(changed.Seen, "confirm", http.StatusConflict)
			checkKeys("")
			current := get()
			down := post(current.Seen, "row-1", http.StatusOK)
			action(down, "row-1", true)
			action(down, "row-0", false)
			checkKeys("Down\n")
			post(current.Seen, "confirm", http.StatusConflict)
			up := post(down.Seen, "row-0", http.StatusOK)
			action(up, "row-0", true)
			checkKeys("Down\nUp\n")
			if end := post(up.Seen, "confirm", http.StatusOK); end.Seen != "" || len(end.Actions) != 0 {
				t.Fatalf("approval still actionable after Enter: %+v", end)
			}
			checkKeys("Down\nUp\nEnter\n")

			// A new prompt with identical text needs a fresh decision.
			write("command", "printf QB")
			post(up.Seen, "confirm", http.StatusConflict)
			if end := post(get().Seen, "cancel", http.StatusOK); end.Seen != "" || len(end.Actions) != 0 {
				t.Fatalf("approval still actionable after Escape: %+v", end)
			}
			checkKeys("Down\nUp\nEnter\nEscape\n")
		})
	}
}
