package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

func TestNativeRepoGuard(t *testing.T) {
	code := t.TempDir()
	main := filepath.Join(code, "quiz")
	if err := os.MkdirAll(filepath.Join(main, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	work := api.Work{Folder: scratch, Repos: []api.WorkRepo{{Name: "quiz", Path: main, Worktree: filepath.Join(scratch, "quiz")}}}
	cfg := setup.Config{Workdir: code}
	for _, tt := range []struct {
		tool, key, command string
		deny               bool
	}{
		{"Bash", "command", `mkdir -p ~/repos && git clone "https://github.com/acme/quiz.git" ~/repos/quiz`, true},
		{"bash", "command", "cd /tmp; gh repo clone acme/quiz", true},
		{"Bash", "command", "git clone git@github.com:acme/quiz ~/repos/quiz", true},
		{"Bash", "command", "git -C /tmp clone https://github.com/acme/quiz", true},
		{"Bash", "command", "command git -c protocol.version=2 clone https://github.com/acme/quiz", true},
		{"Bash", "command", "git -C /tmp status", false},
		{"Bash", "command", "git clone https://github.com/acme/quiz " + main, false},
		{"Bash", "command", "git clone /tmp/mirror /tmp/dest", false},
		{"Bash", "command", "echo 'git clone https://github.com/acme/quiz'", false},
		{"Bash", "command", "cat <<EOF\ngit clone https://github.com/acme/quiz\nEOF", false},
		{"Bash", "command", "git -C " + main + " commit -m hello", true},
		{"Bash", "command", "git -C " + main + " status", false},
		{"Bash", "command", "git -C quiz commit -m hello", false},
		{"apply_patch", "command", "*** Begin Patch\n*** Update File: " + main + "/README\n*** End Patch", true},
		{"ApplyPatch", "patch", "*** Begin Patch\n*** Update File: " + main + "/README\n*** End Patch", true},
		{"write_file", "path", main + "/README", true},
		{"edit", "file_path", "quiz/file", false},
	} {
		guard := api.Guard{Tool: tt.tool, Cwd: scratch, Input: map[string]any{tt.key: tt.command}}
		got := nativeRepoGuard(work, cfg, guard)
		if (got.Decision == "deny") != tt.deny || tt.deny && !strings.Contains(got.Reason, "repo_add") || got.UpdatedInput != nil {
			t.Errorf("%s => %+v", tt.command, got)
		}
		if got := nativeRepoGuard(api.Work{Plain: true}, cfg, guard); got.Decision != "" {
			t.Errorf("unexpected plain guard %+v", got)
		}
	}
}
