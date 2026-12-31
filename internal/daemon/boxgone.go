package daemon

import (
	"cmp"
	"context"
	"errors"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

// A box can go away under its works: deleted from Lasagna (Destroy, or the
// old box of a resize), or deleted at the provider. Its works then move back
// to this Mac, so their heavy commands don't keep hitting a dead box.

// boxWorks is every work, completed ones too, whose builds go to the box.
func (s *Server) boxWorks(boxID string) []api.Work {
	all, err := s.Store.List()
	if err != nil {
		return nil
	}
	var out []api.Work
	for _, w := range all {
		if w.BuildBox != nil && w.BuildBox.ID == boxID {
			out = append(out, w)
		}
	}
	return out
}

// detachBox moves every work building on a box back to this Mac (their
// CLAUDE.md is rewritten and their sync sessions end), and returns them.
func (s *Server) detachBox(boxID string) []api.Work {
	works := s.boxWorks(boxID)
	var moved []api.Work
	for _, w := range works {
		if _, err := s.setBuildBox(w.ID, nil); err == nil {
			moved = append(moved, w)
		}
	}
	return moved
}

// boxGone detaches the works of a box found gone at its provider, and
// tells the user about each.
func (s *Server) boxGone(boxID string) []api.Work {
	moved := s.detachBox(boxID)
	for _, w := range moved {
		name := cmp.Or(w.BuildBox.Name, w.BuildBox.ID)
		if s.keepsOffMac(w, s.config()) {
			continue // its next heavy command makes another
		}
		s.notice(api.Notice{Work: w.ID, Title: "Build box gone",
			Body: name + " no longer exists, so " + cmp.Or(w.Summary, w.ID) + " builds on this Mac now"})
	}
	return moved
}

// isGone says a provider's answer means the box no longer exists.
func isGone(m cloud.Machine, err error) bool {
	return errors.Is(err, cloud.ErrNotFound) || (err == nil && m.State == cloud.Gone)
}

// checkGoneBoxes asks the provider about every box a work builds on, and
// detaches the works of any box it no longer has. A provider that can't
// answer is left alone: only a clear "not found" moves works.
func (s *Server) checkGoneBoxes(ctx context.Context) {
	all, err := s.Store.List()
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, w := range all {
		b := w.BuildBox
		if b == nil || b.ID == "" || seen[b.ID] {
			continue
		}
		seen[b.ID] = true
		if s.resizing(b.ID) {
			continue
		}
		p := s.provider(b.Provider)
		if p == nil {
			continue
		}
		gctx, cancel := context.WithTimeout(ctx, listTimeout)
		m, err := p.Get(gctx, b.ID)
		cancel()
		if isGone(m, err) {
			s.boxGone(b.ID)
		}
	}
}
