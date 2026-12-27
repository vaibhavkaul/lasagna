package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/nodetls"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// PrimaryIP is this machine's main IPv4 address: the one its default
// route leaves from, else the first non-loopback address of an interface
// that is up.
func PrimaryIP() (string, error) {
	// Connecting a UDP socket sends nothing; it only picks the route.
	if conn, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		ip := conn.LocalAddr().(*net.UDPAddr).IP
		_ = conn.Close()
		if usable(ip) {
			return ip.String(), nil
		}
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && usable(n.IP) {
				return n.IP.String(), nil
			}
		}
	}
	return "", badRequest("this machine has no network address: set web.host in ~/.lasagna/config.yaml")
}

// NetworkAddresses are this machine's IPv4 addresses on interfaces that
// are up, by interface name, Wi-Fi (en0) first: the addresses a phone on
// the same network may reach it on.
func NetworkAddresses() ([]api.WebAddress, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []api.WebAddress
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && usable(n.IP) {
				out = append(out, api.WebAddress{Interface: ifc.Name, Host: n.IP.String()})
			}
		}
	}
	// A VPN address (100.64.0.0/10, the range overlay VPNs hand out)
	// reaches this machine from any network, so it comes first; then Wi-Fi.
	rank := func(a api.WebAddress) int {
		switch {
		case vpnRange.Contains(net.ParseIP(a.Host)):
			return 0
		case a.Interface == "en0":
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out, nil
}

var vpnRange = func() *net.IPNet { _, n, _ := net.ParseCIDR("100.64.0.0/10"); return n }()

func usable(ip net.IP) bool {
	return ip.To4() != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified()
}

// NewHTTPServer is an http.Server for the daemon's listeners, with limits
// on how long a client may take to send a request or keep an idle
// connection. There is no write timeout: the event and terminal streams
// stay open for as long as a UI watches (a websocket drops these
// deadlines once it takes the connection over).
func NewHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		// An attachment is up to 20 MB, over a phone's connection too.
		ReadTimeout: 5 * time.Minute,
		IdleTimeout: 2 * time.Minute,
	}
}

// webHost is the web UI's listener on every interface.
type webHost struct {
	enabled bool
	srv     *http.Server
	// nodeSrv serves the nodes' TLS connections on the same port.
	nodeSrv *http.Server
	addr    string
	err     string
	// retrying is set while a goroutine waits for the port to come free.
	retrying bool
}

// webRetry is how often a daemon whose web UI is on, but couldn't listen
// yet, tries again.
var webRetry = 30 * time.Second

// networkHost is the host a link from another device names: web.host from
// the config when set, else this machine's primary address.
func (s *Server) networkHost() (string, error) {
	cfg, _ := setup.Load(s.StateDir)
	if h := strings.TrimSpace(cfg.Web.Host); h != "" {
		return h, nil
	}
	if s.NetworkIP != nil {
		return s.NetworkIP()
	}
	return PrimaryIP()
}

// mainAddr is the daemon's own listener, for the local link and the
// default port.
func (s *Server) mainAddr() string {
	if s.Addr != "" {
		return s.Addr
	}
	return "127.0.0.1:7433"
}

func (s *Server) link(host string, port string) string {
	return "http://" + net.JoinHostPort(host, port) + "/?token=" + url.QueryEscape(s.Token)
}

// webLinks is what the links in a web status sign a browser in with.
type webLinks int

const (
	// linksToken: the token, in every link, and the addresses' links
	// (a phone's QR code) a one-time login code instead. For callers
	// with the token: the CLI and the Mac app.
	linksToken webLinks = iota
	// linksPlain: nothing; the browser asks for the token. For a browser
	// signed in by its session cookie, which never sees the token.
	linksPlain
)

// WebStatus is what GET /web says to a caller with the token.
func (s *Server) WebStatus() api.WebStatus {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return s.webStatusLocked(linksToken)
}

func (s *Server) webStatusLocked(links webLinks) api.WebStatus {
	h, p, err := net.SplitHostPort(s.mainAddr())
	if err != nil || h == "" || h == "0.0.0.0" || h == "::" {
		h = "127.0.0.1"
	}
	link := s.link
	if links == linksPlain {
		link = plainLink
	}
	st := api.WebStatus{Enabled: s.web.enabled, URLLocal: link(h, p), Error: s.web.err}
	// The listener may be up for joined nodes only; the web UI is served on
	// it only when it is on.
	if s.web.srv != nil && s.web.enabled {
		st.Listening = s.web.addr
		_, port, _ := net.SplitHostPort(s.web.addr)
		if host, err := s.networkHost(); err == nil {
			st.URLNetwork = link(host, port)
		} else if st.Error == "" {
			st.Error = err.Error()
		}
		st.Addresses = s.webAddresses(port, links)
		// A VPN address reaches this machine from any network, so it is the
		// link to share, unless a host is configured.
		if s.config().Web.Host == "" {
			for _, a := range st.Addresses {
				if vpnRange.Contains(net.ParseIP(a.Host)) {
					st.URLNetwork = link(a.Host, port)
					break
				}
			}
		}
	}
	return st
}

// plainLink is the web UI's address, signing nothing in.
func plainLink(host, port string) string {
	return "http://" + net.JoinHostPort(host, port) + "/"
}

// webAddresses are the addresses another device may open the web UI on,
// each with its link: web.host first when set, then the interfaces. With
// linksToken the links share one login code, good once and for a short
// while, so a QR code shown on a screen never holds the token.
func (s *Server) webAddresses(port string, links webLinks) []api.WebAddress {
	var out []api.WebAddress
	seen := map[string]bool{}
	if cfg, _ := setup.Load(s.StateDir); strings.TrimSpace(cfg.Web.Host) != "" {
		h := strings.TrimSpace(cfg.Web.Host)
		out = append(out, api.WebAddress{Interface: "web.host", Host: h})
		seen[h] = true
	}
	list := s.Interfaces
	if list == nil {
		list = NetworkAddresses
	}
	if found, err := list(); err == nil {
		for _, a := range found {
			if !seen[a.Host] {
				seen[a.Host] = true
				out = append(out, a)
			}
		}
	}
	code := ""
	if links == linksToken && len(out) > 0 {
		code = s.LoginCode()
	}
	for i := range out {
		out[i].URL = plainLink(out[i].Host, port)
		if code != "" {
			out[i].URL = "http://" + net.JoinHostPort(out[i].Host, port) + "/login?code=" + code
		}
	}
	return out
}

// SetWeb turns the web UI on or off for other devices, and keeps the choice
// in the config so a restarted daemon does the same. Turning it on fails
// when no port is free.
func (s *Server) SetWeb(on bool) (api.WebStatus, error) {
	s.wmu.Lock()
	var err error
	if on {
		err = s.startWebLocked()
	} else if !s.nodesWant() {
		s.stopWebLocked()
	}
	if err == nil {
		s.web.enabled = on
		s.web.err = ""
		s.saveWebLocked()
	}
	st := s.webStatusLocked(linksToken)
	s.wmu.Unlock()
	return st, err
}

// webStatusFor is the web status for the caller of r: with the token's
// links only for a caller that sent the token.
func (s *Server) webStatusFor(r *http.Request) api.WebStatus {
	links := linksPlain
	if s.hasToken(r) {
		links = linksToken
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return s.webStatusLocked(links)
}

// RestoreWeb starts the network listener when the config says the web UI
// was on, or when other machines have joined this one. When it can't
// listen yet, it keeps trying until it can or neither is wanted.
func (s *Server) RestoreWeb(ctx context.Context) {
	cfg, _ := setup.Load(s.StateDir)
	if !cfg.Web.Enabled && !s.nodesWant() {
		return
	}
	s.wmu.Lock()
	s.web.enabled = cfg.Web.Enabled
	if err := s.startWebLocked(); err != nil {
		s.web.err = err.Error()
		s.web.retrying = true
		go s.retryWeb(ctx)
	}
	s.wmu.Unlock()
}

func (s *Server) retryWeb(ctx context.Context) {
	t := time.NewTicker(webRetry)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.wmu.Lock()
		if !(s.web.enabled || s.nodesWant()) || s.web.srv != nil {
			s.web.retrying = false
			s.wmu.Unlock()
			return
		}
		if err := s.startWebLocked(); err != nil {
			s.web.err = err.Error()
			s.wmu.Unlock()
			continue
		}
		s.web.err = ""
		s.web.retrying = false
		s.wmu.Unlock()
		return
	}
}

// StopWeb closes the network listener without changing the config, for a
// daemon that is shutting down.
func (s *Server) StopWeb() {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.stopWebLocked()
}

func (s *Server) startWebLocked() error {
	if s.web.srv != nil {
		return nil
	}
	cfg, _ := setup.Load(s.StateDir)
	ports := []int{cfg.Web.Port}
	if cfg.Web.Port == 0 {
		// Try the daemon's port and higher neighbors first. Near the TCP
		// limit, fill the remaining attempts with ports below the daemon.
		_, p, _ := net.SplitHostPort(s.mainAddr())
		base, _ := strconv.Atoi(p)
		const attempts = 10
		ports = []int{base}
		for port := base + 1; port <= 65535 && len(ports) < attempts; port++ {
			ports = append(ports, port)
		}
		for port := base - 1; len(ports) < attempts; port-- {
			ports = append(ports, port)
		}
	}
	var ln net.Listener
	var err error
	for _, p := range ports {
		if ln, err = net.Listen("tcp", net.JoinHostPort(s.WebBind, strconv.Itoa(p))); err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("serving the web UI: %w", err)
	}
	// A connection that starts with a TLS handshake is a node's, for the
	// node listener; the rest is plain HTTP, for the web UI.
	plain, tl := nodetls.Split(ln)
	srv := NewHTTPServer(s.networkHandler())
	go func() { _ = srv.Serve(plain) }()
	s.web.srv, s.web.addr = srv, ln.Addr().String()
	s.web.nodeSrv = s.serveNodeTLS(tl)
	return nil
}

// networkHandler is what the network listener serves over plain HTTP: a
// node that joined before node connections were encrypted (with its
// token) always, a refusal for a join without TLS, and everything else
// only while the web UI is on.
func (s *Server) networkHandler() http.Handler {
	all := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/nodes/join":
			plainJoinHandler(w, r)
			return
		case "/nodes/connect":
			s.legacyConnectHandler(w, r)
			return
		}
		s.wmu.Lock()
		on := s.web.enabled
		s.wmu.Unlock()
		if !on {
			http.Error(w, "the web UI is off on this machine (`lasagna web on`)", http.StatusNotFound)
			return
		}
		all.ServeHTTP(w, r)
	})
}

func (s *Server) stopWebLocked() {
	if s.web.srv != nil {
		_ = s.web.srv.Close()
	}
	if s.web.nodeSrv != nil {
		_ = s.web.nodeSrv.Close()
	}
	s.web.srv, s.web.nodeSrv, s.web.addr = nil, nil, ""
}

// saveWebLocked keeps web.enabled in the config. A node without a config
// (not set up, or a test) keeps it in memory only: writing one would make
// the installer think setup had run.
func (s *Server) saveWebLocked() {
	on := s.web.enabled
	_ = s.updateConfig(false, func(cfg *setup.Config) error {
		if cfg.Web.Enabled == on {
			return errNoChange
		}
		cfg.Web.Enabled = on
		return nil
	})
}

func (s *Server) webStatusHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.webStatusFor(r))
}

func (s *Server) setWebHandler(w http.ResponseWriter, r *http.Request) {
	var req api.SetWeb
	if !decode(w, r, &req) {
		return
	}
	// A web UI that couldn't be turned on is still a status: its Error
	// says why.
	_, err := s.SetWeb(req.Enabled)
	st := s.webStatusFor(r)
	if err != nil {
		st.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, st)
}
