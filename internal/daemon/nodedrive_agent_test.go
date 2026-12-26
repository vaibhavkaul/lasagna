package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestCreateOnNodeRejectsUnavailableExplicitAgent(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	join(t, main, node)
	c := clientOf(main)
	if _, err := c.Create(api.CreateWork{Summary: "Reject unavailable lead", Node: "mini", Agent: "not-installed", Queue: true}); err == nil || !strings.Contains(err.Error(), "not-installed is unavailable on mini") {
		t.Fatalf("remote create returned %v", err)
	}
	if works, err := node.Store.List(); err != nil || len(works) != 0 {
		t.Fatalf("node got work despite rejection: %+v, %v", works, err)
	}
}

func TestCreateOnNodePreservesExplicitClaudeAgent(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	bin := t.TempDir()
	claude := filepath.Join(bin, "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	join(t, main, node)
	w, err := clientOf(main).Create(api.CreateWork{
		Summary: "Keep Claude on the remote machine", Node: "mini", Agent: "claude", Queue: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.Agent != "claude" {
		t.Fatalf("remote work agent = %q", w.Agent)
	}
}
