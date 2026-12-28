package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

func TestDeviceSignInPrompts(t *testing.T) {
	const codexURL = "https://auth.openai.com/codex/device"
	const museURL = "https://auth.meta.com/oauth/device/?code=ZZZZ-9999"
	codexPrompt := "\n   %s\n\n2. Enter this one-time code (expires in 15 minutes)\n   \x1b[1mAB12-CD345\x1b[0m\n"
	musePrompt := "Open this page to sign in:\r\n  %s\r\nconfirm this code matches:\r\n  ZZZZ-9999\r\n"
	for _, tc := range []struct {
		name, tool, prompt, code, link string
	}{
		{"codex", "codex", fmt.Sprintf(codexPrompt, codexURL), "AB12-CD345", codexURL},
		{"muse", "muse", fmt.Sprintf(musePrompt, museURL), "ZZZZ-9999", museURL},
		{"codex partial code", "codex", "\n" + codexURL + "\n2. Enter this one-time code\n   AB12-CD34", "", ""},
		{"muse missing code", "muse", "Open this page to sign in:\n" + museURL, "", ""},
		{"muse mismatched code", "muse", fmt.Sprintf(musePrompt, "https://auth.meta.com/oauth/device/?code=OTHER"), "", ""},
		{"muse unrelated query", "muse", fmt.Sprintf(musePrompt, museURL+"&next=https://example.com"), "", ""},
		{"codex wrong host", "codex", fmt.Sprintf(codexPrompt, "https://auth.openai.com.example.com/codex/device"), "", ""},
		{"muse other agent's host", "muse", fmt.Sprintf(musePrompt, "https://auth.openai.com/oauth/device/"), "", ""},
		{"muse non-HTTPS", "muse", fmt.Sprintf(musePrompt, "http://auth.meta.com/oauth/device/"), "", ""},
		{"muse with userinfo", "muse", fmt.Sprintf(musePrompt, "https://other@auth.meta.com/oauth/device/"), "", ""},
		{"codex with port", "codex", fmt.Sprintf(codexPrompt, "https://auth.openai.com:443/codex/device"), "", ""},
		{"codex wrong path", "codex", fmt.Sprintf(codexPrompt, "https://auth.openai.com/codex/device/other"), "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, link := readSignInPrompt(tc.tool, tc.prompt)
			if code != tc.code || link != tc.link {
				t.Fatalf("code = %q, link = %q", code, link)
			}
		})
	}
}

func TestDeviceSignInProbes(t *testing.T) {
	for _, tc := range []struct {
		name, tool, script, output, wantResult, wantState string
		exit                                              int
	}{
		{"codex signed in", "codex", codexSignInProbe, "Logged in using ChatGPT", "CODEX:yes\n", api.SignInDone, 0},
		{"codex signed out", "codex", codexSignInProbe, "Not logged in", "CODEX:no\n", api.SignInNone, 1},
		{"codex failed", "codex", codexSignInProbe, "Error loading configuration", "", "", 1},
		{"muse signed in", "muse", museSignInProbe, "{\"allowance\":100}", "MUSE:yes\n", api.SignInDone, 0},
		{"muse signed out", "muse", museSignInProbe, "muse usage: not logged in: run \x60muse login\x60 first", "MUSE:no\n", api.SignInNone, 1},
		{"muse network error", "muse", museSignInProbe, "muse usage: network request timed out", "", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := tc.tool + "() { printf '%s\\n' \"$PROBE_OUTPUT\" >&2; return \"$PROBE_EXIT\"; }\n"
			cmd := exec.Command("sh", "-c", fake+tc.script)
			cmd.Env = []string{"PROBE_OUTPUT=" + tc.output, "PROBE_EXIT=" + strconv.Itoa(tc.exit)}
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != tc.wantResult {
				t.Fatalf("probe = %q, %v", out, err)
			}
			if state := deviceSignInState(string(out), tc.tool); state != tc.wantState {
				t.Fatalf("state = %q, want %q", state, tc.wantState)
			}
		})
	}
}

func TestSignInViewFiltersUnselectedAgent(t *testing.T) {
	s := &Server{}
	t.Cleanup(func() { signInStates.Delete(s) })
	stored := api.MachineSignIns{
		GitHub: api.SignIn{State: api.SignInDone, Account: "user"},
		Claude: api.SignIn{State: api.SignInDone, Account: "claude-user"},
		Muse:   api.SignIn{State: api.SignInDone},
	}
	codexFlow := api.SignIn{State: api.SignInStarted, Code: "AB12-CD345", URL: "https://auth.openai.com/codex/device"}
	s.setFlow("machine", "codex", &signInFlow{view: codexFlow})
	s.setFlow("machine", "claude", &signInFlow{view: api.SignIn{State: api.SignInStarted, URL: "https://claude.ai/oauth"}})

	got := s.signInView("machine", "codex", stored)
	if got.GitHub != stored.GitHub || got.Codex != codexFlow {
		t.Fatalf("selected sign-ins = %+v", got)
	}
	if got.Claude != (api.SignIn{State: api.SignInNone}) || got.Muse != (api.SignIn{}) {
		t.Fatalf("unselected sign-ins = %+v, %+v", got.Claude, got.Muse)
	}
}

func TestDeviceSignInRetryAfterUnreachableProbe(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	old := newProvider
	newProvider = func(string, string) cloud.Provider { return unreachableBox{} }
	t.Cleanup(func() { newProvider = old })
	if err := s.keys().Save("daytona", "sample-key"); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"codex", "muse"} {
		t.Run(agent, func(t *testing.T) {
			id := "sb-" + agent
			m := newMachineRecord(agent+"-machine", 30, agent)
			s.saveBox(id, boxRecord{Provider: "daytona", Role: api.RoleMachine, Machine: m})
			if s.machineSignedIn(id) {
				t.Fatal("a failed sign-in probe completed the stage")
			}
			got, _ := s.boxRecord(id)
			if st := got.Machine.stage(api.StageSignIn); st.State != api.StageFailed || st.Error == "" {
				t.Fatalf("sign-in stage isn't retryable: %+v", st)
			}
		})
	}
}

func TestGitHubProbeUpdatesJoinedNodeWarning(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		hasNodeID    bool
		exit         string
		cleared      bool
	}{
		{name: "verified", output: "GH:yes:tester", hasNodeID: true, exit: "0", cleared: true},
		{name: "verified by name", output: "GH:yes:tester", exit: "0", cleared: true},
		{name: "signed out", output: "GH:no", hasNodeID: true, exit: "0"},
		{name: "inconclusive", hasNodeID: true, exit: "0"},
		{name: "failed SSH", output: "GH:yes:tester", hasNodeID: true, exit: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			db, err := store.Open(filepath.Join(dir, "lasagna.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			events := make(chan api.Event, 5)
			s := &Server{Store: db, StateDir: dir, subs: map[chan api.Event]struct{}{events: {}}}
			t.Cleanup(func() {
				nodeHubs.Delete(s)
				buildBoxStates.Delete(s)
			})
			ssh := filepath.Join(dir, "ssh")
			if err := os.WriteFile(ssh, []byte("#!/bin/sh\nprintf '%s\\n' \"$PROBE_OUTPUT\"\nexit \"$PROBE_EXIT\"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(UseSSHProgram(ssh))
			t.Setenv("PROBE_OUTPUT", tc.output)
			t.Setenv("PROBE_EXIT", tc.exit)
			const boxID = "sb-one"
			s.box(boxID).login = cloud.SSHLogin{Host: "test.invalid", Expires: time.Now().Add(time.Hour)}
			target := api.Node{ID: "n-one", Name: "crooked-pasta"}
			other := api.Node{ID: "n-two", Name: "other-machine"}
			warnings := []string{api.ClaudeLoggedOut, githubLoggedOut, "jira logged out"}
			for _, n := range []api.Node{target, other} {
				if err := db.AddNode(n, "token-"+n.ID, false, ""); err != nil {
					t.Fatal(err)
				}
				s.hub().conns[n.ID] = &nodeConn{logins: slices.Clone(warnings)}
			}
			m := newMachineRecord(target.Name, 30, "muse")
			if tc.hasNodeID {
				m.NodeID = target.ID
			}
			s.saveBox(boxID, boxRecord{Role: api.RoleMachine, Machine: m})
			previous := s.withLive(target)
			if gh, _, _ := s.probeSignIn(context.Background(), nil, boxID); gh != tc.cleared {
				t.Fatalf("probe GitHub success = %v, want %v", gh, tc.cleared)
			}
			want := warnings
			if tc.cleared {
				want = []string{api.ClaudeLoggedOut, "jira logged out"}
			}
			nodes, err := s.Nodes()
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range nodes {
				expected := warnings
				if n.ID == target.ID {
					expected = want
				}
				if !slices.Equal(n.Logins, expected) {
					t.Errorf("%s warnings = %v, want %v", n.Name, n.Logins, expected)
				}
			}
			if !slices.Equal(previous.Logins, warnings) {
				t.Errorf("previous warnings changed to %v", previous.Logins)
			}
			if tc.cleared && len(events) != 1 || !tc.cleared && len(events) != 0 {
				t.Fatalf("emitted %d events after probe, want update = %v", len(events), tc.cleared)
			}
			if tc.cleared {
				if ev := <-events; ev.Type != "nodes" {
					t.Errorf("event = %+v, want nodes update", ev)
				}
				body, _ := json.Marshal(api.NodeInfo{Logins: warnings})
				s.nodeEvent(target, s.hub().conns[target.ID], api.NodeMsg{Method: "logins", Body: body})
				if got := s.withLive(target).Logins; !slices.Equal(got, warnings) {
					t.Errorf("later node report = %v, want %v", got, warnings)
				}
			}
		})
	}
}
