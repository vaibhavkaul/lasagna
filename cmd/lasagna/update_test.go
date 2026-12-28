package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/release"
	"github.com/vaibhavkaul/lasagna/internal/selfupdate"
)

func TestUpdateRestartOnlyWithoutDaemon(t *testing.T) {
	t.Setenv("LASAGNA_HOME", t.TempDir())
	var out bytes.Buffer
	opts := updateOpts{restartOnly: true}
	want := fmt.Sprintf("lasagna %s. Skipped daemon restart.", version)
	if err := doUpdate(opts, &reporter{out: &out}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != want {
		t.Errorf("text output = %q, want %q", got, want)
	}

	out.Reset()
	opts.json = true
	if err := doUpdate(opts, &reporter{out: &out, json: true}); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&out)
	for _, want := range []selfupdate.Event{
		{Stage: selfupdate.StageRestarting, Version: version, Message: "Checking for a daemon to restart"},
		{Stage: selfupdate.StageDone, Version: version, Message: want},
	} {
		var got selfupdate.Event
		if err := decoder.Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("event = %+v, want %+v", got, want)
		}
	}
	if decoder.More() {
		t.Error("unexpected additional update event")
	}
}

// `lasagna update --download-only --json` against a fake release server:
// one JSON event per line, checking the channel, downloading with byte
// counts, verifying, then ready; nothing is installed.
func TestUpdateJSONEvents(t *testing.T) {
	bin := []byte("cli v1.1.0")
	sum := sha256.Sum256(bin)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_, _ = w.Write([]byte(`[{"tag_name":"v1.2.0-beta.1","prerelease":true},{"tag_name":"v1.1.0","body":"Faster."}]`))
		case "/download/v1.1.0/checksums.txt":
			_, _ = w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + release.Asset() + "\n"))
		case "/download/v1.1.0/" + release.Asset():
			_, _ = w.Write(bin)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LASAGNA_HOME", filepath.Join(home, ".lasagna"))
	t.Setenv("LASAGNA_NO_APP", "1")
	t.Setenv("LASAGNA_RELEASE_LIST_API", srv.URL+"/releases")
	t.Setenv("LASAGNA_RELEASES_URL", srv.URL)
	old := version
	version = "v1.0.0"
	t.Cleanup(func() { version = old })

	var out bytes.Buffer
	if err := doUpdate(updateOpts{downloadOnly: true, json: true}, &reporter{out: &out, json: true}); err != nil {
		t.Fatal(err)
	}
	var stages []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var e selfupdate.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("not a JSON event: %q", line)
		}
		if e.Stage == selfupdate.StageDownloading && e.Done > 0 && (e.Done != int64(len(bin)) || e.Total != int64(len(bin))) {
			t.Errorf("progress %d of %d", e.Done, e.Total)
		}
		if len(stages) == 0 || stages[len(stages)-1] != e.Stage {
			stages = append(stages, e.Stage)
		}
		if e.Stage == selfupdate.StageReady && e.Version != "v1.1.0" {
			t.Errorf("stable channel staged %s", e.Version)
		}
	}
	if got := strings.Join(stages, " "); got != "checking downloading verifying ready" {
		t.Fatalf("stages = %s\n%s", got, out.String())
	}
	if !selfupdate.IsStaged(filepath.Join(home, ".lasagna"), "v1.1.0") {
		t.Fatal("v1.1.0 isn't ready to install")
	}
}

// A test build labelled ahead of the latest release, or a release GitHub
// doesn't report yet, is never replaced by an older one, even with --force.
func TestUpdateNeverGoesBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			_, _ = w.Write([]byte(`[{"tag_name":"v1.1.0"}]`))
			return
		}
		t.Errorf("fetched %s: nothing should download", r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LASAGNA_HOME", filepath.Join(home, ".lasagna"))
	t.Setenv("LASAGNA_NO_APP", "1")
	t.Setenv("LASAGNA_RELEASE_LIST_API", srv.URL+"/releases")
	t.Setenv("LASAGNA_RELEASES_URL", srv.URL)
	old := version
	version = "v1.2.0-dev.1"
	t.Cleanup(func() { version = old })

	var out bytes.Buffer
	if err := doUpdate(updateOpts{force: true, downloadOnly: true}, &reporter{out: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "newer than the latest release") {
		t.Fatalf("out = %q", out.String())
	}
}
