package daemon_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// webServer is a daemon with only what the web routes need, on a set-up
// node (it has a config). Its network listener binds the loopback address,
// and ip is the address it finds for itself.
func webServer(t *testing.T, dir string, ip func() (string, error)) (*daemon.Server, *client.Client) {
	t.Helper()
	srv := &daemon.Server{Token: "test-token", StateDir: dir, WebBind: "127.0.0.1", NetworkIP: ip}
	hs := httptest.NewServer(srv.Handler())
	srv.Addr = strings.TrimPrefix(hs.URL, "http://")
	t.Cleanup(func() { srv.StopWeb(); hs.Close() })
	return srv, &client.Client{Base: hs.URL, Token: "test-token"}
}

func setUpNode(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := setup.Save(dir, setup.Config{Workdir: dir}); err != nil {
		t.Fatal(err)
	}
	return dir
}

var loopback = func() (string, error) { return "192.168.1.20", nil }

// The link `lasagna web` prints signs a browser in and leaves the address
// without the token.
func TestWebTokenLink(t *testing.T) {
	_, c := webServer(t, t.TempDir(), loopback)
	resp := req(t, c, "GET", "/?token=test-token&work=w-1", "", false, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/?work=w-1" {
		t.Fatalf("token link: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	cookie := sessionCookie(t, resp)
	// A browser never gets the token back in a link.
	resp = req(t, c, "GET", "/web", "", false, cookie)
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusOK || strings.Contains(string(body), "test-token") {
		t.Fatalf("web status with the cookie: %d %s", resp.StatusCode, body)
	}
	if resp := req(t, c, "GET", "/login?token=test-token", "", false, nil); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("token on /login: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp = req(t, c, "GET", "/?token=wrong", "", false, nil)
	if resp.Header.Get("Location") != "/login?login=bad" || len(resp.Cookies()) != 0 {
		t.Fatalf("a wrong token: %d to %q, cookies %v", resp.StatusCode, resp.Header.Get("Location"), resp.Cookies())
	}
}

// Turning the web UI on serves it to other devices at this machine's
// address, remembers that in the config for the next start, and turning it
// off stops it.
func TestWebOnNetwork(t *testing.T) {
	dir := setUpNode(t)
	srv, c := webServer(t, dir, loopback)
	srv.Interfaces = func() ([]api.WebAddress, error) {
		return []api.WebAddress{{Interface: "en0", Host: "192.0.2.10"}, {Interface: "en7", Host: "192.0.2.77"}}, nil
	}
	st, err := c.SetWeb(true)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || st.Listening == "" {
		t.Fatalf("on: %+v", st)
	}
	_, port, _ := net.SplitHostPort(st.Listening)
	if want := "http://192.168.1.20:" + port + "/?token=test-token"; st.URLNetwork != want {
		t.Fatalf("network link %q, want %q", st.URLNetwork, want)
	}
	if want := c.Base + "/?token=test-token"; st.URLLocal != want {
		t.Fatalf("local link %q, want %q", st.URLLocal, want)
	}
	// Each address a phone may use, with its own link: a login code that
	// signs one browser in, once, never the token.
	prefix := "http://192.0.2.77:" + port + "/login?code="
	if len(st.Addresses) != 2 || st.Addresses[0].Interface != "en0" || !strings.HasPrefix(st.Addresses[1].URL, prefix) {
		t.Fatalf("addresses: %+v", st.Addresses)
	}
	code := strings.TrimPrefix(st.Addresses[1].URL, prefix)
	sessionCookie(t, req(t, c, "GET", "/login?code="+code, "", false, nil))
	if got := req(t, c, "GET", "/login?code="+code, "", false, nil).Header.Get("Location"); got != "/?login=expired" {
		t.Fatalf("the phone's code signed in twice: %q", got)
	}
	// The daemon's own port is taken by its local listener, so the next
	// one is used.
	if st.Listening == srv.Addr {
		t.Fatalf("served on the daemon's own listener %s", st.Listening)
	}
	onNetwork := &client.Client{Base: "http://" + st.Listening, Token: "test-token"}
	if got, err := onNetwork.WebStatus(); err != nil || got.Listening != st.Listening {
		t.Fatalf("the API over the network listener: %+v %v", got, err)
	}
	resp, err := http.Get("http://" + st.Listening + "/works")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the network listener without a token: %d, want 401", resp.StatusCode)
	}
	if cfg, _ := setup.Load(dir); !cfg.Web.Enabled {
		t.Fatalf("config after on: %+v", cfg.Web)
	}

	// A restarted daemon serves it again.
	srv.StopWeb()
	again, c2 := webServer(t, dir, loopback)
	again.RestoreWeb(t.Context())
	if st, _ := c2.WebStatus(); st.Listening == "" {
		t.Fatalf("not restored: %+v", st)
	}

	st, err = c2.SetWeb(false)
	if err != nil || st.Enabled || st.Listening != "" || st.URLNetwork != "" || len(st.Addresses) != 0 {
		t.Fatalf("off: %+v %v", st, err)
	}
	if _, err := onNetwork.WebStatus(); err == nil {
		t.Fatal("the network listener still answers after off")
	}
	if cfg, _ := setup.Load(dir); cfg.Web.Enabled {
		t.Fatalf("config after off: %+v", cfg.Web)
	}
}

// web.host in the config names the link's host, and a node invite's,
// instead of the address this machine finds for itself.
func TestWebHostFromConfig(t *testing.T) {
	dir := setUpNode(t)
	cfg, _ := setup.Load(dir)
	cfg.Web.Host = "mac.example.lan"
	if err := setup.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	srv, c := webServer(t, dir, loopback)
	srv.Interfaces = func() ([]api.WebAddress, error) {
		return []api.WebAddress{{Interface: "en0", Host: "192.0.2.10"}, {Interface: "en7", Host: "192.0.2.77"}}, nil
	}
	st, err := c.SetWeb(true)
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(st.Listening)
	if want := "http://mac.example.lan:" + port + "/?token=test-token"; st.URLNetwork != want {
		t.Fatalf("network link %q, want %q", st.URLNetwork, want)
	}
	inv, err := srv.Invite("")
	if err != nil || inv.Main != "mac.example.lan:"+port || inv.Warning != "" {
		t.Fatalf("invite %+v %v", inv, err)
	}
}

// An ephemeral port assigned to the daemon can be the last TCP port.
func TestWebAutoPortAtUpperLimit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:65535")
	if err != nil {
		t.Skipf("could not reserve the last port: %v", err)
	}
	defer ln.Close()
	srv, c := webServer(t, setUpNode(t), loopback)
	srv.Addr = ln.Addr().String()
	st, err := c.SetWeb(true)
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(st.Listening)
	if err != nil || port == "65535" {
		t.Fatalf("expected a fallback listener, got %q", st.Listening)
	}
}

// When the port is taken, turning it on fails and says why; nothing changes.
func TestWebOnPortTaken(t *testing.T) {
	dir := setUpNode(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	cfg, _ := setup.Load(dir)
	cfg.Web.Port, _ = strconv.Atoi(port)
	if err := setup.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	_, c := webServer(t, dir, loopback)
	st, err := c.SetWeb(true)
	if err == nil || !strings.Contains(err.Error(), "serving the web UI") {
		t.Fatalf("err %v", err)
	}
	if st.Enabled || st.Listening != "" || st.URLLocal == "" {
		t.Fatalf("status: %+v", st)
	}
	if cfg, _ := setup.Load(dir); cfg.Web.Enabled {
		t.Fatal("a failed on was saved")
	}
}
