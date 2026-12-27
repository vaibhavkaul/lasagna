package work

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestKeysAndBranch(t *testing.T) {
	if got := Keys("B2B-3720 and PLAT-12, again B2B-3720, not utf-8 or UTF-8"); strings.Join(got, ",") != "B2B-3720,PLAT-12,UTF-8" {
		t.Fatalf("Keys = %v", got)
	}
	w := api.Work{ID: "w-1a2b", Summary: "B2B-3720 Speed up the tts-business login!"}
	if got := Branch(w); got != "w-1a2b-b2b-3720-speed-up-the-tts-business-login" {
		t.Fatalf("Branch without a ticket = %q", got)
	}
	w.Tickets = []api.Ticket{{Key: "B2B-3720"}}
	if got := Branch(w); got != "B2B-3720-speed-up-the-tts-business-login" {
		t.Fatalf("Branch with a ticket = %q", got)
	}
	if got := Slug(strings.Repeat("word ", 20), 40); len(got) > 40 || strings.HasSuffix(got, "-") {
		t.Fatalf("Slug = %q", got)
	}
}

// Pre-trust changes only its own entry, keeps every other byte, and is a
// no-op the second time.
func TestPreTrustKeepsTheRestOfTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	orig := `{
  "numStartups": 12,
  "projects": {
    "/existing": {
      "allowedTools": ["Bash(ls:*)"],
      "hasTrustDialogAccepted": true
    },
    "/half": {"hasTrustDialogAccepted": false, "x": "a\"}b"}
  },
  "tail": [1, {"projects": {}}]
}
`
	os.WriteFile(path, []byte(orig), 0o600)

	if err := PreTrust(path, "/w/new"); err != nil {
		t.Fatal(err)
	}
	if err := PreTrust(path, "/half"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	var doc struct {
		Projects map[string]map[string]any `json:"projects"`
	}
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatalf("not JSON any more: %v\n%s", err, got)
	}
	for _, p := range []string{"/w/new", "/half", "/existing"} {
		if doc.Projects[p]["hasTrustDialogAccepted"] != true {
			t.Fatalf("%s not trusted:\n%s", p, got)
		}
	}
	want := strings.Replace(orig, `"projects": {`, `"projects": {"/w/new": {"hasTrustDialogAccepted": true},`, 1)
	want = strings.Replace(want, `"hasTrustDialogAccepted": false`, `"hasTrustDialogAccepted": true`, 1)
	if string(got) != want {
		t.Fatalf("other bytes changed:\n%s\nwant:\n%s", got, want)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", st.Mode().Perm())
	}
	if out, changed, _ := WithTrust(got, "/w/new"); changed || string(out) != string(got) {
		t.Fatal("second pre-trust changed the file")
	}
}

func TestPreTrustNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	if err := PreTrust(path, "/w/a"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `"/w/a":{"hasTrustDialogAccepted":true}`) {
		t.Fatalf("new file = %s", b)
	}
	if _, _, err := WithTrust([]byte("not json"), "/w/a"); err == nil {
		t.Fatal("invalid JSON was rewritten")
	}
}

// The daemon pre-trusts several works' folders at once: every folder ends
// up trusted.
func TestPreTrustConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := PreTrust(path, fmt.Sprintf("/w/%d", i)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	b, _ := os.ReadFile(path)
	for i := range 8 {
		if !strings.Contains(string(b), fmt.Sprintf(`"/w/%d"`, i)) {
			t.Errorf("/w/%d isn't trusted: %s", i, b)
		}
	}
}

func TestClaudeMD(t *testing.T) {
	md := ClaudeMD(api.Work{ID: "w-1", Summary: "Fix login"})
	for _, want := range []string{"Lasagna work w-1", "Fix login", "`work_get`", "`ticket_link`", "`work_set_summary`", "`gh pr create`",
		"without being asked", "`pr_link` it", "`ticket_link` it", "`link_add` it", "already linked",
		"`artifact_present`", "scratch or output folder", "relative CSS and raster images", "Static file previews disable scripts",
		"Localhost requires a listener owned by this work and an explicit HTTP port", "Markdown link to the same file or URL",
		"`link_add` for reference docs"} {
		if !strings.Contains(md, want) {
			t.Fatalf("CLAUDE.md lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "lasagna work ") || strings.Contains(md, "pr_create") || strings.Contains(md, "ticket_create") {
		t.Fatalf("CLAUDE.md still tells the agent to run lasagna work commands:\n%s", md)
	}
}

func TestInstructionFileSelection(t *testing.T) {
	for _, tc := range []struct {
		agent string
		want  string
	}{
		{"", "CLAUDE.md"},
		{"claude", "CLAUDE.md"},
		{"legacy-custom-command", "CLAUDE.md"},
		{"codex", "AGENTS.md"},
		{"muse", "AGENTS.md"},
		{"agy", "AGENTS.md"},
	} {
		if got := InstructionsFile(api.Work{Agent: tc.agent}); got != tc.want {
			t.Errorf("InstructionsFile(%q) = %q, want %q", tc.agent, got, tc.want)
		}
	}
}

func TestNonClaudeInstructionsAndNotes(t *testing.T) {
	dir := t.TempDir()
	w := api.Work{ID: "w-2", Agent: "muse", Summary: "Fix the invoice retry", Folder: dir}
	for _, note := range []struct{ name, body string }{
		{MovedNote, "Moved from another machine."},
		{HelpersNote, "Helper roster note."},
		{ReviewersNote, "Reviewer preferences."},
		{PairNote, "Pairing instructions."},
	} {
		if err := os.WriteFile(filepath.Join(dir, note.name), []byte(note.body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteClaudeMD(w); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "AGENTS.md")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Lasagna work w-2", "Fix the invoice retry", "call the lasagna `repo_add` tool",
		"pause repository edits and report the problem", "Ordinary folders that are not repositories can be used directly",
		"does not automatically guard", "or route its terminal commands to a build box",
		"`artifact_present`", "Markdown link to the same file or URL",
		"Moved from another machine.", "Helper roster note.", "Reviewer preferences.", "Pairing instructions.",
	} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("AGENTS.md lacks %q:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{"CLAUDE.md", "hook guard", "Lasagna sends them there", "--add-dir"} {
		if strings.Contains(string(got), forbidden) {
			t.Fatalf("AGENTS.md contains Claude-only or automatic-routing text %q:\n%s", forbidden, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("unexpected CLAUDE.md was written (stat error %v)", err)
	}
}

func TestAttachmentsInFirstPrompt(t *testing.T) {
	w := api.Work{ID: "w-1", Summary: "Login is cut off"}
	if got := FirstPromptFrom(w, ""); got != "Login is cut off" {
		t.Fatalf("FirstPrompt without images = %q", got)
	}
	w.Attachments = []api.Attachment{{N: 1, Path: "attachments/1-shot.png"}, {N: 2, Path: "attachments/2-more.png"}}
	if got := FirstPromptFrom(w, ""); !strings.Contains(got, "Screenshots attached for this work: attachments/1-shot.png, attachments/2-more.png. Read them first.") {
		t.Fatalf("FirstPrompt = %q", got)
	}
}

// Claude looks a folder up by its real path, so one reached through a
// symlink is trusted under both names.
func TestPreTrustSymlinkedFolder(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.MkdirAll(filepath.Join(real, "w-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(dir, "claude.json")
	if err := PreTrust(conf, filepath.Join(link, "w-1")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(conf)
	compact := strings.Join(strings.Fields(string(b)), "")
	resolved, _ := filepath.EvalSymlinks(filepath.Join(real, "w-1"))
	for _, want := range []string{filepath.Join(link, "w-1"), resolved} {
		if !strings.Contains(compact, `"`+want+`":{"hasTrustDialogAccepted":true}`) {
			t.Fatalf("%s not trusted:\n%s", want, b)
		}
	}
}

// Uninstall removes only the entries under Lasagna's state dir, wherever
// they sit among the others, and leaves every other byte alone.
func TestUnTrustUnderRemovesOnlyLasagnasEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "claude.json")
	home := "/u/.lasagna"
	in := `{
  "numStartups": 3,
  "projects": {
    "/u/.lasagna/work/w-1": {
      "hasTrustDialogAccepted": true
    },
    "/u/code/app": {
      "allowedTools": ["Bash"],
      "hasTrustDialogAccepted": true
    },
    "/u/.lasagna": {
      "hasTrustDialogAccepted": true
    },
    "/u/.lasagnaother": {
      "hasTrustDialogAccepted": false
    },
    "/u/.lasagna/work/w-2": {
      "hasTrustDialogAccepted": true
    }
  },
  "theme": "dark"
}
`
	if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := UnTrustUnder(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 3 {
		t.Fatalf("removed = %v, want the three entries under %s", removed, home)
	}
	b, _ := os.ReadFile(path)
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("result is not JSON: %v\n%s", err, b)
	}
	projects := got["projects"].(map[string]any)
	if len(projects) != 2 || projects["/u/code/app"] == nil || projects["/u/.lasagnaother"] == nil {
		t.Fatalf("projects left = %v, want /u/code/app and /u/.lasagnaother", projects)
	}
	// The kept entry's own bytes are untouched.
	if !strings.Contains(string(b), `"/u/code/app": {
      "allowedTools": ["Bash"],
      "hasTrustDialogAccepted": true
    }`) || !strings.Contains(string(b), `"theme": "dark"`) {
		t.Fatalf("other bytes changed:\n%s", b)
	}
	// Nothing left to remove: the file is not written again.
	if removed, err := UnTrustUnder(path, home); err != nil || len(removed) != 0 {
		t.Fatalf("second run: removed %v, err %v", removed, err)
	}
}
