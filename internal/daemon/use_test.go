package daemon_test

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
)

// A work, Developer's too, runs in Lasagna's scratch space and makes its
// output folder in ~/Documents/Lasagna only when it first saves something,
// named for the work (a blank one has to be named then). Removing the
// work takes the scratch folder and leaves the output folder.
func TestWorkSavesToItsOutputFolder(t *testing.T) {
	c, _, srv := startServer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	docs := filepath.Join(home, "Documents", "Lasagna")
	w, err := c.Create(api.CreateWork{Summary: "Research team offsites", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if w.Plain || w.Output != "" || !strings.HasPrefix(w.Folder, srv.StateDir) {
		t.Fatalf("work = plain %v output %q folder %s, want a Developer work in scratch with no output yet", w.Plain, w.Output, w.Folder)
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

// Completing an Everyday work lists the user's files, not Lasagna's: the
// ones picked go to the Trash and the rest move into an output folder made
// for them.
func TestCompleteKeepsScratchFilesUnlessPicked(t *testing.T) {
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
	os.WriteFile(filepath.Join(w.Folder, "agenda.md"), []byte("day one\n"), 0o644)
	os.WriteFile(filepath.Join(w.Folder, "draft.md"), []byte("scratch\n"), 0o644)
	if files, err := srv.OutputFiles(w.ID); err != nil || len(files) != 2 || files[0].Name != "agenda.md" || files[0].Size != 8 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	done, err := c.CompleteTrashing(w.ID, []string{"draft.md"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".Trash", "draft.md")); err != nil {
		t.Fatalf("draft.md isn't in the Trash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(done.Output, "agenda.md")); done.Output == "" || err != nil {
		t.Fatalf("agenda.md wasn't kept in %q: %v", done.Output, err)
	}
}

// A work's servers: the agent names them (the same address again renames
// one), a named one covers a port found listening, the rest found show by
// their command, and each says whether it answers.
func TestWorkServers(t *testing.T) {
	c, _, srv := startServer(t)
	up, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	gone, _ := net.Listen("tcp", "127.0.0.1:0")
	downPort := gone.Addr().(*net.TCPAddr).Port
	gone.Close()
	upPort := up.Addr().(*net.TCPAddr).Port
	srv.FindPorts = func([]int) []daemon.Listen {
		return []daemon.Listen{{Port: upPort, Command: "node"}, {Port: downPort, Command: "java"}}
	}
	w, err := c.Create(api.CreateWork{Summary: "Run the billing app", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	fe := fmt.Sprintf("http://localhost:%d", upPort)
	if _, err := c.AddServer(w.ID, "Billing FE", fe); err != nil {
		t.Fatal(err)
	}
	list, err := c.AddServer(w.ID, "Billing frontend", fe+"/")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "Billing frontend" || !list[0].Up || list[0].Detected ||
		list[1].Name != "java" || list[1].URL != fmt.Sprintf("http://localhost:%d", downPort) || list[1].Up || !list[1].Detected {
		t.Fatalf("servers = %+v", list)
	}
	if _, err := c.AddServer(w.ID, "Files", "file:///tmp"); err == nil {
		t.Fatal("a server that isn't a web address was taken")
	}
	if list, err = c.RemoveServer(w.ID, "billing frontend"); err != nil || len(list) != 2 || list[0].Name != "node" || !list[0].Detected {
		t.Fatalf("after remove = %+v %v", list, err)
	}
}

func TestDeveloperOutputFollowsCodeFolder(t *testing.T) {
	c, _, srv := startServer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	code := filepath.Join(home, "code")
	repo := filepath.Join(code, "landing-page")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	set := func(change api.SetUse, folder string, override bool) {
		t.Helper()
		got, err := srv.SetUse(change)
		if err != nil || got.Folder != folder || got.FolderOverride != override {
			t.Fatalf("use=%+v err=%v want folder=%s override=%v", got, err, folder, override)
		}
	}
	set(api.SetUse{Mode: api.UseDeveloper, CodeFolder: &code}, code, false)
	w, err := c.Create(api.CreateWork{Summary: "Landing page", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		got, err := srv.OutputFolder(w.ID, api.OutputFolder{})
		if err != nil || got.Output != repo+"-2" || got.Folder != w.Folder {
			t.Fatalf("folder=%q output=%q err=%v", got.Folder, got.Output, err)
		}
	}
	check()
	docs := filepath.Join(home, "Documents", "Lasagna")
	set(api.SetUse{Folder: &docs}, docs, true)
	next := t.TempDir()
	set(api.SetUse{CodeFolder: &next}, docs, true)
	check()
	reset := ""
	set(api.SetUse{Folder: &reset}, next, false)
	set(api.SetUse{Mode: api.UseEveryday}, docs, false)
	set(api.SetUse{Mode: api.UseDeveloper}, next, false)
	check()
}
