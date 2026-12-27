package helpers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (rt releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) { return rt(req) }

func TestBrigadeDownload(t *testing.T) {
	home := t.TempDir()
	filename := filepath.Join(home, ".local/bin/brigade")
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	w := tar.NewWriter(z)
	for _, name := range []string{"../ignored", "brigade"} {
		if err := w.WriteHeader(&tar.Header{Name: name, Size: 4, Mode: 0755}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("test")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	digest := "sha256:bad"
	name := "brigade-v1.2.3-" + target() + ".tar.gz"
	client := &http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		var body io.Reader
		switch req.URL.String() {
		case "https://api.github.com/repos/sddamico/brigade/releases/latest":
			body = strings.NewReader(fmt.Sprintf(`{"tag_name":"v1.2.3","assets":[{"name":%q,"digest":%q}]}`, name, digest))
		case "https://github.com/sddamico/brigade/releases/download/v1.2.3/" + name:
			body = bytes.NewReader(buf.Bytes())
		default:
			return nil, fmt.Errorf("unexpected request %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
	})}
	install := func() error { return downloadBrigade(context.Background(), home, client) }
	if err := install(); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("digest mismatch: %v", err)
	}
	if _, err := os.Stat(filename); !os.IsNotExist(err) {
		t.Fatal("unexpected install")
	}
	digest = fmt.Sprintf("sha256:%x", sha256.Sum256(buf.Bytes()))
	if err := install(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filename); err != nil || string(data) != "test" {
		t.Fatalf("binary %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".local/ignored")); !os.IsNotExist(err) {
		t.Fatal("extracted other file")
	}
	f := Finder{Home: home, LookPath: func(string) (string, error) { return "", os.ErrNotExist }}
	if f.BrigadePath() != filename {
		t.Fatal("not discoverable without PATH refresh")
	}
	if err := install(); !os.IsExist(err) {
		t.Fatalf("overwrote existing file: %v", err)
	}
}
