package voice

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// TestMain runs a fake whisper-server when the test binary is started as
// one: it answers / and /inference, echoing the prompt it got.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_WHISPER") == "1" {
		fs := flag.NewFlagSet("whisper-server", flag.ExitOnError)
		model := fs.String("m", "", "")
		host := fs.String("host", "", "")
		port := fs.Int("port", 0, "")
		_ = fs.Parse(os.Args[1:])
		mux := http.NewServeMux()
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {})
		mux.HandleFunc("POST /inference", func(w http.ResponseWriter, r *http.Request) {
			_, h, err := r.FormFile("file")
			if err != nil || h.Size == 0 {
				http.Error(w, "no file", 400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"text": " heard " + filepath.Base(*model) + " / " + r.FormValue("prompt") + "\n"})
		})
		_ = http.ListenAndServe(*host+":"+strconv.Itoa(*port), mux)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func wav16k(n int) []byte {
	b := make([]byte, 44+n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+n))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(n))
	return b
}

// fixture is a Manager with a small fake model on an httptest server and
// the fake whisper-server as its engine.
func fixture(t *testing.T) (*Manager, chan api.Voice, []byte) {
	t.Helper()
	data := []byte(strings.Repeat("model bytes ", 50000))
	sum := sha256.Sum256(data)
	old, oldDefault, oldDirs := Models, DefaultModel, ToolDirs
	Models = []Model{{Name: "tiny", File: "ggml-tiny.bin", Label: "Tiny", Size: int64(len(data)),
		SHA256: hex.EncodeToString(sum[:]), Recommended: true}}
	DefaultModel, ToolDirs = "tiny", nil
	t.Cleanup(func() { Models, DefaultModel, ToolDirs = old, oldDefault, oldDirs })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "m", time.Time{}, strings.NewReader(string(data)))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	engine := filepath.Join(dir, "whisper-server")
	script := "#!/bin/sh\nFAKE_WHISPER=1 exec " + exe + " \"$@\"\n"
	if err := os.WriteFile(engine, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	chosen := ""
	events := make(chan api.Voice, 1000)
	m := &Manager{
		Dir:       filepath.Join(dir, "voice"),
		BaseURL:   srv.URL + "/",
		Engine:    func() string { return engine },
		Chosen:    func() string { mu.Lock(); defer mu.Unlock(); return chosen },
		SetChosen: func(s string) error { mu.Lock(); defer mu.Unlock(); chosen = s; return nil },
		Changed:   func(v api.Voice) { events <- v },
	}
	t.Cleanup(m.Close)
	return m, events, data
}

func waitSetup(t *testing.T, events chan api.Voice) api.Voice {
	t.Helper()
	for {
		select {
		case v := <-events:
			if v.Setup == nil {
				return v
			}
		case <-time.After(10 * time.Second):
			t.Fatal("setup didn't finish")
		}
	}
}

// Setup resumes a partial download, checks it and loads the model in
// whisper-server; transcription then runs there with the prompt, until the
// model is removed.
func TestSetupWarmTranscribeRemove(t *testing.T) {
	m, events, data := fixture(t)
	if err := os.MkdirAll(m.modelsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.modelsDir(), "ggml-tiny.bin.part"), data[:1000], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Transcribe(context.Background(), wav16k(3200), ""); err != ErrNotSetUp {
		t.Fatalf("before setup: %v", err)
	}
	if err := m.Setup("tiny"); err != nil {
		t.Fatal(err)
	}
	v := waitSetup(t, events)
	if v.Error != "" || !v.Models[0].Installed || v.Model != "tiny" {
		t.Fatalf("after setup: %+v", v)
	}
	for !v.Ready {
		select {
		case v = <-events:
		case <-time.After(10 * time.Second):
			t.Fatal("whisper-server wasn't started after setup")
		}
	}

	text, err := m.Transcribe(context.Background(), wav16k(3200), Prompt("Fix login", "web-app", "fix-login", "web-app"))
	if err != nil {
		t.Fatal(err)
	}
	if text != "heard ggml-tiny.bin / Fix login, web-app, fix-login" {
		t.Fatalf("text = %q", text)
	}

	if err := m.Remove("tiny"); err != nil {
		t.Fatal(err)
	}
	if v := m.Status(); v.Models[0].Installed || v.Ready {
		t.Fatalf("after remove: %+v", v)
	}
	if _, err := os.Stat(m.pidFile()); !os.IsNotExist(err) {
		t.Fatalf("server still running: %v", err)
	}
}

// A download that doesn't match its checksum is thrown away.
func TestSetupBadChecksum(t *testing.T) {
	m, events, _ := fixture(t)
	Models[0].SHA256 = strings.Repeat("0", 64)
	if err := m.Setup("tiny"); err != nil {
		t.Fatal(err)
	}
	v := waitSetup(t, events)
	if !strings.Contains(v.Error, "checksum") || v.Models[0].Installed {
		t.Fatalf("got %+v", v)
	}
	if _, err := os.Stat(filepath.Join(m.modelsDir(), "ggml-tiny.bin.part")); !os.IsNotExist(err) {
		t.Fatal(".part left behind")
	}
}
