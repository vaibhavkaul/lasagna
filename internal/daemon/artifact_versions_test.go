package daemon_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func mutateArtifactVersion(t *testing.T, base, token, work, id, suffix, method string) (int, []byte) {
	t.Helper()
	addr := base + "/works/" + url.PathEscape(work) + "/artifacts/" + url.PathEscape(id) + "/versions" + suffix
	req, err := http.NewRequest(method, addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, body
}

func TestPresentedArtifactVersionFreezesOriginalAndStaticAssets(t *testing.T) {
	c, _, s := startServer(t)
	dir := t.TempDir()
	for _, id := range []string{"w1", "w2"} {
		if _, err := s.Store.Insert(api.Work{ID: id, Folder: dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Store.SetAgentSessionID("w1", "private-session"); err != nil {
		t.Fatal(err)
	}
	path, style := filepath.Join(dir, "report.html"), filepath.Join(dir, "report.css")
	first := []byte(`<link rel="stylesheet" href="report.css"><h1>Report</h1><img src="hero.png"><script>runMe()</script>`)
	writeArtifactFixture(t, path, first)
	writeArtifactFixture(t, style, []byte("h1{color:blue}"))
	writeArtifactFixture(t, filepath.Join(dir, "hero.png"), pngBytes(t))
	meta, err := c.PresentArtifact("w1", api.PresentArtifact{Path: "report.html", Title: "Draft"})
	if err != nil || meta.Revision != 1 || meta.SavedAt == "" || meta.SaveError != "" || meta.SourceSession != "private-session" {
		t.Fatalf("first presentation = %+v, %v", meta, err)
	}
	status, h, preview := fetchArtifact(t, c.Base, c.Token, "w1", meta.ID, "/versions/1/static")
	assertArtifact(t, status, h, preview, preview, "report.html", "application/octet-stream", "attachment")
	if !bytes.Contains(preview, []byte("color:blue")) || !bytes.Contains(preview, []byte("data:image/png;base64,")) || bytes.Contains(preview, []byte("runMe")) {
		t.Fatalf("first preview = %q", preview)
	}
	if got, err := c.PresentArtifact("w1", api.PresentArtifact{Path: path, Title: "Renamed draft"}); err != nil || got.Revision != 1 || got.SavedAt != meta.SavedAt || got.Title != "Renamed draft" {
		t.Fatalf("repeated capture = %+v, %v", got, err)
	}
	writeArtifactFixture(t, style, []byte("h1{color:red}"))
	second, err := c.PresentArtifact("w1", api.PresentArtifact{Path: path, Title: "Styled"})
	if err != nil || second.Revision != 2 || second.ID != meta.ID {
		t.Fatalf("changed stylesheet presentation = %+v, %v", second, err)
	}
	latest := []byte("<h1>Current live file</h1>")
	writeArtifactFixture(t, path, latest)
	status, h, b := fetchArtifact(t, c.Base, c.Token, "w1", meta.ID, "")
	assertArtifact(t, status, h, b, latest, "report.html", "application/octet-stream", "attachment")
	status, h, b = fetchArtifact(t, c.Base, c.Token, "w1", meta.ID, "/versions/2")
	assertArtifact(t, status, h, b, first, "report.html", "application/octet-stream", "attachment")
	if err := os.Rename(path, filepath.Join(dir, "moved.html")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(style); err != nil {
		t.Fatal(err)
	}
	status, h, b = fetchArtifact(t, c.Base, c.Token, "w1", meta.ID, "/versions/1/static")
	assertArtifact(t, status, h, b, preview, "report.html", "application/octet-stream", "attachment")
	status, _, b = fetchArtifact(t, c.Base, c.Token, "w1", meta.ID, "/versions/2/static")
	if status != http.StatusOK || !bytes.Contains(b, []byte("color:red")) {
		t.Fatalf("second preview %d %s", status, b)
	}
	status, _, b = fetchArtifact(t, c.Base, c.Token, "w1", "", "")
	var index struct{ Artifacts []api.ChatArtifact }
	if status != http.StatusOK || json.Unmarshal(b, &index) != nil || bytes.Contains(b, []byte(dir)) ||
		len(index.Artifacts) != 1 || !index.Artifacts[0].SavedOnly || index.Artifacts[0].ID != meta.ID || index.Artifacts[0].Revision != 2 {
		t.Fatalf("index after moving the source %d %s", status, b)
	}
	status, _, b = fetchArtifact(t, c.Base, c.Token, "w1", meta.ID, "/versions")
	var list struct{ Versions []api.ChatArtifact }
	if status != http.StatusOK || json.Unmarshal(b, &list) != nil || len(list.Versions) != 2 ||
		list.Versions[0].Revision != 2 || list.Versions[1].Revision != 1 || list.Versions[1].Title != "Draft" {
		t.Fatalf("versions %d %s", status, b)
	}
	for _, req := range []struct {
		token, work, suffix string
		want                int
	}{
		{"", "w1", "/versions", http.StatusUnauthorized},
		{"", "w1", "/versions/1", http.StatusUnauthorized},
		{c.Token, "w2", "/versions/1", http.StatusNotFound},
		{c.Token, "w1", "/versions/0", http.StatusNotFound},
		{c.Token, "w1", "", http.StatusNotFound},
	} {
		if status, _, _ := fetchArtifact(t, c.Base, req.token, req.work, meta.ID, req.suffix); status != req.want {
			t.Fatalf("request %s %s = %d, want %d", req.work, req.suffix, status, req.want)
		}
	}
	for _, version := range []string{"/2", "/1"} {
		if status, b := mutateArtifactVersion(t, c.Base, c.Token, "w1", meta.ID, version, http.MethodDelete); status != http.StatusNoContent {
			t.Fatalf("delete %s = %d %s", version, status, b)
		}
	}
	status, _, b = fetchArtifact(t, c.Base, c.Token, "w1", "", "")
	if status != http.StatusOK || json.Unmarshal(b, &index) != nil || len(index.Artifacts) != 0 {
		t.Fatalf("index after deleting history %d %s", status, b)
	}
}

func TestArtifactVersionCanSaveDiscoveredFileAndRejectsUnsafeSource(t *testing.T) {
	c, _, s := startServer(t)
	dir := t.TempDir()
	if _, err := s.Store.Insert(api.Work{ID: "w1", Folder: dir}); err != nil {
		t.Fatal(err)
	}
	original := []byte("Discovered file")
	path := filepath.Join(dir, "report.txt")
	writeArtifactFixture(t, path, original)
	transcript := filepath.Join(t.TempDir(), "chat.jsonl")
	writeArtifactFixture(t, transcript, []byte(`{"type":"assistant","uuid":"assistant-1","message":{"id":"message-1","content":[{"type":"text","text":"[Report](report.txt)"}]}}
`))
	if _, err := s.Store.SetTranscript("w1", transcript); err != nil {
		t.Fatal(err)
	}
	status, _, b := fetchArtifact(t, c.Base, c.Token, "w1", "", "")
	var index struct{ Artifacts []api.ChatArtifact }
	if status != http.StatusOK || json.Unmarshal(b, &index) != nil || len(index.Artifacts) != 1 || index.Artifacts[0].Revision != 0 {
		t.Fatalf("discovered artifact index %d %s", status, b)
	}
	id := index.Artifacts[0].ID
	status, b = mutateArtifactVersion(t, c.Base, c.Token, "w1", id, "", http.MethodPost)
	var saved api.ChatArtifact
	if status != http.StatusOK || json.Unmarshal(b, &saved) != nil || saved.Revision != 1 || saved.ID != id {
		t.Fatalf("manual capture %d %s", status, b)
	}
	if _, err := s.Store.SetTranscript("w1", ""); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	writeArtifactFixture(t, outside, []byte("must not read"))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	status, b = mutateArtifactVersion(t, c.Base, c.Token, "w1", id, "", http.MethodPost)
	if status != http.StatusNotFound {
		t.Fatalf("save replaced source %d %s", status, b)
	}
	status, h, b := fetchArtifact(t, c.Base, c.Token, "w1", id, "/versions/1")
	assertArtifact(t, status, h, b, original, "report.txt", "application/octet-stream", "attachment")
	status, _, b = fetchArtifact(t, c.Base, c.Token, "w1", id, "/versions/1/static")
	if status != http.StatusUnsupportedMediaType {
		t.Fatalf("non-HTML preview %d %s", status, b)
	}
}

func TestArtifactPresentationFallsBackToLiveWhenCaptureFails(t *testing.T) {
	c, _, s := startServer(t)
	dir := t.TempDir()
	if _, err := s.Store.Insert(api.Work{ID: "w1", Folder: dir}); err != nil {
		t.Fatal(err)
	}
	data := append([]byte("<html><p>large file</p></html>"), bytes.Repeat([]byte{' '}, 2<<20)...)
	writeArtifactFixture(t, filepath.Join(dir, "large.html"), data)
	file, err := c.PresentArtifact("w1", api.PresentArtifact{Path: "large.html"})
	if err != nil || file.SaveError == "" || file.Revision != 0 {
		t.Fatalf("live-only presentation = %+v, %v", file, err)
	}
	status, h, got := fetchArtifact(t, c.Base, c.Token, "w1", file.ID, "")
	assertArtifact(t, status, h, got, data, "large.html", "application/octet-stream", "attachment")
}
