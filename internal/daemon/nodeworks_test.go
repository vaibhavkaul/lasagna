package daemon_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

func findWork(srv *daemon.Server, id string) (api.Work, bool) {
	works, err := srv.AllWorks()
	if err != nil {
		return api.Work{}, false
	}
	for _, w := range works {
		if w.ID == id {
			return w, true
		}
	}
	return api.Work{}, false
}

// A joined machine's works show on the main, under ids that can't collide
// with the main's own, and keep up with their status.
func TestNodeWorksOnMain(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	for _, db := range []*daemon.Server{main, node} {
		if _, err := db.Store.Insert(api.Work{ID: "w1", Summary: "same id on both"}); err != nil {
			t.Fatal(err)
		}
	}
	join(t, main, node)
	eventually(t, "the node's work on the main", func() bool {
		w, ok := findWork(main, "mini:w1")
		return ok && w.Node == "mini" && w.Status == api.StatusStarting
	})
	if w, ok := findWork(main, "w1"); !ok || w.Node != "" {
		t.Fatalf("the main's own work: %+v %v", w, ok)
	}

	if err := node.Hook(api.Hook{Work: "w1", Event: "UserPromptSubmit"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the node's status on the main", func() bool {
		w, _ := findWork(main, "mini:w1")
		return w.Status == api.StatusWorking
	})
	if w, _ := findWork(node, "w1"); w.Node != "" {
		t.Fatalf("the node's own view of its work: %+v", w)
	}
}

// A node that goes away leaves its works listed, marked offline.
func TestNodeWorksOffline(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "on the node"}); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	eventually(t, "the node's work on the main", func() bool { _, ok := findWork(main, "mini:w1"); return ok })
	stop(node)
	eventually(t, "the work marked offline", func() bool {
		w, ok := findWork(main, "mini:w1")
		return ok && w.Offline
	})
}

// ghostTmux gives a test daemon a tmux socket of its own, with no server
// on it, so completing a work there touches no real session.
func ghostTmux(t *testing.T, srv *daemon.Server) {
	srv.Tmux = tmux.Tmux{Socket: fmt.Sprintf("lasagna-test-ghost-%d", time.Now().UnixNano())}
}

// noEventFor fails when, within d, the main tells its clients about id in
// any way but "removed".
func noEventFor(t *testing.T, events <-chan api.Event, id string, d time.Duration) {
	t.Helper()
	deadline := time.After(d)
	for {
		select {
		case ev := <-events:
			if ev.Work != nil && ev.Work.ID == id {
				t.Fatalf("event for the completed work: %s %+v", ev.Type, ev.Work)
			}
		case <-deadline:
			return
		}
	}
}

// Completing a joined machine's work from the main removes it from the
// main's list at once, with a "removed" event under the main's id, and
// never an update carrying its completed record. Completing it again
// doesn't bring it back.
func TestCompleteNodeWorkRemoves(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	ghostTmux(t, node)
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "AP-1 Move the sample links"}); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Store.SetError("w1", "tb PRs: sample failure"); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	eventually(t, "the node's work on the main", func() bool { _, ok := findWork(main, "mini:w1"); return ok })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c := clientOf(main)
	events := listen(t, ctx, c)
	done, err := c.Complete("mini:w1", false)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != api.StatusCompleted || done.ID != "mini:w1" {
		t.Fatalf("completed %+v", done)
	}
	if _, ok := findWork(main, "mini:w1"); ok {
		t.Fatal("still listed on the main right after completing")
	}
	nextEvent(t, ctx, events, "removed", func(ev api.Event) bool {
		if ev.Work != nil && ev.Work.ID == "mini:w1" {
			t.Fatalf("event for the completed work: %s %+v", ev.Type, ev.Work)
		}
		return ev.Type == "removed" && ev.ID == "mini:w1"
	})

	// Again, as from a stale card: the node has nothing new to list.
	if _, err := c.Complete("mini:w1", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := findWork(main, "mini:w1"); ok {
		t.Fatal("completing again brought it back")
	}
	noEventFor(t, events, "mini:w1", 500*time.Millisecond)
	if _, ok := findWork(main, "mini:w1"); ok {
		t.Fatal("back on the main")
	}
}

// A work the main still lists but the node completed (with no new list
// from it yet) isn't served from the main's copy: reading or opening it
// says there is no such work, and the main drops it.
func TestRemoteWorkNotStale(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "done there"}); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	eventually(t, "the node's work on the main", func() bool { _, ok := findWork(main, "mini:w1"); return ok })
	// Completed behind the main's back: no event, so no new list.
	if err := node.Store.MarkCompleted("w1", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, ok := findWork(main, "mini:w1"); !ok {
		t.Fatal("the main dropped it before asking")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c := clientOf(main)
	events := listen(t, ctx, c)
	if w, err := c.Get("mini:w1"); err == nil {
		t.Fatalf("served the stale copy: %+v", w)
	}
	if _, ok := findWork(main, "mini:w1"); ok {
		t.Fatal("still listed after the node said it's completed")
	}
	nextEvent(t, ctx, events, "removed", func(ev api.Event) bool { return ev.Type == "removed" && ev.ID == "mini:w1" })
	if _, err := c.Mirror("mini:w1"); err == nil || !strings.Contains(err.Error(), "no such work") {
		t.Fatalf("opening it: %v", err)
	}
	if _, ok := findWork(main, "mini:w1"); ok {
		t.Fatal("opening it brought it back")
	}
}
