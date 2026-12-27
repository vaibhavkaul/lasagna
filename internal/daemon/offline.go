package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// Never turn a failed online send into an offline retry. Only hold text
// before any network attempt and with a positively identified launch.
func (s *Server) offlineRequest(rw http.ResponseWriter, r *http.Request, n api.Node, on bool) bool {
	id := r.PathValue("id")
	if receipt := r.PathValue("message"); strings.HasPrefix(receipt, "held-") {
		if r.Method == http.MethodDelete {
			if err := s.Store.CancelOffline(id, receipt); err != nil && !errors.Is(err, store.ErrNotFound) {
				reply(rw, 0, nil, err)
				return true
			}
		}
		st, err := s.Store.OfflineStatus(id, receipt)
		if errors.Is(err, store.ErrNotFound) {
			return false
		} // Now owned by the node.
		if st.State == "sending" {
			if r.Method == http.MethodDelete {
				reply(rw, 0, nil, conflict("Delivery is in progress. Check the message before cancelling."))
				return true
			}
			st.State = "queued"
		}
		rw.Header().Set("Cache-Control", "no-store")
		reply(rw, http.StatusOK, st, err)
		return true
	}
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/send") {
		return false
	}
	if on {
		ms, err := s.Store.OfflineMessages(id)
		if err != nil {
			reply(rw, 0, nil, err)
			return true
		}
		if len(ms) == 0 {
			return false
		}
	}
	w, ok := s.cachedNative(n.ID, id)
	if !ok {
		return false
	}
	var req Send
	if !decode(rw, r, &req) {
		return true
	}
	if !req.NativeChat || !req.Enter || !req.QueueIfBusy || req.AgentSessionID == nil || *req.AgentSessionID != w.AgentSessionID || !holdable(req.Text) {
		if !on {
			http.Error(rw, n.Name+" is offline", http.StatusServiceUnavailable)
		} else {
			reply(rw, 0, nil, conflict("Wait for queued messages to finish before continuing."))
		}
		return true
	}
	receipt := "held-" + randomHex(16)
	if err := s.Store.HoldOffline(n.ID, w, receipt, req.Text); err != nil {
		reply(rw, 0, nil, err)
		return true
	}
	writeJSON(rw, http.StatusAccepted, map[string]string{"queued": receipt})
	return true
}

func holdable(text string) bool {
	trimmed := strings.TrimSpace(text)
	return trimmed != "" && !strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "$") && !hasInputControl(text)
}

func (s *Server) cachedNative(node, id string) (api.Work, bool) {
	nodeWorksMu.Lock()
	defer nodeWorksMu.Unlock()
	if cur := s.nodeWorksLocked()[node]; cur != nil {
		for _, w := range cur.works {
			if w.ID == id && w.Status == api.StatusRunning && w.NativeChat && hasNativeChat(w.Agent) && w.AgentSessionID != "" && w.OfflineQueueKey != "" {
				return w, true
			}
		}
	}
	return api.Work{}, false
}

func (s *Server) heldMessages(n api.Node, id string) ([]api.QueuedMessage, error) {
	w, ok := s.cachedNative(n.ID, id)
	if !ok {
		return nil, nil
	}
	held, err := s.Store.OfflineMessages(id)
	var out []api.QueuedMessage
	for _, m := range held {
		if m.Node == n.ID && m.Session == w.AgentSessionID && m.Launch == w.OfflineQueueKey {
			out = append(out, m.QueuedMessage)
		}
	}
	return out, err
}
func (s *Server) heldHandler(rw http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name, _ := splitRemote(id)
	n, _, err := s.nodeNamed(name)
	if err != nil {
		reply(rw, 0, nil, err)
		return
	}
	ms, err := s.heldMessages(n, id)
	rw.Header().Set("Cache-Control", "no-store")
	reply(rw, http.StatusOK, api.ChatPage{Outbox: ms}, err)
}

func (s *Server) appendHeld(n api.Node, path string, raw []byte) []byte {
	local := strings.TrimSuffix(strings.TrimPrefix(path, "/works/"), "/chat")
	held, err := s.heldMessages(n, RemoteID(n.Name, local))
	if err != nil || len(held) == 0 {
		return raw
	}
	var p api.ChatPage
	if json.Unmarshal(raw, &p) != nil {
		return raw
	}
	seen := map[string]bool{}
	for _, m := range p.Outbox {
		seen[m.ID] = true
	}
	for _, m := range held {
		if !seen[m.ID] {
			p.Outbox = append(p.Outbox, m)
		}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return raw
	}
	return b
}

// The receiver always inserts into its outbox, never directly into tmux.
// A lost acknowledgement therefore cannot duplicate a terminal submission.
type offlineTransfer struct{ Session, Launch, Agent, Text string }

func (s *Server) receiveHeld(rw http.ResponseWriter, r *http.Request) {
	var req offlineTransfer
	if !decode(rw, r, &req) {
		return
	}
	id, receipt := r.PathValue("id"), r.PathValue("message")
	if !strings.HasPrefix(receipt, "held-") || len(receipt) != 37 || !holdable(req.Text) {
		reply(rw, 0, nil, badRequest("Invalid queued message."))
		return
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	if _, err := s.Store.NativeMessageStatus(id, receipt); err == nil {
		rw.WriteHeader(http.StatusNoContent)
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		reply(rw, 0, nil, err)
		return
	}
	w, err := s.Store.Get(id)
	if err != nil || req.Launch == "" || req.Launch != w.OfflineQueueKey || req.Session != w.AgentSessionID || req.Agent != w.Agent || !hasNativeChat(w.Agent) || w.Status != api.StatusRunning {
		reply(rw, 0, nil, conflict("The conversation changed before reconnecting."))
		return
	}
	pane, err := s.agentPane(w)
	if err != nil || !strings.HasPrefix(pane, "%") {
		reply(rw, 0, nil, conflict("The original agent pane is unavailable."))
		return
	}
	reply(rw, http.StatusNoContent, nil, s.Store.QueueNative(w, receipt, pane, req.Text))
}

func (s *Server) forwardHeld(ctx context.Context) {
	heads, err := s.Store.OfflineMessages("")
	if err != nil {
		return
	}
	for _, m := range heads {
		if ctx.Err() != nil {
			return
		}
		// The remote receipt retention window is 24 hours. Bound replay well
		// inside that window, including after a restart with an uncertain ack.
		if time.Since(time.Unix(m.Created, 0)) > 12*time.Hour {
			_ = s.Store.FinishOffline(m.ID, "Offline queue expired. Check Chat before sending again.")
			continue
		}
		name, local := splitRemote(m.Work)
		n, on, err := s.nodeNamed(name)
		if err != nil || !on || n.ID != m.Node {
			continue
		}
		if m.State == "queued" && s.Store.ClaimOffline(m.ID) != nil {
			continue
		}
		body, _ := json.Marshal(offlineTransfer{m.Session, m.Launch, m.Agent, m.Text})
		deadline, cancel := context.WithTimeout(ctx, 8*time.Second)
		res, err := s.callHTTP(deadline, n, api.NodeHTTP{Method: http.MethodPost, Path: "/works/" + local + "/outbox/" + m.ID, ContentType: "application/json", Body: body})
		cancel()
		if err != nil {
			continue
		}
		if res.Status == http.StatusNoContent {
			_ = s.Store.FinishOffline(m.ID, "")
		} else if res.Status >= 400 && res.Status < 500 {
			_ = s.Store.FinishOffline(m.ID, "The remote session changed or cannot accept this message. Review Chat before sending again.")
		}
	}
}
