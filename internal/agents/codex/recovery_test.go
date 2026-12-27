package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLeadSessionRequiresOneVerifiedCLIWriter(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "")
	work := t.TempDir()
	root := filepath.Join(home, ".codex", "sessions")
	const id = "01a2afe3-3a02-7590-b7f2-333eb7bcfe1a"
	makeFile := func(suffix, cwd, source, parent string) string {
		sid := id[:len(id)-1] + suffix
		path := putRollout(t, root, "2026/12/25", "2026-12-25T20-07-14", sid, sid)
		header := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,"originator":"codex-tui","source":%s,"parent_thread_id":%q}}`, sid, cwd, source, parent)
		if err := os.WriteFile(path, []byte(header+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	main := makeFile("a", work, `"cli"`, "")
	second := makeFile("b", work, `"cli"`, "")
	helper := makeFile("c", work, `{"subagent":"guardian"}`, "")
	child := makeFile("d", work, `"cli"`, id)
	other := makeFile("e", t.TempDir(), `"cli"`, "")
	partial := makeFile("f", work, `"cli"`, "")
	if err := os.Truncate(partial, 10); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(filepath.Dir(main), "rollout-2026-12-25T20-08-00-different.jsonl")
	data, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		files []string
		want  string
	}{
		{"no open files", nil, ""},
		{"primary plus guardians", []string{helper, main, child}, id},
		{"duplicate fd", []string{main, main}, id},
		{"only helpers", []string{helper, child}, ""},
		{"another work", []string{other}, ""},
		{"two leads", []string{main, second}, ""},
		{"incomplete metadata", []string{main, partial}, ""},
		{"misnamed file", []string{bad}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := leadSession(home, work, tt.files); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
