package daemon

import (
	"errors"
	"net/http"

	"github.com/vaibhavkaul/lasagna/internal/store"
)

// The same lock protects new sends, cancellation and the final readiness
// check. A cancellation can never report success after a paste has started.
func (s *Server) nativeOutboxHandler(w http.ResponseWriter, r *http.Request) {
	work, id := r.PathValue("id"), r.PathValue("message")
	s.changing.Lock()
	defer s.changing.Unlock()
	if r.Method == http.MethodDelete {
		if err := s.Store.ResolveNative(work, id, "cancelled", ""); err != nil && !errors.Is(err, store.ErrNotFound) {
			reply(w, 0, nil, err)
			return
		}
	}
	st, err := s.Store.NativeMessageStatus(work, id)
	w.Header().Set("Cache-Control", "no-store")
	reply(w, http.StatusOK, st, err)
}

func (s *Server) drainNativeOutbox() {
	if !s.changing.TryLock() {
		return
	}
	defer s.changing.Unlock()
	heads, err := s.Store.NativeHeads()
	if err != nil {
		return
	}
	for _, m := range heads {
		w, err := s.Store.Get(m.Work)
		if err != nil {
			continue
		}
		if !m.Current || w.AgentSessionID != m.Session || !hasNativeChat(w.Agent) {
			_ = s.Store.ResolveNative(m.Work, m.ID, "failed", "The conversation changed. This message was not sent.")
			continue
		}
		pane, err := s.agentPane(w)
		if err != nil {
			continue
		}
		if pane != m.Pane {
			_ = s.Store.ResolveNative(m.Work, m.ID, "failed", "The agent pane changed. This message was not sent.")
			continue
		}
		if !s.messageReady(pane, w.Agent) {
			continue
		}
		// Persist uncertainty *before* pasting. A crash between paste and
		// acknowledgement must not cause the next daemon to submit twice.
		if err := s.Store.ResolveNative(m.Work, m.ID, "failed", "Delivery unconfirmed. Check Terminal before sending again."); err != nil {
			continue
		}
		if err := s.submitNative(pane, m.Text); err == nil {
			_ = s.Store.MarkNativeSent(m.Work, m.ID)
		}
	}
}
