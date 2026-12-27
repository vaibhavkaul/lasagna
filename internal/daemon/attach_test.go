package daemon_test

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A new work with images is held until they're uploaded, so the agent's
// first prompt names them and CLAUDE.md lists them.
func TestNewWorkWithImagesFirstPrompt(t *testing.T) {
	c, _ := start(t)
	w, err := client.CreateWithImages(c, api.CreateWork{Summary: "Login button is cut off", Command: "claude"},
		[]client.Image{{Name: "my shot.png", Data: pngBytes(t)}})
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(w.Folder, "attachments", "1-my-shot.png")
	if _, err := os.Stat(saved); err != nil {
		t.Fatalf("image not saved: %v", err)
	}
	argsFile := filepath.Join(stateDir[c.Base], "claude-args")
	var args []byte
	for i := 0; i < 50; i++ {
		if args, _ = os.ReadFile(argsFile); len(args) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	got := string(args)
	if !strings.Contains(got, "--settings") || !strings.Contains(got, "Login button is cut off") ||
		!strings.Contains(got, "Screenshots attached for this work: attachments/1-my-shot.png. Read them first.") {
		t.Fatalf("first prompt missing the image:\n%s", got)
	}
}

// An image added to a working agent is typed in only once it is idle, and
// an upload that is not an image is refused.
func TestAttachToRunningWork(t *testing.T) {
	c, _, srv := startServer(t)
	var mu sync.Mutex
	var typed []string
	transcript := filepath.Join(t.TempDir(), "t.jsonl")
	srv.TypeInto = func(w api.Work, text string) error {
		mu.Lock()
		defer mu.Unlock()
		typed = append(typed, text)
		// The agent takes it: its turn shows in the transcript.
		return appendTurn(transcript, text)
	}
	srv.Screen = func(api.Work) ([]string, error) { return idleScreen(t), nil }
	w, err := c.Create(api.CreateWork{Summary: "Fix PIN OTP", Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.SetTranscript(w.ID, transcript); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AttachImage(w.ID, "notes.txt", []byte("just text")); err == nil {
		t.Fatal("a text file was accepted as an image")
	}
	if err := srv.Hook(api.Hook{Work: w.ID, Event: "UserPromptSubmit"}); err != nil {
		t.Fatal(err)
	}
	a, err := c.AttachImage(w.ID, "shot.png", pngBytes(t))
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(typed) != 0 {
		t.Fatalf("typed into a working agent: %q", typed)
	}
	mu.Unlock()
	if err := srv.Hook(api.Hook{Work: w.ID, Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	waitDelivered(t, srv, w.ID)
	mu.Lock()
	defer mu.Unlock()
	if len(typed) != 1 || typed[0] != "New screenshot attached: "+a.Path {
		t.Fatalf("typed %q, want the attachment message once", typed)
	}
}

// A spin-off naming an image its parent doesn't have is refused, and
// leaves no work behind.
func TestSpinOffWithAMissingImageMakesNoWork(t *testing.T) {
	c, _, _ := startServer(t)
	parent, err := c.Create(api.CreateWork{Summary: "parent", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(api.CreateWork{Summary: "child", Command: "sh", ParentID: parent.ID, CopyAttachments: []string{"nope.png"}}); err == nil {
		t.Fatal("a spin-off naming a missing image was made")
	}
	works, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(works) != 1 {
		t.Fatalf("%d works after the refused spin-off, want just the parent", len(works))
	}
}

// An attachment's name is kept without folders or control characters, a
// ticket keeps only a web address, and an attachment whose path leaves the
// work's folder isn't served.
func TestAttachmentNamesPathsAndTicketURLs(t *testing.T) {
	c, _, srv := startServer(t)
	jiraVia(t, c, setup.JiraConnector)
	w, err := c.Create(api.CreateWork{Summary: "names", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := c.AttachImage(w.ID, "../../.hidden\x07shot.png", pngBytes(t))
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "hiddenshot.png" {
		t.Fatalf("name %q", a.Name)
	}
	wk, err := c.LinkTicket(w.ID, api.LinkTicket{Key: "ABC-1", Title: "t", URL: "javascript:alert(1)"})
	if err != nil {
		t.Fatal(err)
	}
	if len(wk.Tickets) != 1 || wk.Tickets[0].URL != "" {
		t.Fatalf("tickets %+v", wk.Tickets)
	}
	outside := filepath.Join(filepath.Dir(w.Folder), "outside.png")
	if err := os.WriteFile(outside, pngBytes(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.AddAttachment(w.ID, api.Attachment{N: 9, Name: "x", Path: "../outside.png"}); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", c.Base+"/works/"+w.ID+"/attachments/9", nil)
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("an attachment outside the folder answered %d", res.StatusCode)
	}
}

func TestPDFAttachmentRoundTrip(t *testing.T) {
	c, _ := start(t)
	w, err := c.Create(api.CreateWork{Summary: "documents", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AttachImage(w.ID, "spec.pdf", []byte("<html>fake PDF</html>")); err == nil {
		t.Fatal("accepted a non-PDF by filename")
	}
	pdf := []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	a, err := c.AttachImage(w.ID, "spec.pdf", pdf)
	if err != nil || a.Path != "attachments/1-spec.pdf" {
		t.Fatal(a, err)
	}
	req, _ := http.NewRequest("GET", c.Base+"/works/"+w.ID+"/attachments/1", nil)
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var got bytes.Buffer
	if _, err := got.ReadFrom(res.Body); err != nil || res.StatusCode != 200 || !bytes.Equal(got.Bytes(), pdf) ||
		!strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment;") ||
		res.Header.Get("Content-Type") != "application/octet-stream" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("expected the unchanged PDF as a download", res.Status, res.Header, err)
	}
}

func TestComposerUploadDoesNotNotifyBeforeSend(t *testing.T) {
	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "Composer preview", Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	img := pngBytes(t)
	path := "/works/" + w.ID + "/attachments"
	leadRequest(t, c, "POST", path+"?name=shot.png&draft=1", string(img), 201)
	if got := leadRequest(t, c, "GET", path+"/1", "", 200); !bytes.Equal(got, img) {
		t.Fatal("thumbnail bytes differ")
	}
	if deliveries, err := srv.Store.Deliveries(w.ID, 10); err != nil || len(deliveries) != 0 {
		t.Fatal("upload sent its own turn", err, deliveries)
	}
}

func TestComposerPreviewRefusesReplacedFiles(t *testing.T) {
	c, _, _ := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "Preview", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := c.AttachImage(w.ID, "shot.png", pngBytes(t))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.Folder, a.Path)
	if err := os.Link(path, filepath.Join(w.Folder, "other.png")); err != nil {
		t.Fatal(err)
	}
	url := "/works/" + w.ID + "/attachments/1"
	leadRequest(t, c, "GET", url, "", 404)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	leadRequest(t, c, "GET", url, "", 404)
}

func TestComposerPreviewThroughJoinedMachine(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	join(t, main, node)
	c := clientOf(main)
	w, err := c.Create(api.CreateWork{Summary: "Preview", Node: "mini", Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	img := pngBytes(t)
	path := "/works/" + w.ID + "/attachments"
	leadRequest(t, c, "POST", path+"?name=shot.png&draft=1", string(img), http.StatusCreated)
	if got := leadRequest(t, c, "GET", path+"/1", "", http.StatusOK); !bytes.Equal(got, img) {
		t.Fatal("joined preview differs from upload")
	}
}
