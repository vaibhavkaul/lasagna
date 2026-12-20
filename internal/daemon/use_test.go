package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// An Everyday work runs in Lasagna's scratch space and makes its output
// folder in ~/Documents/Lasagna only when it first saves something, named
// for the work (a blank one has to be named then). Removing the work takes
// the scratch folder and leaves the output folder.
func TestEverydayWorkSavesToItsOutputFolder(t *testing.T) {
	c, _, srv := startServer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if _, err := srv.SetUse(api.SetUse{Mode: api.UseEveryday}); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(home, "Documents", "Lasagna")
	w, err := c.Create(api.CreateWork{Summary: "Research team offsites", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if !w.Plain || w.Output != "" || !strings.HasPrefix(w.Folder, srv.StateDir) {
		t.Fatalf("work = plain %v output %q folder %s, want plain scratch with no output yet", w.Plain, w.Output, w.Folder)
	}
	if _, err := os.Stat(docs); !os.IsNotExist(err) {
		t.Fatalf("starting a work made %s: %v", docs, err)
	}
	if md, _ := os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md")); !strings.Contains(string(md), "output_folder") {
		t.Fatalf("CLAUDE.md doesn't ask for the output folder:\n%s", md)
	}
	if w, err = srv.OutputFolder(w.ID, api.OutputFolder{}); err != nil || w.Output != filepath.Join(docs, "research-team-offsites") {
		t.Fatalf("output = %q, %v", w.Output, err)
	}
	os.WriteFile(filepath.Join(w.Output, "offsites.md"), []byte("venues\n"), 0o644)

	blank, err := c.Create(api.CreateWork{Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.OutputFolder(blank.ID, api.OutputFolder{}); err == nil {
		t.Fatal("a work with no name got an output folder without one")
	}
	if blank, err = srv.OutputFolder(blank.ID, api.OutputFolder{Name: "Research team offsites"}); err != nil ||
		blank.Summary != "Research team offsites" || blank.Output != filepath.Join(docs, "research-team-offsites-2") {
		t.Fatalf("named blank work = %q in %q, %v", blank.Summary, blank.Output, err)
	}

	if err := c.Delete(w.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.Folder); !os.IsNotExist(err) {
		t.Fatalf("scratch folder stayed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(w.Output, "offsites.md")); err != nil {
		t.Fatalf("the saved file went with the work: %v", err)
	}
}

// Completing an Everyday work lists its output folder and moves only the
// files the user picked to the Trash; the rest, and the folder, stay.
func TestCompleteTrashesOnlyPickedOutput(t *testing.T) {
	c, _, srv := startServer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if _, err := srv.SetUse(api.SetUse{Mode: api.UseEveryday}); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: "Plan the offsite", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if w, err = srv.OutputFolder(w.ID, api.OutputFolder{}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(w.Output, "agenda.md"), []byte("day one\n"), 0o644)
	os.WriteFile(filepath.Join(w.Output, "draft.md"), []byte("scratch\n"), 0o644)
	if files, err := srv.OutputFiles(w.ID); err != nil || len(files) != 2 || files[0].Name != "agenda.md" || files[0].Size != 8 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	if _, err := c.CompleteTrashing(w.ID, []string{"draft.md"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".Trash", "draft.md")); err != nil {
		t.Fatalf("draft.md isn't in the Trash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(w.Output, "agenda.md")); err != nil {
		t.Fatalf("agenda.md wasn't kept: %v", err)
	}
}
