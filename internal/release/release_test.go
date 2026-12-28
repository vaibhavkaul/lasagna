package release

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		a, b      string
		newer, ok bool
	}{
		{"v0.1.1", "v0.1.0", true, true},
		{"v0.1.0", "v0.1.0", false, true},
		{"v0.2.0", "v0.10.0", false, true},
		{"v1.0.0", "0.9.9", true, true},
		{"v0.1.1", "dev", false, false},
		{"v0.8.1", "v0.8.1-rc.1", true, true},
		{"v0.8.0", "v0.8.1-rc.1", false, true},
		{"v0.8.1-rc.10", "v0.8.1-rc.2", true, true},
		{"3.4", "3.3", true, true},
		{"0.17.9", "0.18", false, true},
		{"v0.9.1.1", "v0.9.1", true, true},
		{"v0.9.1.10", "v0.9.1.2", true, true},
		{"v0.9.1.3", "v0.9.2", false, true},
	} {
		newer, ok := Newer(tc.a, tc.b)
		if newer != tc.newer || ok != tc.ok {
			t.Errorf("Newer(%q, %q) = %v %v, want %v %v", tc.a, tc.b, newer, ok, tc.newer, tc.ok)
		}
	}
}

// A file whose checksum doesn't match the release's is refused; one that
// matches is returned, and one checksums.txt doesn't list is ErrNoAsset.
func TestFetchChecksMatch(t *testing.T) {
	bin := []byte("new lasagna")
	sum := sha256.Sum256(bin)
	sums := hex.EncodeToString(sum[:]) + "  " + Asset() + "\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/checksums.txt"):
			_, _ = w.Write([]byte(sums))
		case strings.HasSuffix(r.URL.Path, "/"+Asset()):
			_, _ = w.Write(bin)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("LASAGNA_RELEASES_URL", srv.URL)

	if got, err := Fetch("v0.1.1", Asset()); err != nil || string(got) != string(bin) {
		t.Fatalf("Fetch = %q, %v", got, err)
	}
	if _, err := Fetch("v0.1.1", "lasagna-plan9-mips"); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("unlisted: err = %v", err)
	}
	sums = strings.Repeat("0", 64) + "  " + Asset() + "\n"
	if _, err := Fetch("v0.1.1", Asset()); err == nil || !strings.Contains(err.Error(), "doesn't match") {
		t.Fatalf("mismatch: err = %v", err)
	}
}

// Stable takes the newest full release; beta the newest of all. Drafts
// and tags that aren't versions are never taken.
func TestPickChannel(t *testing.T) {
	rs := []Release{
		{Tag: "v0.5.0-beta.2", Prerelease: true},
		{Tag: "v0.6.0", Draft: true},
		{Tag: "nightly", Prerelease: true},
		{Tag: "v0.4.1"},
		{Tag: "v0.5.0-beta.1", Prerelease: true},
		{Tag: "v0.4.0"},
	}
	if r, _ := Pick(rs, ChannelStable); r.Tag != "v0.4.1" {
		t.Errorf("stable picked %s", r.Tag)
	}
	if r, _ := Pick(rs, ChannelBeta); r.Tag != "v0.5.0-beta.2" {
		t.Errorf("beta picked %s", r.Tag)
	}
	if newer, ok := Newer("v0.5.0", "v0.5.0-beta.2"); !newer || !ok {
		t.Error("a release should be newer than its betas")
	}
}
