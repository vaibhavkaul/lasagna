package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestMoveOutPreservesAgentIdentity(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	folder := filepath.Join(main.StateDir, "work", "move-agent")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "AGENTS.md"), []byte("Muse work instructions."), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := main.Store.Insert(api.Work{
		ID: "move-agent", Agent: "muse", Summary: "Move the selected agent", Folder: folder,
		Session: "move-agent", Status: api.StatusQueued,
	}); err != nil {
		t.Fatal(err)
	}
	bundle, err := main.MoveOut("move-agent", "main")
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Agent != "muse" || !bundle.Queued || bundle.ClaudeMD != "Muse work instructions." {
		t.Fatalf("move bundle agent/state/instructions = %q / %v / %q", bundle.Agent, bundle.Queued, bundle.ClaudeMD)
	}
}

func TestMoveRejectsUnavailableRemoteAgentBeforeMoveOut(t *testing.T) {
	main, node := twoMachines(t)
	folder := filepath.Join(main.StateDir, "work", "unavailable-agent")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := main.Store.Insert(api.Work{
		ID: "unavailable-agent", Agent: "not-installed", Summary: "Keep the unsupported lead", Folder: folder,
		Session: "unavailable-agent", Status: api.StatusQueued,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := main.Move("unavailable-agent", "mini", false); err == nil || !strings.Contains(err.Error(), "not-installed is unavailable on mini") {
		t.Fatalf("move to unsupported node returned %v", err)
	}
	if got, err := main.Store.Get("unavailable-agent"); err != nil || got.Status != api.StatusQueued {
		t.Fatalf("source changed despite rejected move: %+v, %v", got, err)
	}
	if works, err := node.Store.List(); err != nil || len(works) != 0 {
		t.Fatalf("target got work despite rejected move: %+v, %v", works, err)
	}
}
