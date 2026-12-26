package daemon

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

func TestMachineOptionsSurviveRetry(t *testing.T) {
	req := api.MakeMachine{Agent: "codex", Agents: []string{"muse", "codex"}, DeveloperTools: []string{}}
	if err := validateMachineOptions(req); err != nil {
		t.Fatal(err)
	}
	m := configuredMachine("sample", api.DefaultSleepMinutes, req)
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var restored machineRecord
	if err = json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.agent() != "codex" || restored.SleepMinutes != 60 || !slices.Equal(restored.selectedAgents(), req.Agents) {
		t.Fatalf("restored %+v", restored)
	}
	script := cloud.MachineBootstrap(nil, "dev", "", restored.selectedAgents(), restored.DeveloperTools)
	for _, want := range []string{"dev.meta.ai/install.sh", "chatgpt.com/codex/install.sh"} {
		if strings.Count(script, want) != 1 {
			t.Errorf("expected one %s", want)
		}
	}
	for _, skip := range []string{"mise.run", "git-crypt", "claude.ai/install.sh"} {
		if strings.Contains(script, skip) {
			t.Errorf("unexpected %s", skip)
		}
	}
	for _, tools := range [][]string{nil, {"mise"}, {"git-crypt"}} {
		script = cloud.MachineBootstrap(nil, "dev", "", []string{"claude"}, tools)
		for tool, marker := range map[string]string{"mise": "mise.run", "git-crypt": "git-crypt"} {
			if strings.Contains(script, marker) != (tools == nil || slices.Contains(tools, tool)) {
				t.Errorf("wrong %s selection for %v", tool, tools)
			}
		}
	}
}

func TestValidateMachineOptions(t *testing.T) {
	for _, req := range []api.MakeMachine{
		{Agent: "muse", Agents: []string{"codex"}},
		{Agent: "muse", Agents: []string{"muse", "agy"}},
		{Agent: "muse", Agents: []string{"muse", "muse"}},
		{Agent: "codex", DeveloperTools: []string{"invalid"}},
	} {
		if validateMachineOptions(req) == nil {
			t.Errorf("accepted %+v", req)
		}
	}
}

func TestMachineSignInIncludesAdditionalAgents(t *testing.T) {
	s := &Server{}
	t.Cleanup(func() { signInStates.Delete(s) })
	m := newMachineRecord("test", 60, "muse")
	m.InstalledAgents = []string{"muse", "codex"}
	m.SignIn.Muse.State = api.SignInDone
	s.setFlow("box", "codex", &signInFlow{view: api.SignIn{State: api.SignInStarted}})
	got := s.signInView("box", m.agent(), m.SignIn, m.InstalledAgents...)
	if got.Codex.State != api.SignInStarted || got.Muse.State != api.SignInDone || m.hasAgent("claude") || !m.hasAgent("codex") {
		t.Fatalf("agent state %+v", got)
	}
}

func TestSecurityUpdatesForNewMachine(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		provider cloud.Provider
		enabled  *bool
		want     bool
	}{
		{&cloud.AWS{}, nil, true},
		{&cloud.AWS{}, &on, true},
		{&cloud.AWS{}, &off, false},
		{&cloud.AWS{AMI: "custom"}, &on, false},
		{&cloud.AWS{SSHUser: "custom"}, nil, false},
		{&cloud.Daytona{}, &on, false},
	} {
		if got := securityUpdatesForNewMachine(tc.provider, tc.enabled); got != tc.want {
			t.Errorf("%T, enabled %v: got %t", tc.provider, tc.enabled, got)
		}
	}
}
