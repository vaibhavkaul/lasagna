package daemon_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/helpers"
)

// fakeBrigadeReleases serves brigade's releases as GitHub's API lists
// them, or fails while fail is set. It returns how many times it was asked.
func fakeBrigadeReleases(t *testing.T, fail *atomic.Bool) *atomic.Int32 {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		if fail != nil && fail.Load() {
			http.Error(w, "rate limited", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`[
			{"tag_name":"v0.21.0-beta.1","prerelease":true,"body":"- Try a new thing"},
			{"tag_name":"v0.20.0","body":"- Split the orchestrate skill out","html_url":"https://example.test/v0.20.0"},
			{"tag_name":"v0.19.1","body":"- Move astra to a newer model"},
			{"tag_name":"v0.19.0","body":"- Read quotas sooner"},
			{"tag_name":"v0.18.0","body":"- Route by subagent"}]`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("LASAGNA_BRIGADE_RELEASES_API", srv.URL)
	return &asked
}

// fakeBrigade is a brigade at path whose version and roster change when
// an update runs, with every update command it was asked to run.
type fakeBrigade struct {
	mu      sync.Mutex
	path    string
	shim    string
	version string
	ran     []string
}

func (b *fakeBrigade) finder() helpers.Finder {
	return helpers.Finder{
		Home: "/Users/pat",
		LookPath: func(name string) (string, error) {
			switch name {
			case "brigade":
				return b.path, nil
			case "mise":
				return "/fake/bin/mise", nil
			}
			return "", errors.New("not found")
		},
		Executable: func(p string) bool { return p != "" && p == b.shim },
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(args) > 0 && args[0] == "--version" {
				return []byte("brigade " + b.version + "\n"), nil
			}
			model := "gpt-6.2-astra"
			if b.version == "0.20.0" {
				model = "gpt-6.3-astra"
			}
			return []byte(`{"agents":[{"name":"astra","free":true,"routes":[{"harness":"claude","model":"` + model + `"}]}]}`), nil
		},
		Exec: func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.ran = append(b.ran, dir+": "+name+" "+strings.Join(args, " "))
			if b.path == "" {
				b.path = b.shim
			}
			b.version = "0.20.0"
			return []byte("mise brigade@0.20.0 installed\n"), nil
		},
	}
}

func TestBrigadeInstall(t *testing.T) {
	b := &fakeBrigade{shim: "/fake/mise/shims/brigade"}
	defer daemon.UseHelperFinder(b.finder)()
	srv := nodeDaemon(t, t.TempDir(), "", nil)
	post := func() api.HelperUpdate {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://localhost/helpers/brigade/install", strings.NewReader(`{"command":"unexpected"}`))
		req.Header.Set("Authorization", "Bearer test-token")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		var res api.HelperUpdate
		if err := json.Unmarshal(w.Body.Bytes(), &res); w.Code != http.StatusOK || err != nil {
			t.Fatalf("install response %d, %s (%v)", w.Code, w.Body.String(), err)
		}
		return res
	}
	res := post()
	if !res.Ran || res.Error != "" || res.Version != "0.20.0" || !brigadeTool(t, res.Helpers).Installed || len(res.Helpers.Roster) != 1 {
		t.Fatalf("install %+v", res)
	}
	if again := post(); again.Ran || again.Error != "" || again.Version != res.Version {
		t.Fatalf("repeat install %+v", again)
	}
	if strings.Join(b.ran, "\n") != "/Users/pat: /fake/bin/mise use -g github:sddamico/brigade@latest" {
		t.Fatalf("ran %q", b.ran)
	}
}

func TestBrigadeInstallMissingHome(t *testing.T) {
	b := &fakeBrigade{}
	defer daemon.UseHelperFinder(func() helpers.Finder {
		f := b.finder()
		f.Home = ""
		f.LookPath = func(string) (string, error) { return "", errors.New("not found") }
		return f
	})()
	srv := nodeDaemon(t, t.TempDir(), "", nil)
	res := srv.InstallBrigade(context.Background())
	if res.Ran || !strings.Contains(res.Error, "home directory") || len(b.ran) != 0 {
		t.Fatalf("install %+v, ran %q", res, b.ran)
	}
}

func brigadeTool(t *testing.T, h api.Helpers) api.HelperTool {
	t.Helper()
	for _, tl := range h.Tools {
		if tl.Name == "brigade" {
			return tl
		}
	}
	t.Fatalf("no brigade in %+v", h.Tools)
	return api.HelperTool{}
}

// brigade's newest release is looked up at most once a day, comes with the
// notes of every release since the installed one, and a failed look keeps
// the last answer.
func TestBrigadeLatest(t *testing.T) {
	var fail atomic.Bool
	asked := fakeBrigadeReleases(t, &fail)
	b := &fakeBrigade{path: "/Users/pat/.local/share/mise/shims/brigade", version: "0.18.0"}
	defer daemon.UseHelperFinder(b.finder)()
	srv := nodeDaemon(t, t.TempDir(), "", nil)

	srv.CheckBrigadeIfDue()
	srv.CheckBrigadeIfDue()
	if asked.Load() != 1 {
		t.Fatalf("asked GitHub %d times, want once a day", asked.Load())
	}
	l := brigadeTool(t, srv.HelpersStatus()).Latest
	if l == nil || l.Version != "0.20.0" || !l.Newer || len(l.Notes) != 3 || l.Notes[0].Version != "0.20.0" ||
		l.Notes[2].Body != "- Read quotas sooner" || l.Method != "mise" || !l.Auto ||
		l.Command != "mise use -g github:sddamico/brigade@0.20.0" {
		t.Fatalf("latest %+v", l)
	}

	fail.Store(true)
	if err := srv.CheckBrigade(); err == nil {
		t.Fatal("a failed look said nothing")
	}
	if l := brigadeTool(t, srv.HelpersStatus()).Latest; l == nil || l.Version != "0.20.0" {
		t.Fatalf("after a failed look, latest %+v", l)
	}
}

// Updating a mise install runs mise use for the newest release, in the
// home folder, and the roster read after it has the new release's models.
func TestBrigadeUpdateWithMise(t *testing.T) {
	fakeBrigadeReleases(t, nil)
	b := &fakeBrigade{path: "/Users/pat/.local/share/mise/installs/github-sddamico-brigade/0.18.0/brigade",
		shim: "/Users/pat/.local/share/mise/shims/brigade", version: "0.18.0"}
	defer daemon.UseHelperFinder(b.finder)()
	srv := nodeDaemon(t, t.TempDir(), "", nil)
	if h := srv.HelpersStatus(); h.Roster[0].Model != "gpt-6.2-astra" {
		t.Fatalf("roster before %+v", h.Roster)
	}

	res := srv.UpdateBrigade(context.Background())
	if strings.Join(b.ran, "\n") != "/Users/pat: /fake/bin/mise use -g github:sddamico/brigade@0.20.0" {
		t.Fatalf("ran %q", b.ran)
	}
	if !res.Ran || res.Error != "" || res.From != "0.18.0" || res.Version != "0.20.0" {
		t.Fatalf("update %+v", res)
	}
	tool := brigadeTool(t, res.Helpers)
	if tool.Path != b.shim || tool.Latest == nil || tool.Latest.Newer || res.Helpers.Roster[0].Model != "gpt-6.3-astra" {
		t.Fatalf("after the update: brigade %+v latest %+v roster %+v", tool, tool.Latest, res.Helpers.Roster)
	}
}

// A brigade Lasagna can't tell the install of runs nothing: the update
// says what to run by hand.
func TestBrigadeUpdateByHand(t *testing.T) {
	fakeBrigadeReleases(t, nil)
	b := &fakeBrigade{path: "/opt/homebrew/bin/brigade", version: "0.18.0"}
	defer daemon.UseHelperFinder(b.finder)()
	srv := nodeDaemon(t, t.TempDir(), "", nil)

	res := srv.UpdateBrigade(context.Background())
	if len(b.ran) != 0 || res.Ran || res.Error != "" || !strings.HasPrefix(res.Command, "curl -fsSL ") {
		t.Fatalf("ran %q, update %+v", b.ran, res)
	}
	if l := brigadeTool(t, res.Helpers).Latest; l == nil || l.Auto || l.Method != "manual" {
		t.Fatalf("latest %+v", l)
	}
}
