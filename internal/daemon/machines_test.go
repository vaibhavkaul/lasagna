package daemon_test

import (
	"context"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// This machine's stats are real readings, and its room is worked out.
func TestMachine(t *testing.T) {
	srv := nodeDaemon(t, t.TempDir(), "", nil)
	st := srv.Machine()
	if st.Name == "" || st.Version != "v1.0.0" || st.OS == "" || st.Cores <= 0 ||
		st.MemTotal == 0 || st.MemUsed == 0 || st.MemUsed > st.MemTotal ||
		st.DiskTotal == 0 || st.DiskFree == 0 || st.DiskFree > st.DiskTotal || st.Room < 0 {
		t.Fatalf("machine %+v", st)
	}
}

// The main lists itself first, then a joined machine with its stats asked
// over the connection; once that machine is gone, with what is known of it.
func TestMachinesThroughANode(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	join(t, main, node)
	list := main.Machines(context.Background())
	if len(list) != 2 || !list[0].This || list[0].Stats == nil || list[1].Name != "mini" ||
		!list[1].Online || list[1].Stats == nil || list[1].Stats.Name != "mini" || list[1].Stats.Cores <= 0 {
		t.Fatalf("machines %+v", list)
	}
	stop(node)
	eventually(t, "the node to be offline", func() bool {
		l := main.Machines(context.Background())
		return len(l) == 2 && !l[1].Online && l[1].Stats == nil && l[1].Version == "v1.0.0" && l[1].LastSeen > 0
	})
}

func TestMachineClaudeDiagnostics(t *testing.T) {
	defer claudebin.Set(claudebin.Path())
	for _, tc := range []struct {
		agent, path string
		show        bool
	}{
		{"", "", true},
		{"claude", "", true},
		{"muse", "", false},
		{"codex", "", false},
		{"codex", "/path/to/claude", true},
	} {
		dir := t.TempDir()
		if err := setup.Save(dir, setup.Config{Workdir: dir, DefaultAgent: tc.agent}); err != nil {
			t.Fatal(err)
		}
		s := nodeDaemon(t, dir, "", nil)
		s.ClaudeCheck = func() api.ClaudeInstall {
			return api.ClaudeInstall{Path: tc.path, Issues: []api.ClaudeIssue{{Problem: "test issue"}}}
		}
		s.CheckClaude()
		if got := s.Machine().Claude; (got != nil) != tc.show {
			t.Errorf("default %q, Claude path %q: diagnostics = %+v, want visible %v", tc.agent, tc.path, got, tc.show)
		}
	}
}
