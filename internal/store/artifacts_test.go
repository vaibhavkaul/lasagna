package store

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestPresentedArtifactsPersistReorderingAndMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.Insert(api.Work{ID: "report"}); err != nil {
		t.Fatal(err)
	}
	page := PresentedArtifact{ID: "report-html", Path: "report.html", Title: "Incident report"}
	link := PresentedArtifact{ID: "status", URL: "https://example.org/status", Title: "Status"}
	for _, file := range []PresentedArtifact{page, link} {
		if err := s.PresentArtifact("report", file); err != nil {
			t.Fatal(err)
		}
	}
	page.Title = "Updated incident report"
	if err := s.PresentArtifact("report", page); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, err := reopened.PresentedArtifacts("report"); err != nil || !slices.Equal(got, []PresentedArtifact{page, link}) {
		t.Fatalf("presentations after reopening = %+v, %v", got, err)
	}
}

func TestPresentedArtifactsRetentionIsolationAndCascade(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"one", "two"} {
		if _, err := s.Insert(api.Work{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	preserved := PresentedArtifact{ID: "0", Path: "notes.md", Title: "Other work"}
	if err := s.PresentArtifact("two", preserved); err != nil {
		t.Fatal(err)
	}
	for i := range 105 {
		if err := s.PresentArtifact("one", PresentedArtifact{ID: strconv.Itoa(i), Path: "report.html"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.PresentedArtifacts("one")
	if err != nil || len(got) != 100 {
		t.Fatalf("retained %d presentations, %v", len(got), err)
	}
	for i, file := range got {
		if want := strconv.Itoa(104 - i); file.ID != want {
			t.Fatalf("presentation at %d = %q, want %q", i, file.ID, want)
		}
	}
	if err := s.Delete("one"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.PresentedArtifacts("one"); err != nil || len(got) != 0 {
		t.Fatalf("deleted work's presentations = %+v, %v", got, err)
	}
	if got, err := s.PresentedArtifacts("two"); err != nil || !slices.Equal(got, []PresentedArtifact{preserved}) {
		t.Fatalf("other work's presentations = %+v, %v", got, err)
	}
}
