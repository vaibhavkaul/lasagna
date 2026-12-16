package daemon_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// fakeTakes puts a teammate on main and stands in for Claude and gh: the
// review answers with one finding on the plan or on api/handler.go.
func fakeTakes(t *testing.T, main *daemon.Server) {
	t.Helper()
	err := teammates.Save(teammates.Dir(main.StateDir), teammates.File{Profile: api.Teammate{
		Login: "dana", Name: "Dana Fox", Repos: []string{"acme/shop"}, Comments: true, PRs: true,
		Asks:  []api.ProfileLine{{ID: "a1", Text: "Asks for a test with every handler change"}},
		Areas: []api.ProfileArea{{Repo: "acme/shop", Path: "api/", Count: 5}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	oldClaude, oldGH := teammates.Claude, teammates.GH
	teammates.Claude = func(_ context.Context, _ []string, stdin []byte) ([]byte, error) {
		finding := map[string]any{"say": "Where is the test for this?", "from": "a1"}
		if strings.Contains(string(stdin), "api/handler.go") {
			finding["file"], finding["line"] = "api/handler.go", 1
		}
		out, _ := json.Marshal(map[string]any{"structured_output": map[string]any{"findings": []any{finding}}})
		return out, nil
	}
	teammates.GH = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("no gh in tests") }
	t.Cleanup(func() { teammates.Claude, teammates.GH = oldClaude, oldGH })
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// A take on a joined machine's work runs on the main: it reads the plan
// from the node's chat, then the node's diff once there is one, keeps the
// card in that work's chat on the main, suggests reviewers from the diff's
// paths, writes "Who will review this" on the node, and "Fix the checked
// ones" types into the agent there.
func TestTakeOnNodeWork(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	fakeTakes(t, main)
	tm := tmux.Tmux{Socket: fmt.Sprintf("lasagna-test-%d-%s", os.Getpid(), t.Name()), Config: "/dev/null"}
	node.Tmux = tm
	t.Cleanup(func() {
		_, _ = tm.Run("kill-server")
		tmpdir := os.Getenv("TMUX_TMPDIR")
		if tmpdir == "" {
			tmpdir = "/tmp"
		}
		_ = os.Remove(filepath.Join(tmpdir, fmt.Sprintf("tmux-%d", os.Getuid()), tm.Socket))
	})

	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "first")
	git(t, repo, "checkout", "-q", "-b", "fix-carts")
	folder := t.TempDir()
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "Fix empty carts", Folder: folder, Session: "w1",
		Status: api.StatusIdle}); err != nil {
		t.Fatal(err)
	}
	if err := node.Store.AddRepo("w1", api.WorkRepo{Name: "shop", Path: repo, Worktree: repo, Branch: "fix-carts"}); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(t.TempDir(), "t.jsonl")
	line := `{"type":"assistant","uuid":"u1","timestamp":"2026-12-01T10:00:00Z","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"Plan:\n1. Find the empty cart bug\n2. Fix the handler\n3. Ship it"}]}}` + "\n"
	if err := os.WriteFile(transcript, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Store.SetTranscript("w1", transcript); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.Run("new-session", "-d", "-s", "w1", "-x", "200", "-y", "50", "cat"); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	id := "mini:w1"
	eventually(t, "the node's work on the main", func() bool { _, ok := findWork(main, id); return ok })

	// No changes yet: the plan, from the node's chat.
	p, err := main.TakeNow(id, api.StartPreReview{Login: "dana"})
	if err != nil || p.State != api.PreReviewDone || p.Stage != api.TakePlan || !strings.Contains(p.Excerpt, "Find the empty cart bug") || len(p.Findings) != 1 {
		t.Fatalf("take on the plan: %+v %v", p, err)
	}
	page, err := clientOf(main).Chat(id, "", 200)
	if err != nil || len(page.Items) != 2 || page.Items[1].PreReview == nil || page.Items[1].PreReview.ID != p.ID {
		t.Fatalf("the node's chat on the main: %+v %v", page.Items, err)
	}

	// Changes: the node's diff, and a reviewer from its paths.
	if err := os.MkdirAll(filepath.Join(repo, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "api", "handler.go"), []byte("package api\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "handler")
	p, err = main.TakeNow(id, api.StartPreReview{Login: "dana"})
	if err != nil || p.Stage != api.TakeChanges || len(p.Findings) != 1 || p.Findings[0].File != "api/handler.go" {
		t.Fatalf("take on the changes: %+v %v", p, err)
	}
	wk, ok := findWork(main, id)
	if rv := main.WorkReviewers(wk, false); !ok || len(rv.Reviewers) != 1 || rv.Reviewers[0].Why != "owns api/" {
		t.Fatalf("reviewers of the node's work: %+v", rv)
	}
	if _, err := main.SetWorkReviewer(id, api.SetReviewer{Login: "dana"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(folder, work.ReviewersNote)); err != nil || !strings.Contains(string(b), "Dana") {
		t.Fatalf("reviewers note on the node: %q %v", b, err)
	}

	if _, err := main.FixPreReview(id, p.ID, []string{p.Findings[0].ID}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the message in the node's agent", func() bool {
		out, _ := tm.Run("capture-pane", "-p", "-t", "=w1:")
		return strings.Contains(out, "Where is the test for this?")
	})
}

// A node from before teammates' takes says to update it.
func TestTakeOnOldNode(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	fakeTakes(t, main)
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "old", Folder: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	restore := daemon.UseNodeFeatures([]string{api.FeatureUpdate, api.FeatureMove})
	join(t, main, node)
	restore()
	want := "Update mini to use review profiles' takes on its works"
	if _, err := main.StartPreReview("mini:w1", api.StartPreReview{Login: "dana"}); err == nil || err.Error() != want {
		t.Fatalf("take on an old node: %v", err)
	}
	req, _ := http.NewRequest("GET", "http://"+main.Addr+"/works/mini:w1/reviewers", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var rv api.WorkReviewers
	if err := json.NewDecoder(res.Body).Decode(&rv); err != nil || rv.Note != want {
		t.Fatalf("reviewers on an old node: %+v %v", rv, err)
	}
}
