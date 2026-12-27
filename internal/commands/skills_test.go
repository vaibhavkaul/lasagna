package commands

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeSkills(t *testing.T) {
	home, folder := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	skill := func(root, dir, name, desc string) {
		write(t, filepath.Join(root, ".agents", "skills", dir, "SKILL.md"), "---\nname: "+name+"\ndescription: "+desc+"\n---\nprivate")
	}
	skill(home, "ship", "ship", "user")
	skill(folder, "ship", "ship", "project")
	skill(folder, "model", "model", "override")
	skill(folder, "unsafe", "bad name", "invalid")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "SKILL.md"), "---\nname: secret\n---\n")
	if err := os.Symlink(outside, filepath.Join(folder, ".agents/skills/secret")); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, cmd := range NativeForWork("codex", home, folder) {
		switch cmd.Name {
		case "ship":
			n++
			if cmd.InsertText != "$ship" || cmd.Description != "project" || cmd.Source != SourceProject {
				t.Fatal(cmd)
			}
		case "model":
			if !cmd.Interactive || cmd.InsertText != "" {
				t.Fatal(cmd)
			}
		case "secret", "bad name":
			t.Fatal(cmd)
		}
	}
	if n != 1 {
		t.Fatalf("skill count %d", n)
	}
	bin := filepath.Join(home, "muse")
	write(t, bin, `#!/bin/sh
test "$1 $2 $3 $4" = "skills list --enabled-only --workspace" || exit 1
echo '{"skills":[{"name":"ship","scope":"project","description":"Ship it"},{"name":"exit"},{"name":"bad name"}]}'`)
	if err := os.Chmod(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home)
	list := NativeForWork("muse", home, folder)
	if len(list) != len(Native("muse"))+1 || list[len(list)-1].InsertText != "/ship" {
		t.Fatal(list)
	}
	t.Setenv("PATH", "")
	if len(NativeForWork("muse", home, folder)) != len(Native("muse")) {
		t.Fatal("missing CLI lost builtins")
	}
}
