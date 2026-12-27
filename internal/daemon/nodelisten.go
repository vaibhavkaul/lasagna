package daemon

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/nodetls"
)

// The node listener: where nodes join and connect, and nothing else. It
// speaks TLS 1.3 with a server certificate from this machine's node
// certificate authority, and every connection but a join must present a
// node's client certificate from the same authority. Cloud machines reach
// it through their tunnel or relay, which end at a unix socket in this
// daemon's state dir (NodeSocket); machines on the network reach it on
// the network listener, which hands it every connection that starts with
// a TLS handshake. The daemon's own HTTP surface is never reachable from a
// node.

// nodeConnLimit bounds the connections open at once on each node
// listener; a node keeps one.
const nodeConnLimit = 64

// serverCertRenew is how long before its end the server certificate is
// made again.
const serverCertRenew = 14 * 24 * time.Hour

type nodeTLSState struct {
	mu   sync.Mutex
	ca   *nodetls.CA
	cert *tls.Certificate
	// sock is the unix socket's servers, while it listens.
	sock []*http.Server
}

var nodeTLSStates sync.Map // *Server -> *nodeTLSState

func (s *Server) nodeTLSState() *nodeTLSState {
	v, _ := nodeTLSStates.LoadOrStore(s, &nodeTLSState{})
	return v.(*nodeTLSState)
}

// nodeCA is this machine's node certificate authority, made on first need
// in <state>/node-ca.
func (s *Server) nodeCA() (*nodetls.CA, error) {
	st := s.nodeTLSState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.ca == nil {
		ca, err := nodetls.LoadOrCreateCA(filepath.Join(s.StateDir, "node-ca"))
		if err != nil {
			return nil, err
		}
		st.ca = ca
	}
	return st.ca, nil
}

// nodeServerCert is the node listener's certificate, made in memory and
// again before it ends.
func (s *Server) nodeServerCert() (*tls.Certificate, error) {
	ca, err := s.nodeCA()
	if err != nil {
		return nil, err
	}
	st := s.nodeTLSState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.cert == nil || time.Until(st.cert.Leaf.NotAfter) < serverCertRenew {
		c, err := ca.ServerCert()
		if err != nil {
			return nil, err
		}
		st.cert = &c
	}
	return st.cert, nil
}

// nodeTLSConfig is the node listener's TLS; the authority is read (or
// made) at the first handshake.
func (s *Server) nodeTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			ca, err := s.nodeCA()
			if err != nil {
				return nil, err
			}
			return nodetls.ServerConfig(ca, s.nodeServerCert), nil
		},
	}
}

// nodePin is the pin a node checks this machine's certificate against.
func (s *Server) nodePin() (string, error) {
	ca, err := s.nodeCA()
	if err != nil {
		return "", fmt.Errorf("making the node certificate authority: %w", err)
	}
	return ca.Fingerprint(), nil
}

// NodeSocketPath is the unix socket cloud machines' tunnels and relays
// end at.
func (s *Server) NodeSocketPath() string {
	if s.NodeSocket != "" {
		return s.NodeSocket
	}
	return filepath.Join(s.StateDir, "nodes.sock")
}

// ListenNodes serves the node listener on NodeSocketPath (readable by this
// user only), for cloud machines' tunnels and relays.
func (s *Server) ListenNodes() error {
	path := s.NodeSocketPath()
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return fmt.Errorf("the node socket: %w", err)
	}
	_ = os.Chmod(path, 0o600)
	plain, tl := nodetls.Split(nodetls.Limit(ln, nodeConnLimit))
	tsrv := NewHTTPServer(s.nodeHandler())
	psrv := NewHTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A machine whose Lasagna is from before TLS: the Mac updates it
		// on the machine's next Connect.
		http.Error(w, errNeedTLS.Error(), http.StatusUpgradeRequired)
	}))
	go func() { _ = tsrv.Serve(tls.NewListener(tl, s.nodeTLSConfig())) }()
	go func() { _ = psrv.Serve(plain) }()
	st := s.nodeTLSState()
	st.mu.Lock()
	st.sock = []*http.Server{tsrv, psrv}
	st.mu.Unlock()
	return nil
}

// StopNodes closes the node socket.
func (s *Server) StopNodes() {
	st := s.nodeTLSState()
	st.mu.Lock()
	srvs := st.sock
	st.sock = nil
	st.mu.Unlock()
	for _, srv := range srvs {
		_ = srv.Close()
	}
}

// nodeHandler is what the node listener serves over TLS.
func (s *Server) nodeHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /nodes/join", s.joinHandler)
	mux.HandleFunc("GET /nodes/connect", s.connectHandler)
	mux.HandleFunc("GET /nodes/tunnel", s.tunnelHandler)
	mux.HandleFunc("POST /nodes/renew", s.renewHandler)
	return mux
}

// serveNodeTLS serves the node listener's TLS on ln (the network
// listener's TLS connections).
func (s *Server) serveNodeTLS(ln net.Listener) *http.Server {
	srv := NewHTTPServer(s.nodeHandler())
	go func() { _ = srv.Serve(tls.NewListener(nodetls.Limit(ln, nodeConnLimit), s.nodeTLSConfig())) }()
	return srv
}

// errNeedTLS is the answer to a machine joining or connecting without TLS
// whose Lasagna is too old for it.
var errNeedTLS = errors.New("this main machine's Lasagna connects its nodes over TLS: update Lasagna on this machine (`lasagna update`), then run the join command again")

// plainJoinHandler is POST /nodes/join over plain HTTP: refused, saying
// why, so an older node's `lasagna join` prints it.
func plainJoinHandler(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, errNeedTLS.Error(), http.StatusUpgradeRequired)
}

// bearer is the request's node token.
func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// certNode is the node a TLS request comes from: its client certificate
// (a current one, of a node not forgotten) and its token must both name
// it.
func (s *Server) certNode(w http.ResponseWriter, r *http.Request) (api.Node, bool) {
	id, serial, ok := nodetls.Peer(r.TLS)
	if !ok {
		http.Error(w, "this needs the node's certificate", http.StatusUnauthorized)
		return api.Node{}, false
	}
	n, err := s.Store.NodeByCert(id, serial)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return api.Node{}, false
	}
	// The token too: a copied certificate alone isn't enough.
	if t, err := s.Store.NodeByToken(hashToken(bearer(r))); err != nil || t.ID != n.ID {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return api.Node{}, false
	}
	return n, true
}

// renewHandler is POST /nodes/renew: a node trades a request for a new
// key for a certificate, signed in with its current one.
func (s *Server) renewHandler(w http.ResponseWriter, r *http.Request) {
	n, ok := s.certNode(w, r)
	if !ok {
		return
	}
	var req api.NodeRenew
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ca, err := s.nodeCA()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	cert, serial, err := ca.SignNode([]byte(req.CSR), n.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Store.RenewNodeCert(n.ID, serial); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, api.NodeJoined{NodeID: n.ID, Cert: string(cert)})
}

// legacyConnectHandler is GET /nodes/connect over plain HTTP on the
// network listener: only for a node that joined before node connections
// were encrypted, signed in with its token, until it joins again.
func (s *Server) legacyConnectHandler(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.NodeByToken(hashToken(bearer(r)))
	if bearer(r) == "" || err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !n.Legacy {
		// Its token travels inside TLS; one seen in the clear is refused.
		http.Error(w, "this node connects over TLS", http.StatusUpgradeRequired)
		return
	}
	log.Printf("node %s: connected over plain HTTP: it joined before node connections were encrypted; run `lasagna node invite --name %s` here and the join command there", n.Name, n.Name)
	s.serveNodeConn(w, r, n)
}

// legacyWarning is a legacy node's warning in the node list.
const legacyWarning = "connects without encryption: it joined before Lasagna encrypted node connections; join it again (`lasagna node invite --name %s`)"
