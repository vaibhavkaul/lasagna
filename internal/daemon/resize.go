package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

// Resizing a build box. Providers can't change a box's size, so a resize
// is a replacement: a new box of the new size with the same repos, needs,
// Docker and auto-stop (under a fresh pasta name), then, once it's ready,
// every work building on the old box moves to it, and the old box goes.
// Any failure before the works move deletes the new box and leaves the old
// one and its works as they were.

// resizeIdleWait bounds waiting for commands on the old box to finish
// before its works move.
var resizeIdleWait = 10 * time.Minute

type resizeSet struct {
	mu  sync.Mutex
	ids map[string]bool
}

var resizeSets sync.Map // *Server -> *resizeSet

func (s *Server) resizeSet() *resizeSet {
	v, _ := resizeSets.LoadOrStore(s, &resizeSet{ids: map[string]bool{}})
	return v.(*resizeSet)
}

// resizing reports whether a resize of box id is under way here.
func (s *Server) resizing(id string) bool {
	rs := s.resizeSet()
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.ids[id]
}

// ResizeBox starts replacing a box with one of a new size. It returns once
// the resize is under way; the box's Resize shows how far it got.
func (s *Server) ResizeBox(ctx context.Context, provider, id string, req api.ResizeBox) error {
	p := s.provider(provider)
	if p == nil {
		return errors.New(provider + " isn't set up")
	}
	if req.VCPU < 1 || req.MemoryGiB < 1 {
		return errors.New("choose at least 1 vCPU and 1 GiB of memory")
	}
	gctx, cancel := context.WithTimeout(ctx, listTimeout)
	m, err := p.Get(gctx, id)
	cancel()
	if err != nil {
		return err
	}
	if m.VCPU == req.VCPU && m.MemoryGiB == req.MemoryGiB {
		return fmt.Errorf("it already has %d vCPU and %d GiB", req.VCPU, req.MemoryGiB)
	}
	rec, _ := s.boxRecord(id)
	if rec.Pending != "" {
		return errors.New("it's " + rec.Pending + "; resize it once that's done")
	}
	if s.boxBusy(id) > 0 {
		return errors.New("a command is running on it; resize it once that finishes")
	}
	rs := s.resizeSet()
	rs.mu.Lock()
	if rs.ids[id] {
		rs.mu.Unlock()
		return errors.New("it's already being resized")
	}
	rs.ids[id] = true
	rs.mu.Unlock()
	rec.Provider = provider
	rec.ActionError = ""
	rec.Resize = &api.BoxResize{State: api.ResizeCreating, VCPU: req.VCPU, MemoryGiB: req.MemoryGiB, Started: time.Now().Unix()}
	s.saveBox(id, rec)
	go s.resize(p, provider, m, rec.Needs, req)
	return nil
}

// resize runs a resize to its end, keeping the old box's record up to date.
func (s *Server) resize(p cloud.Provider, provider string, old cloud.Machine, needs []api.Need, req api.ResizeBox) {
	defer func() {
		rs := s.resizeSet()
		rs.mu.Lock()
		delete(rs.ids, old.ID)
		rs.mu.Unlock()
		s.forgetMachines()
	}()
	update := func(f func(r *api.BoxResize)) {
		rec, _ := s.boxRecord(old.ID)
		if rec.Resize == nil {
			rec.Resize = &api.BoxResize{VCPU: req.VCPU, MemoryGiB: req.MemoryGiB}
		}
		f(rec.Resize)
		s.saveBox(old.ID, rec)
	}
	newID := ""
	fail := func(msg string) {
		if newID != "" {
			// Nothing moved to it: it goes, so it doesn't cost anything.
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			if err := p.Delete(ctx, newID); err == nil || errors.Is(err, cloud.ErrNotFound) {
				s.forgetBox(newID)
			} else {
				msg += fmt.Sprintf("; deleting the new box %s failed too (%v), so delete it yourself", newID, err)
			}
			cancel()
		}
		update(func(r *api.BoxResize) { r.State, r.Error, r.Step = api.ResizeFailed, msg, "" })
	}

	var repos []string
	if v := old.Labels[cloud.LabelRepos]; v != "" {
		repos = strings.Split(v, ",")
	}
	autoStop := old.AutoStopMinutes
	if autoStop == 0 {
		autoStop = cloud.DefaultAutoStopMinutes
	}
	box, err := s.NewMachine(context.Background(), api.NewMachine{Provider: provider, Repos: repos, Needs: needs,
		VCPU: req.VCPU, MemoryGiB: req.MemoryGiB, AutoStopMinutes: autoStop})
	if err != nil {
		fail("making the new box: " + err.Error())
		return
	}
	newID = box.ID
	newName := box.ID
	if m, err := p.Get(context.Background(), box.ID); err == nil && m.Name != "" {
		newName = m.Name
	}
	update(func(r *api.BoxResize) { r.State, r.NewID, r.NewName = api.ResizeInstalling, newID, newName })

	// Its install runs in the background, as for any new box.
	deadline := time.Now().Add(bootTimeout + installTimeout + time.Minute)
	for {
		rec, _ := s.boxRecord(newID)
		if rec.Phase == api.PhaseReady {
			break
		}
		if rec.Phase == api.PhaseFailed {
			fail("the new box " + newName + " didn't set up: " + rec.Error)
			return
		}
		if time.Now().After(deadline) {
			fail("the new box " + newName + " wasn't ready in time")
			return
		}
		if rec.Step != "" {
			step := rec.Step
			update(func(r *api.BoxResize) { r.Step = step })
		}
		time.Sleep(pollEvery)
	}

	update(func(r *api.BoxResize) { r.State, r.Step = api.ResizeMoving, "" })
	idle := time.Now().Add(resizeIdleWait)
	for s.boxBusy(old.ID) > 0 {
		if time.Now().After(idle) {
			fail("commands kept running on this box, so its works weren't moved")
			return
		}
		time.Sleep(pollEvery)
	}
	ids, err := s.Store.BuildBoxWorks(old.ID)
	if err != nil {
		fail("listing its works: " + err.Error())
		return
	}
	var moved []api.Work
	for _, id := range ids {
		w, err := s.Store.Get(id)
		if err != nil || w.BuildBox == nil {
			continue
		}
		was := *w.BuildBox
		b := was
		b.ID, b.Name = newID, newName
		if _, err := s.SetBuildBox(id, &b); err != nil {
			for _, back := range moved {
				_, _ = s.SetBuildBox(back.ID, back.BuildBox)
			}
			fail(fmt.Sprintf("moving work %s: %v", id, err))
			return
		}
		w.BuildBox = &was
		moved = append(moved, w)
	}

	// The works are on the new box now; the old one goes.
	newID = ""
	update(func(r *api.BoxResize) { r.State = api.ResizeDeleting })
	rec, _ := s.boxRecord(old.ID)
	rec.Pending, rec.PendingSince = api.PendingDeleting, time.Now().Unix()
	s.saveBox(old.ID, rec)
	s.settle(p, old.ID, "delete")
	if rec, ok := s.boxRecord(old.ID); ok && rec.ActionError != "" {
		msg := fmt.Sprintf("the works moved to %s, but deleting this box failed: %s", newName, rec.ActionError)
		update(func(r *api.BoxResize) { r.State, r.Error = api.ResizeFailed, msg })
	}
}

// forgetBox drops Lasagna's record of a box that's gone. It holds
// machineMu so a change already reading the record can't write it back.
func (s *Server) forgetBox(id string) {
	machineMu.Lock()
	_ = os.Remove(s.boxPath(id))
	_ = os.Remove(s.meterPath(id))
	machineMu.Unlock()
	s.forgetMachines()
}

func (s *Server) resizeHandler(w http.ResponseWriter, r *http.Request) {
	var req api.ResizeBox
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	err := s.ResizeBox(r.Context(), r.PathValue("provider"), r.PathValue("id"), req)
	reply(w, http.StatusOK, map[string]bool{"ok": err == nil}, err)
}
