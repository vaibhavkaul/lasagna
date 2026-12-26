package daemon_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

const previousMuseConversation = "previous-conversation"

func museConversationHook(work, launch, session string) api.Hook {
	return api.Hook{Work: work, Event: "agent-muse", LaunchID: launch, Payload: map[string]any{"session_id": session}}
}

func endedMuse(t *testing.T) (*client.Client, *daemon.Server, api.Work, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	c, _, s := startServer(t)
	stubLeads(t, s.StateDir)
	w, err := c.Create(api.CreateWork{Agent: "muse"})
	if err != nil {
		t.Fatal(err)
	}
	old, _ := readLaunch(t, w, "")
	if err := c.Hook(museConversationHook(w.ID, old, previousMuseConversation)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil {
		t.Fatal(err)
	}
	s.Reap()
	return c, s, w, old
}

func TestFreshResumeFallback(t *testing.T) {
	for _, tc := range []struct {
		name        string
		replacement string
		want        string
	}{
		{name: "exits-before-binding", want: previousMuseConversation},
		{name: "binds-before-exiting", replacement: "new-conversation", want: "new-conversation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s, w, old := endedMuse(t)
			leadRequest(t, c, http.MethodPost, "/works/"+w.ID+"/resume?fresh=1", `{}`, http.StatusOK)
			fresh, args := readLaunch(t, w, old)
			if strings.Contains(args, previousMuseConversation) {
				t.Fatalf("fresh launch resumed the previous conversation: %q", args)
			}

			// Reopen the database in a new server while the fresh pane is alive.
			if err := s.Store.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := store.Open(filepath.Join(s.StateDir, "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			restarted := &daemon.Server{Store: db, StateDir: s.StateDir, Tmux: s.Tmux}
			restarted.Reap()
			if err := restarted.Hook(museConversationHook(w.ID, old, "stale-conversation")); err != nil {
				t.Fatal(err)
			}
			check := func(status, id string) {
				t.Helper()
				got, err := restarted.Get(w.ID)
				if err != nil || got.Status != status || got.AgentSessionID != id {
					t.Fatalf("work status = %q, conversation = %q, err = %v; want %q and %q", got.Status, got.AgentSessionID, err, status, id)
				}
			}
			check(api.StatusRunning, "")
			if tc.replacement != "" {
				if err := restarted.Hook(museConversationHook(w.ID, fresh, tc.replacement)); err != nil {
					t.Fatal(err)
				}
				check(api.StatusRunning, tc.replacement)
			}
			if _, err := s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil {
				t.Fatal(err)
			}
			restarted.Reap()
			if err := restarted.Hook(museConversationHook(w.ID, fresh, "late-conversation")); err != nil {
				t.Fatal(err)
			}
			check(api.StatusEnded, tc.want)

			for _, launch := range []string{old, fresh} {
				if err := os.Remove(filepath.Join(w.Folder, launch+".args")); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := restarted.Resume(w.ID); err != nil {
				t.Fatal(err)
			}
			_, args = readLaunch(t, w, "")
			if !strings.HasPrefix(args, "resume\n"+tc.want+"\n") {
				t.Fatalf("resume args = %q, want resume for %q", args, tc.want)
			}
		})
	}
}

func TestFreshResumePaneSetupFailure(t *testing.T) {
	for _, tc := range []struct {
		name        string
		replacement string
		want        string
	}{
		{name: "unbound", want: previousMuseConversation},
		{name: "bound", replacement: "new-conversation", want: "new-conversation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s, w, old := endedMuse(t)

			realTmux, err := exec.LookPath("tmux")
			if err != nil {
				t.Fatal(err)
			}
			failFile := filepath.Join(s.StateDir, "fail-pane-setup")
			t.Setenv("LASAGNA_TEST_REAL_TMUX", realTmux)
			t.Setenv("LASAGNA_TEST_FAIL_FILE", failFile)
			tmuxStub := `#!/bin/sh
if [ "$5" = set-option ] && [ "$8" = @lasagna_agent ]; then
    while [ ! -f "$LASAGNA_TEST_FAIL_FILE" ]; do sleep .01; done
    echo "test pane setup failure" >&2
    exit 1
fi
exec "$LASAGNA_TEST_REAL_TMUX" "$@"
`
			if err := os.WriteFile(filepath.Join(s.StateDir, "bin", "tmux"), []byte(tmuxStub), 0755); err != nil {
				t.Fatal(err)
			}
			// Once the pane has started, let the setup fail with or without a bound ID.
			req := httptest.NewRequest(http.MethodPost, c.Base+"/works/"+w.ID+"/resume?fresh=1", nil)
			req.Header.Set("Authorization", "Bearer "+c.Token)
			res := httptest.NewRecorder()
			done := make(chan struct{})
			defer func() {
				_ = os.WriteFile(failFile, nil, 0600)
				<-done
			}()
			go func() {
				s.Handler().ServeHTTP(res, req)
				close(done)
			}()
			fresh, _ := readLaunch(t, w, old)
			if tc.replacement != "" {
				if err := c.Hook(museConversationHook(w.ID, fresh, tc.replacement)); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(failFile, nil, 0600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("fresh resume did not return after tmux setup failed")
			}
			if res.Code != http.StatusInternalServerError || !strings.Contains(res.Body.String(), "test pane setup failure") {
				t.Fatalf("fresh resume response = %d, %s", res.Code, res.Body)
			}
			got, err := c.Get(w.ID)
			if err != nil || got.Status != api.StatusEnded || got.AgentSessionID != tc.want {
				t.Fatalf("after setup error, status = %q, conversation = %q, err = %v; want ended and %q", got.Status, got.AgentSessionID, err, tc.want)
			}
			if _, err := s.Tmux.Run("has-session", "-t", "="+w.Session); err == nil {
				t.Fatal("fresh pane is still alive after its setup failed")
			}
		})
	}
}
