package daemon_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func writeArtifactFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fetchArtifact(t *testing.T, base, token, work, id, query string) (int, http.Header, []byte) {
	t.Helper()
	addr := base + "/works/" + url.PathEscape(work) + "/artifacts"
	if id != "" {
		addr += "/" + url.PathEscape(id)
	}
	addr += query
	req, err := http.NewRequest(http.MethodGet, addr, nil)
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
	return res.StatusCode, res.Header, body
}

func assertArtifact(t *testing.T, status int, header http.Header, body, want []byte, name, contentType, disposition string) {
	t.Helper()
	d, params, err := mime.ParseMediaType(header.Get("Content-Disposition"))
	if status != http.StatusOK || err != nil || params["filename"] != name || d != disposition ||
		header.Get("Content-Type") != contentType || header.Get("X-Content-Type-Options") != "nosniff" ||
		header.Get("Cross-Origin-Resource-Policy") != "same-origin" || header.Get("Cache-Control") != "private, no-store" ||
		!bytes.Equal(body, want) {
		t.Fatalf("status %d, headers %v, response %d bytes", status, header, len(body))
	}
}

func TestGeneratedArtifactsInNativeChat(t *testing.T) {
	c, _, s := startServer(t)
	token := c.Token
	stubLeads(t, s.StateDir)
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	const session = "01234567-89ab-4def-8000-000000000001"
	w, err := c.Create(api.CreateWork{Summary: "Artifacts", Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetAgentSessionID(w.ID, session); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "output")
	if err := s.Store.SetOutput(w.ID, output); err != nil {
		t.Fatal(err)
	}
	image := pngBytes(t)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	generated := filepath.Join(home, "generated_images", session, "generated.png")
	report := filepath.Join(output, "the report.svg")
	outside := filepath.Join(t.TempDir(), "outside.png")
	draft := filepath.Join(w.Folder, "draft.png")
	for _, path := range []string{generated, outside, draft, filepath.Join(w.Folder, ".hidden.png")} {
		writeArtifactFixture(t, path, image)
	}
	writeArtifactFixture(t, report, svg)
	if err := os.Symlink(outside, filepath.Join(w.Folder, "away.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(draft, filepath.Join(w.Folder, "alias.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(w.Folder, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(w.Folder, "hard.png")); err != nil {
		t.Fatal(err)
	}
	sandboxReport := (&url.URL{Scheme: "sandbox", Path: report}).String()
	reply := fmt.Sprintf("![Draft](draft.png) [Download](%s) [Repeated](./draft.png) "+
		"[absolute](%s) [symlink](away.png) [alias](alias.png) [dir](linked/outside.png) [hardlink](hard.png) "+
		"[traversal](%%2e%%2e/draft.png) [hidden](.hidden.png) [instructions](AGENTS.md) [remote](https://example.com/draft.png)", sandboxReport, outside)
	rollout := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q}}
{"type":"event_msg","payload":{"type":"item_started","item":{"type":"ImageGeneration","id":"img"}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"ImageGeneration","id":"img","status":"completed","saved_path":%q}}}
{"type":"event_msg","payload":{"type":"agent_message","phase":"final_answer","message":%s}}
`, session, generated, mustJSON(t, reply))
	writeArtifactFixture(t, filepath.Join(home, "sessions", "2026", "01", "01", "rollout-2026-01-01T11-22-33-"+session+".jsonl"), []byte(rollout))
	page, err := c.Chat(w.ID, "", 10)
	if err != nil || len(page.Items) != 2 || len(page.Items[0].Calls) != 1 {
		t.Fatal(page, err)
	}
	call := page.Items[0].Calls[0]
	if len(call.Artifacts) != 1 || call.ArtifactPath != "" || len(page.Items[1].Artifacts) != 2 {
		t.Fatalf("artifact metadata %+v %+v", call, page.Items[1].Artifacts)
	}
	preview, doc := page.Items[1].Artifacts[0], page.Items[1].Artifacts[1]
	if preview.Name != "draft.png" || preview.ContentType != "image/png" || preview.Size != int64(len(image)) ||
		doc.Name != "the report.svg" || doc.ContentType != "application/octet-stream" || doc.Size != int64(len(svg)) {
		t.Fatalf("artifact metadata %+v %+v", preview, doc)
	}
	for _, a := range []api.ChatArtifact{preview, call.Artifacts[0]} {
		status, h, body := fetchArtifact(t, c.Base, token, w.ID, a.ID, "")
		assertArtifact(t, status, h, body, image, a.Name, "image/png", "inline")
		status, h, body = fetchArtifact(t, c.Base, token, w.ID, a.ID, "?download=1")
		assertArtifact(t, status, h, body, image, a.Name, "image/png", "attachment")
	}
	status, h, body := fetchArtifact(t, c.Base, token, w.ID, doc.ID, "")
	assertArtifact(t, status, h, body, svg, doc.Name, "application/octet-stream", "attachment")
	if status, _, _ := fetchArtifact(t, c.Base, "", w.ID, doc.ID, ""); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated artifact request returned %d", status)
	}
	if status, _, _ := fetchArtifact(t, c.Base, token, w.ID, "../"+doc.ID, ""); status != http.StatusNotFound {
		t.Fatalf("artifact traversal returned %d", status)
	}
	if err := os.Remove(draft); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, draft); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := fetchArtifact(t, c.Base, token, w.ID, preview.ID, ""); status != http.StatusNotFound {
		t.Fatalf("artifact path replaced with a symlink returned %d", status)
	}
}

func mustJSON(t *testing.T, text string) string {
	t.Helper()
	encoded, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestGeneratedArtifactThroughJoinedMachine(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	folder := t.TempDir()
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "Report", Folder: folder}); err != nil {
		t.Fatal(err)
	}
	html := []byte("<html><h1>Test report</h1><script>alert(1)</script></html>")
	writeArtifactFixture(t, filepath.Join(folder, "report.html"), html)
	transcript := filepath.Join(t.TempDir(), "chat.jsonl")
	writeArtifactFixture(t, transcript, []byte(`{"type":"assistant","uuid":"assistant-1","message":{"id":"message-1","content":[{"type":"text","text":"[Report](report.html)"}]}}
`))
	if _, err := node.Store.SetTranscript("w1", transcript); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	c := clientOf(main)
	var page api.ChatPage
	eventually(t, "the joined machine's artifact", func() bool {
		var err error
		page, err = c.Chat("mini:w1", "", 10)
		return err == nil && len(page.Items) == 1 && len(page.Items[0].Artifacts) == 1
	})
	artifact := page.Items[0].Artifacts[0]
	status, header, body := fetchArtifact(t, c.Base, c.Token, "mini:w1", artifact.ID, "")
	assertArtifact(t, status, header, body, html, "report.html", "application/octet-stream", "attachment")

	status, _, body = fetchArtifact(t, c.Base, c.Token, "mini:w1", "", "")
	if status != http.StatusOK || !bytes.Contains(body, []byte(artifact.ID)) {
		t.Fatalf("joined index %d %s", status, body)
	}
	status, header, body = fetchArtifact(t, c.Base, c.Token, "mini:w1", artifact.ID, "/static")
	if status != http.StatusOK || !bytes.Contains(body, []byte("Test report")) || bytes.Contains(body, []byte("alert")) || header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("joined static preview %d %s", status, body)
	}
	status, body = mutateArtifactVersion(t, c.Base, c.Token, "mini:w1", artifact.ID, "", http.MethodPost)
	var saved api.ChatArtifact
	if status != http.StatusOK || json.Unmarshal(body, &saved) != nil || saved.Revision != 1 || saved.ID != artifact.ID {
		t.Fatalf("joined save %d %s", status, body)
	}
	if err := os.Remove(filepath.Join(folder, "report.html")); err != nil {
		t.Fatal(err)
	}
	status, header, body = fetchArtifact(t, c.Base, c.Token, "mini:w1", artifact.ID, "/versions/1")
	assertArtifact(t, status, header, body, html, "report.html", "application/octet-stream", "attachment")
	status, _, body = fetchArtifact(t, c.Base, c.Token, "mini:w1", artifact.ID, "/versions/1/static")
	if status != http.StatusOK || !bytes.Contains(body, []byte("Test report")) || bytes.Contains(body, []byte("alert")) {
		t.Fatalf("joined saved static preview %d %s", status, body)
	}
	status, body = mutateArtifactVersion(t, c.Base, c.Token, "mini:w1", artifact.ID, "/1", http.MethodDelete)
	if status != http.StatusNoContent {
		t.Fatalf("joined delete %d %s", status, body)
	}
}

func TestPresentArtifactAndStaticPreview(t *testing.T) {
	c, _, s := startServer(t)
	folder := t.TempDir()
	for _, id := range []string{"w1", "w2"} {
		if _, err := s.Store.Insert(api.Work{ID: id, Summary: "Demo", Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	html := []byte(`<html><link rel="stylesheet" href="app.css"><h1>Demo</h1><img src="hero.png"><script>runMe()</script></html>`)
	path := filepath.Join(folder, "index.html")
	writeArtifactFixture(t, path, html)
	writeArtifactFixture(t, filepath.Join(folder, "app.css"), []byte("h1{color:blue}"))
	writeArtifactFixture(t, filepath.Join(folder, "hero.png"), pngBytes(t))
	writeArtifactFixture(t, filepath.Join(folder, "private.txt"), []byte("never presented"))
	for _, req := range []api.PresentArtifact{
		{}, {Path: "../index.html"}, {Path: "index.html", URL: "https://example.org"}, {Path: "index.html", Title: "bad\nlabel"},
		{URL: "file:///etc/passwd"}, {URL: "javascript:alert(1)"}, {URL: "https://user:pass@example.com"}, {URL: "http://localhost:80"},
		{URL: "https://example.org/?token=secret"}, {URL: "https://example.org/#secret"},
	} {
		if _, err := c.PresentArtifact("w1", req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
	file, err := c.PresentArtifact("w1", api.PresentArtifact{Path: "index.html", Title: "Draft"})
	if err != nil || file.Name != "index.html" || file.Title != "Draft" || len(file.ID) != 32 {
		t.Fatal(file, err)
	}
	for _, raw := range []string{"https://example.org/demo", "http://localhost:8123/demo/"} {
		link, err := c.PresentArtifact("w1", api.PresentArtifact{URL: raw, Title: "Open demo"})
		if err != nil || link.URL != raw {
			t.Fatal(link, err)
		}
		if status, _, _ := fetchArtifact(t, c.Base, c.Token, "w1", link.ID, ""); status != 404 {
			t.Fatalf("URL served as file: %d", status)
		}
	}
	if _, err = c.PresentArtifact("w1", api.PresentArtifact{Path: path, Title: "Homepage"}); err != nil {
		t.Fatal(err)
	}
	status, _, b := fetchArtifact(t, c.Base, c.Token, "w1", "", "")
	var index struct{ Artifacts []api.ChatArtifact }
	if status != 200 || json.Unmarshal(b, &index) != nil || len(index.Artifacts) != 3 || index.Artifacts[0].ID != file.ID || index.Artifacts[0].Title != "Homepage" || bytes.Contains(b, []byte(folder)) {
		t.Fatalf("index %d %s", status, b)
	}
	for _, id := range []string{"", file.ID} {
		suffix := ""
		if id != "" {
			suffix = "/static"
		}
		if status, _, _ := fetchArtifact(t, c.Base, "", "w1", id, suffix); status != 401 {
			t.Fatalf("unauthenticated %d", status)
		}
	}
	status, h, b := fetchArtifact(t, c.Base, c.Token, "w1", file.ID, "/static")
	if status != 200 || !bytes.Contains(b, []byte("color:blue")) || !bytes.Contains(b, []byte("data:image/png;base64,")) || bytes.Contains(b, []byte("runMe")) {
		t.Fatalf("static %d %s", status, b)
	}
	assertArtifact(t, status, h, b, b, "index.html", "application/octet-stream", "attachment")
	status, h, b = fetchArtifact(t, c.Base, c.Token, "w1", file.ID, "")
	assertArtifact(t, status, h, b, html, "index.html", "application/octet-stream", "attachment")
	if status, _, _ := fetchArtifact(t, c.Base, c.Token, "w2", file.ID, "/static"); status != 404 {
		t.Fatalf("other work %d", status)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(folder, "private.txt"), path); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := fetchArtifact(t, c.Base, c.Token, "w1", file.ID, "/static"); status != 404 {
		t.Fatalf("replaced path %d", status)
	}
}
