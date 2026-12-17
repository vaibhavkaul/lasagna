package daemon_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
)

// Build output stays on the box: a look wakes it, runs the look script
// (here through an ssh stand-in that runs it in a folder playing the box's
// home), caps what it returns with a note, maps paths both ways, refuses
// paths that lead out of the work's worktrees (symlinks too), and leaves
// the box free to stop.
func TestBoxLook(t *testing.T) {
	var mu sync.Mutex
	machines := map[string]*cloud.Machine{}
	var ran []string
	defer daemon.UseProvider(func(_, key string) cloud.Provider {
		return fakeCloud{key: key, mu: &mu, ms: machines, ran: &ran, polls: map[string]int{}, hold: map[string]bool{}}
	})()
	defer daemon.UseRemoteMkdir(func(context.Context, string, string, string) error { return nil })()
	defer daemon.UseMutagen(func(stateDir string) boxsync.Mutagen {
		return boxsync.Mutagen{DataDir: filepath.Join(stateDir, "mutagen"), Run: func(context.Context, []string, string, ...string) ([]byte, error) {
			return []byte("[]"), nil
		}}
	})()
	home := t.TempDir()
	ssh := filepath.Join(t.TempDir(), "ssh")
	// ssh -F <config> -o BatchMode=yes -T <alias> <command>: only looks run.
	script := "#!/bin/sh\ncase \"$7\" in \"sh -c \"*) ;; *) exit 1 ;; esac\ncd '" + home + "' && HOME='" + home + "' exec /bin/sh -c \"$7\"\n"
	if err := os.WriteFile(ssh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	defer daemon.UseSSHProgram(ssh)()
	t.Setenv("DAYTONA_API_KEY", "dtn_sample_123")
	c, _, _ := startServer(t)
	w, tree := workWithRepo(t, c, "Invoice retries")

	look := func(req api.BoxLook) api.BoxLooked {
		t.Helper()
		out, err := c.BoxLook(w.ID, req)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := look(api.BoxLook{Op: api.BoxRead, Path: "build/x"}); !strings.Contains(out.Text, "no build box") {
		t.Fatalf("without a box: %+v", out)
	}

	mu.Lock()
	machines["sb-al-dente-penne"] = &cloud.Machine{ID: "sb-al-dente-penne", Name: "al-dente-penne", State: cloud.Stopped}
	mu.Unlock()
	if _, err := c.SetBuildBox(w.ID, &api.BuildBox{Provider: "daytona", ID: "sb-al-dente-penne"}); err != nil {
		t.Fatal(err)
	}

	// The box's copy of the worktree, with build output only it has.
	box := filepath.Join(home, daemon.RemoteDir(w.ID, "billing-service"))
	reports := filepath.Join(box, "build", "test-results")
	os.MkdirAll(reports, 0o755)
	var report strings.Builder
	for i := 1; i <= 3000; i++ {
		if i == 2999 {
			report.WriteString("FAILED InvoiceRetryTest > retriesTwice\n")
			continue
		}
		report.WriteString("<testcase name=\"case\"/>\n")
	}
	os.WriteFile(filepath.Join(reports, "TEST-InvoiceRetryTest.xml"), []byte(report.String()), 0o644)
	os.WriteFile(filepath.Join(box, "build", "big.log"), []byte(strings.Repeat(strings.Repeat("x", 999)+"\n", 400)), 0o644)
	os.WriteFile(filepath.Join(box, "build", "app.jar"), []byte("PK\x03\x04\x00\x00binary"), 0o644)
	os.WriteFile(filepath.Join(home, "secret.txt"), []byte("sample-secret\n"), 0o600)
	os.Symlink(filepath.Join(home, "secret.txt"), filepath.Join(box, "build", "escape"))

	// Reading wakes the box, numbers lines and says where to read on.
	out := look(api.BoxLook{Op: api.BoxRead, Path: "build/test-results/TEST-InvoiceRetryTest.xml"})
	if !strings.HasPrefix(out.Text, "Waking al-dente-penne…") || !strings.Contains(out.Text, "     1\t<testcase") ||
		!strings.Contains(out.Text, "lines 1-2000; the file goes on. Read on with offset=2001") {
		t.Fatalf("read: %.300s … %s", out.Text, out.Error)
	}
	// An absolute path here maps to the box; the last lines need no note.
	out = look(api.BoxLook{Op: api.BoxRead, Path: filepath.Join(tree, "build/test-results/TEST-InvoiceRetryTest.xml"), Offset: 2999})
	if out.Text != "  2999\tFAILED InvoiceRetryTest > retriesTwice\n  3000\t<testcase name=\"case\"/>\n" {
		t.Fatalf("read the end: %q %s", out.Text, out.Error)
	}
	if out := look(api.BoxLook{Op: api.BoxRead, Path: "build/big.log"}); !strings.Contains(out.Text, "[Cut at 256 KB: showing lines 1-262 of a 400000-byte file. Read on with offset=263.]") {
		t.Fatalf("big read: …%s %s", out.Text[max(0, len(out.Text)-200):], out.Error)
	}
	if out := look(api.BoxLook{Op: api.BoxRead, Path: "build/app.jar"}); !strings.Contains(out.Text, "binary file (12 bytes), not shown") {
		t.Fatalf("binary: %+v", out)
	}

	// Paths out of the worktrees are refused, here or on the box.
	for p, want := range map[string]string{
		"../../secret.txt":                "leads outside",
		"/etc/hosts":                      "isn't in one of this work's worktrees",
		"build/escape":                    "outside this work's worktrees on the box",
		"build/missing.xml":               "nothing there on the box",
		"build":                           "is a folder",
		filepath.Join(tree, "..", "x.go"): "isn't in one of this work's worktrees",
	} {
		if out := look(api.BoxLook{Op: api.BoxRead, Path: p}); out.Text != "" || !strings.Contains(out.Error, want) {
			t.Fatalf("read %s: %+v, want %q", p, out, want)
		}
	}

	// Search, with paths given back as they are here.
	local := filepath.Join(tree, "build", "test-results", "TEST-InvoiceRetryTest.xml")
	if out := look(api.BoxLook{Op: api.BoxGrep, Pattern: "FAILED|ERROR", Glob: "*.xml"}); out.Text != local+":2999:FAILED InvoiceRetryTest > retriesTwice\n" {
		t.Fatalf("grep: %+v", out)
	}
	if out := look(api.BoxLook{Op: api.BoxGrep, Pattern: "testcase", Path: "build", Max: 2}); !strings.Contains(out.Text, "[Showing the first 2 matches") {
		t.Fatalf("grep cap: %+v", out)
	}
	if out := look(api.BoxLook{Op: api.BoxGrep, Pattern: "sample-secret", Path: "build/escape"}); !strings.Contains(out.Error, "outside") {
		t.Fatalf("grep through a symlink: %+v", out)
	}
	// Listing needs GNU find, as the boxes have.
	if exec.Command("find", ".", "-maxdepth", "0", "-printf", "").Run() == nil {
		out := look(api.BoxLook{Op: api.BoxFind, Name: "*.xml", Minutes: 60})
		if !strings.HasPrefix(out.Text, "1 files, newest first") || !strings.Contains(out.Text, "\t"+local+"\n") {
			t.Fatalf("find: %+v", out)
		}
		if out := look(api.BoxLook{Op: api.BoxFind, Max: 1}); !strings.Contains(out.Text, "[Showing the newest 1; more match") {
			t.Fatalf("find cap: %+v", out)
		}
	}

	// Looks don't keep the box busy.
	if err := c.CloudMachine("daytona", "sb-al-dente-penne", "stop"); err != nil {
		t.Fatalf("stop after looks: %v", err)
	}
}
