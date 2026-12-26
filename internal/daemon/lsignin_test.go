package daemon

import (
	"fmt"
	"os/exec"
	"strconv"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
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
