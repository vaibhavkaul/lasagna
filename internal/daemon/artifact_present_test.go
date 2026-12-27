package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

func TestArtifactPresentationJoinsInputAndCompletion(t *testing.T) {
	w := api.Work{ID: "w1", Folder: t.TempDir()}
	if err := os.WriteFile(filepath.Join(w.Folder, "card.md"), []byte("# Card"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ok := range []bool{false, true} {
		var log nativeLog
		record := func(call api.ChatCall) { log.record(api.ChatItem{Kind: api.ChatTools, Calls: []api.ChatCall{call}}) }
		record(api.ChatCall{Tool: chat.ArtifactPresentationTool, ActivityInputID: "input:1", Presentation: &api.PresentArtifact{Path: "card.md", Title: "City Guide"}})
		record(api.ChatCall{ID: "tool:1", Tool: chat.ArtifactPresentationTool, ActivityInputID: "input:1", Running: true})
		if len(new(Server).chatArtifacts(w, log.items)[0].Artifacts) != 0 {
			t.Fatal("displayed a pending presentation")
		}
		record(api.ChatCall{ID: "tool:1", OK: ok})
		files := new(Server).chatArtifacts(w, log.items)[0].Artifacts
		if !ok && len(files) != 0 || ok && (len(files) != 1 || files[0].Title != "City Guide") {
			t.Fatalf("success=%t files=%+v", ok, files)
		}
	}
}

func TestArtifactIndexTranscriptOrder(t *testing.T) {
	w := api.Work{ID: "w1", Folder: t.TempDir()}
	for _, name := range []string{"a.md", "b.md", "c.md", "d.md"} {
		if err := os.WriteFile(filepath.Join(w.Folder, name), []byte("# File"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	index := newArtifactScope(w).index([]api.ChatItem{
		{Kind: api.ChatAssistant, Markdown: "[A](a.md) [B](b.md)"},
		{Kind: api.ChatTools, Calls: []api.ChatCall{{ArtifactPath: "c.md"}}},
		{Kind: api.ChatAssistant, Markdown: "[New](b.md)"},
		{Kind: api.ChatUser, Markdown: "[User](d.md)"},
	}, nil, nil)
	files := index.Artifacts
	if index.Truncated || len(files) != 3 || files[0].Name != "b.md" || files[1].Name != "c.md" || files[2].Name != "a.md" {
		t.Fatal(index)
	}
}

func TestArtifactCardRetainsPresentedRevisionAcrossTaskOrdering(t *testing.T) {
	s := controlTestServer(t)
	w, err := s.Store.Get(controlTestWork)
	if err != nil {
		t.Fatal(err)
	}
	w.Folder = t.TempDir()
	in := api.PresentArtifact{Path: "guide.md", Title: "First"}
	path := filepath.Join(w.Folder, in.Path)
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	scope := newArtifactScope(w)
	_, file, err := scope.presentation(in)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.captureArtifactVersion(w, scope, file, in.Title)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("different"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.captureArtifactVersion(w, scope, file, "Second"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, late := range []bool{true, false} {
		var log nativeLog
		record := func(call api.ChatCall) { log.record(api.ChatItem{Kind: api.ChatTools, Calls: []api.ChatCall{call}}) }
		record(api.ChatCall{Tool: chat.ArtifactPresentationTool, ID: "effect:1", ActivityAlias: "task:1", Running: true, Presentation: &in})
		result := api.ChatCall{ID: "task:1", Running: true, PresentedVersion: &api.ChatArtifact{ID: v.ID, Revision: 1, Title: "untrusted"}}
		if !late {
			record(result)
		}
		record(api.ChatCall{ID: "effect:1", OK: true})
		if late {
			record(result)
		}
		got := s.chatArtifacts(w, log.items)[0].Artifacts
		if len(got) != 1 || got[0].Revision != 1 || got[0].Title != "First" || got[0].Size != 3 {
			t.Fatalf("late=%v cards=%+v", late, got)
		}
	}
}
