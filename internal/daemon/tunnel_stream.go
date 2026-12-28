package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

type tunnelOpen struct {
	Target previewRPC `json:"target"`
	Nonce  string     `json:"nonce"`
}

type tunnelStream struct {
	node   *nodeConn
	ctx    context.Context
	client net.Conn
	done   chan struct{}
}

// Ask the joined machine to dial back over the same pinned node transport.
// Each stream has independent backpressure; a large download can't fill the
// chat/control connection. Only the accepted Mac socket can receive data.
func (s *Server) forwardSocket(ctx context.Context, n *nodeConn, target previewRPC, c net.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := &tunnelStream{node: n, ctx: ctx, client: c, done: make(chan struct{})}
	nonce := randomHex(24)
	s.tunnelStreams.Store(nonce, stream)
	defer s.tunnelStreams.Delete(nonce)
	open, finish := context.WithTimeout(ctx, 20*time.Second)
	_, err := n.call(open, "tunnel.open", tunnelOpen{target, nonce})
	finish()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
	case <-stream.done:
	}
	return nil
}

// Only on the node TLS listener. A node cannot choose a Mac destination or
// attach to another node's outstanding connection, even after a reconnect.
func (s *Server) tunnelHandler(w http.ResponseWriter, r *http.Request) {
	node, ok := s.certNode(w, r)
	if !ok {
		return
	}
	nonce := r.Header.Get("X-Lasagna-Stream")
	v, ok := s.tunnelStreams.Load(nonce)
	if !ok {
		http.NotFound(w, r)
		return
	}
	st := v.(*tunnelStream)
	h := s.hub()
	h.mu.Lock()
	current := h.conns[node.ID]
	h.mu.Unlock()
	if current != st.node || st.ctx.Err() != nil || !s.tunnelStreams.CompareAndDelete(nonce, v) {
		http.NotFound(w, r)
		return
	}
	defer close(st.done)
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	relayTunnel(st.ctx, st.client, ws)
}

func (s *Server) connectTunnel(ctx context.Context, r setup.Remote, raw json.RawMessage) error {
	var req tunnelOpen
	if err := json.Unmarshal(raw, &req); err != nil {
		return err
	}
	if len(req.Nonce) != 48 || r.CA == "" || req.Target.Method != "" || req.Target.Target != "" {
		return errPreviewGone
	}
	session := s.activePreviewSession(req.Target.Work)
	if session == "" {
		return errPreviewGone
	}
	socket, err := s.dialWorkPreview(ctx, req.Target)
	if err != nil {
		return err
	}
	ws, err := s.dialNodeSocket(ctx, r, req.Nonce)
	if err != nil {
		socket.Close()
		return err
	}
	go func() {
		ctx, cancel := s.watchPreviewSession(ctx, req.Target.Work, session)
		defer cancel()
		relayTunnel(ctx, socket, ws)
	}()
	return nil
}

// An empty binary frame is a TCP FIN in that direction. The other direction
// stays open so a half-closed client can still receive the entire response.
func relayTunnel(parent context.Context, socket net.Conn, ws *websocket.Conn) {
	const chunk = 64 << 10
	ws.SetReadLimit(chunk)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer socket.Close()
	defer ws.CloseNow()
	done := make(chan error, 2)
	go func() {
		buf := make([]byte, chunk)
		for {
			n, err := socket.Read(buf)
			if n > 0 {
				if e := ws.Write(ctx, websocket.MessageBinary, buf[:n]); e != nil {
					done <- e
					return
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = ws.Write(ctx, websocket.MessageBinary, nil)
				}
				done <- err
				return
			}
		}
	}()
	go func() {
		for {
			kind, data, err := ws.Read(ctx)
			if err != nil || kind != websocket.MessageBinary {
				done <- io.ErrUnexpectedEOF
				return
			}
			if len(data) == 0 {
				if err := socket.(*net.TCPConn).CloseWrite(); err != nil {
					done <- err
					return
				}
				done <- nil
				// Keep detecting a lost peer even after its TCP half-close.
				_, _, _ = ws.Read(ctx)
				cancel()
				return
			}
			if _, err = socket.Write(data); err != nil {
				done <- err
				return
			}
		}
	}()
	for range 2 {
		select {
		case <-ctx.Done():
			return
		case err := <-done:
			if err != nil {
				return
			}
		}
	}
}
