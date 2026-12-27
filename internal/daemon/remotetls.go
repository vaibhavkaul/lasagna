package daemon

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/nodetls"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// The node's side of the TLS to its main: its connection, and renewing
// its certificate before it runs out.

// Hooks for tests.
var (
	// nodeCertRenewBefore is how long before its certificate ends a node
	// asks for a new one.
	nodeCertRenewBefore = 10 * 24 * time.Hour
	// nodeCertCheckEvery is how often a connected node looks.
	nodeCertCheckEvery = 6 * time.Hour
)

// stopRetrying is an error retrying can't fix: the node stops until it
// joins again.
type stopRetrying struct{ error }

// dialMain opens the lasting connection to the main: over TLS with this
// node's certificate, or, for a node that joined before node connections
// were encrypted, over plain HTTP with its token alone.
func (s *Server) dialMain(ctx context.Context, r setup.Remote) (*websocket.Conn, error) {
	return s.dialNodeSocket(ctx, r, "")
}

func (s *Server) dialNodeSocket(ctx context.Context, r setup.Remote, stream string) (*websocket.Conn, error) {
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	opts := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + r.Token}}}
	url := "ws://" + r.Main + "/nodes/connect"
	if r.CA != "" {
		cert, err := tls.LoadX509KeyPair(s.nodeCertPath(), s.nodeCertPath())
		if err != nil {
			return nil, stopRetrying{fmt.Errorf("this node's certificate can't be read (%v): run `lasagna join` again with a new invite", err)}
		}
		if time.Now().After(cert.Leaf.NotAfter) {
			return nil, stopRetrying{fmt.Errorf("this node's certificate ran out on %s: run `lasagna join` again with a new invite", cert.Leaf.NotAfter.Format("Jan 2"))}
		}
		opts.HTTPClient = &http.Client{Transport: mainTransport(r.Socket, r.CA, &cert)}
		url = "wss://" + r.Main + "/nodes/connect"
	}
	if stream != "" {
		if r.CA == "" {
			return nil, errNeedTLS
		}
		url = "wss://" + r.Main + "/nodes/tunnel"
		opts.HTTPHeader.Set("X-Lasagna-Stream", stream)
		opts.HTTPClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	c, resp, err := websocket.Dial(dctx, url, opts)
	if err != nil {
		switch {
		case resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden):
			return nil, errRefused
		case resp != nil && resp.StatusCode == http.StatusUpgradeRequired:
			return nil, fmt.Errorf("%s: %w", r.Main, errNeedTLS)
		}
		return nil, explainDial(r.Main, err)
	}
	return c, nil
}

// keepNodeCert renews this node's certificate when it nears its end,
// while the node is connected.
func (s *Server) keepNodeCert(ctx context.Context, r setup.Remote) {
	for {
		if cert, err := tls.LoadX509KeyPair(s.nodeCertPath(), s.nodeCertPath()); err == nil && time.Until(cert.Leaf.NotAfter) < nodeCertRenewBefore {
			if err := s.renewNodeCert(ctx, r, &cert); err != nil && ctx.Err() == nil {
				log.Printf("main %s: renewing this node's certificate: %v", r.Main, err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(nodeCertCheckEvery):
		}
	}
}

// renewNodeCert trades a request for a new key for a certificate, signed
// in with the current one, and keeps both. The connection open now goes
// on; the next one uses them.
func (s *Server) renewNodeCert(ctx context.Context, r setup.Remote, cur *tls.Certificate) error {
	keyPEM, csrPEM, err := nodetls.NewKey()
	if err != nil {
		return err
	}
	body, _ := json.Marshal(api.NodeRenew{CSR: string(csrPEM)})
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+r.Main+"/nodes/renew", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second, Transport: mainTransport(r.Socket, r.CA, cur)}).Do(req)
	if err != nil {
		return explainDial(r.Main, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<12))
		return fmt.Errorf("the main said no: %s", strings.TrimSpace(string(msg)))
	}
	var got api.NodeJoined
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		return err
	}
	if got.Cert == "" {
		return errors.New("the main sent no certificate")
	}
	return nodetls.WriteFile(s.nodeCertPath(), append(keyPEM, got.Cert...))
}
