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

func postPreviewCapture(t *testing.T, base, token, work, artifact, revision, contentType string, data []byte) (int, []byte) {
	t.Helper()
	addr := base + "/works/" + url.PathEscape(work) + "/artifacts/" + url.PathEscape(artifact) + "/capture"
	query := url.Values{"revision": {revision}}
	req, err := http.NewRequest(http.MethodPost, addr+"?"+query.Encode(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", contentType)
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

func TestPreviewCaptureSavesPNGRevision(t *testing.T) {
	c, _, s := startServer(t)
	dir := t.TempDir()
	if _, err := s.Store.Insert(api.Work{ID: "w1", Folder: dir}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "report.html")
	writeArtifactFixture(t, path, []byte("<h1>Report</h1>"))
	file, err := c.PresentArtifact("w1", api.PresentArtifact{Path: "report.html"})
	if err != nil || file.Revision != 1 {
		t.Fatalf("presented file = %+v, %v", file, err)
	}
	original := pngBytes(t)
	capture := func(revision string) api.ChatArtifact {
		t.Helper()
		status, body := postPreviewCapture(t, c.Base, c.Token, "w1", file.ID, revision, "image/png", original)
		var screenshot api.ChatArtifact
		if status != http.StatusCreated || json.Unmarshal(body, &screenshot) != nil ||
			screenshot.ID == "" || screenshot.ID == file.ID || screenshot.Revision != 1 || !screenshot.SavedOnly ||
			screenshot.ContentType != "image/png" || screenshot.Size != int64(len(original)) || screenshot.SavedAt == "" {
			t.Fatalf("capture of revision %s = %d %s", revision, status, body)
		}
		status, header, body := fetchArtifact(t, c.Base, c.Token, "w1", screenshot.ID, "/versions/1")
		assertArtifact(t, status, header, body, original, screenshot.Name, "image/png", "inline")
		if status, _, _ := fetchArtifact(t, c.Base, c.Token, "w1", screenshot.ID, ""); status != http.StatusNotFound {
			t.Fatalf("capture has a live source: %d", status)
		}
		return screenshot
	}
	live := capture("0")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if status, _ := postPreviewCapture(t, c.Base, c.Token, "w1", file.ID, "0", "image/png", original); status != http.StatusNotFound {
		t.Fatalf("live capture with removed source returned %d", status)
	}
	saved := capture("1")
	if saved.ID == live.ID {
		t.Fatal("saved and live captures share an artifact ID")
	}
	status, _, body := fetchArtifact(t, c.Base, c.Token, "w1", "", "")
	var index struct{ Artifacts []api.ChatArtifact }
	if status != http.StatusOK || json.Unmarshal(body, &index) != nil {
		t.Fatalf("artifact index = %d %s", status, body)
	}
	indexed := make(map[string]api.ChatArtifact)
	for _, artifact := range index.Artifacts {
		indexed[artifact.ID] = artifact
	}
	for _, screenshot := range []api.ChatArtifact{live, saved} {
		if got := indexed[screenshot.ID]; got != screenshot {
			t.Fatalf("capture in artifact index = %+v, want %+v", got, screenshot)
		}
	}
}

func TestPreviewCaptureRejectsInvalidRequests(t *testing.T) {
	c, _, s := startServer(t)
	dir := t.TempDir()
	for _, id := range []string{"w1", "w2"} {
		if _, err := s.Store.Insert(api.Work{ID: id, Folder: dir}); err != nil {
			t.Fatal(err)
		}
	}
	writeArtifactFixture(t, filepath.Join(dir, "report.html"), []byte("<h1>Report</h1>"))
	writeArtifactFixture(t, filepath.Join(dir, "notes.txt"), []byte("Notes"))
	file, err := c.PresentArtifact("w1", api.PresentArtifact{Path: "report.html"})
	if err != nil {
		t.Fatal(err)
	}
	text, err := c.PresentArtifact("w1", api.PresentArtifact{Path: "notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	png := pngBytes(t)
	for _, tc := range []struct {
		name, token, work, artifact, revision, contentType string
		data                                               []byte
		want                                               int
	}{
		{"no token", "", "w1", file.ID, "0", "image/png", png, http.StatusForbidden},
		{"joined machine", c.Token, "mini:w1", file.ID, "1", "image/png", png, http.StatusForbidden},
		{"wrong work", c.Token, "w2", file.ID, "1", "image/png", png, http.StatusNotFound},
		{"wrong revision", c.Token, "w1", file.ID, "2", "image/png", png, http.StatusNotFound},
		{"non-HTML source", c.Token, "w1", text.ID, "1", "image/png", png, http.StatusNotFound},
		{"invalid revision", c.Token, "w1", file.ID, "-1", "image/png", png, http.StatusBadRequest},
		{"invalid artifact", c.Token, "w1", "unknown", "0", "image/png", png, http.StatusBadRequest},
		{"wrong media type", c.Token, "w1", file.ID, "0", "image/jpeg", png, http.StatusBadRequest},
		{"invalid PNG", c.Token, "w1", file.ID, "0", "image/png", []byte("not a PNG"), http.StatusBadRequest},
		{"truncated PNG", c.Token, "w1", file.ID, "0", "image/png", png[:len(png)-1], http.StatusBadRequest},
		{"oversized upload", c.Token, "w1", file.ID, "0", "image/png", make([]byte, 4<<20+1), http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := postPreviewCapture(t, c.Base, tc.token, tc.work, tc.artifact, tc.revision, tc.contentType, tc.data)
			if status != tc.want {
				t.Fatalf("capture = %d %s, want %d", status, body, tc.want)
			}
		})
	}
	versions, err := s.Store.LatestArtifactVersions("w1")
	if err != nil || len(versions) != 2 {
		t.Fatalf("latest versions after rejected captures = %+v, %v", versions, err)
	}
}
