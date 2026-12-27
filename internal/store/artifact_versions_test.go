package store

import (
	"bytes"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestArtifactVersionsPersistAndDeduplicate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, id := range []string{"one", "two"} {
		if _, err := s.Insert(api.Work{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	meta := ArtifactVersion{ID: "report", Name: "report.html", Path: "/work/report.html", Title: "First report", ContentType: "application/octet-stream", SourceSession: "first"}
	original, preview := []byte("<html>report</html>"), []byte("<html>safe</html>")
	first, err := s.SaveArtifactVersion("one", meta, original, preview)
	if err != nil || first.Revision != 1 || first.Size != int64(len(original)) || first.SourceSession != "first" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	if _, err := time.Parse(time.RFC3339, first.SavedAt); err != nil {
		t.Fatal(err)
	}
	meta.Title = "Later title"
	if got, err := s.SaveArtifactVersion("one", meta, original, preview); err != nil || got != first {
		t.Fatalf("repeated capture = %+v, %v", got, err)
	}
	newPreview := []byte("<html>new style</html>")
	second, err := s.SaveArtifactVersion("one", meta, original, newPreview)
	if err != nil || second.Revision != 2 || second.Title != "Later title" {
		t.Fatalf("changed preview = %+v, %v", second, err)
	}
	meta.ID = "copy"
	if _, err := s.SaveArtifactVersion("one", meta, original, preview); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveArtifactVersion("two", meta, original, preview); err != nil {
		t.Fatal(err)
	}
	assertBlobCount := func(s *Store, work string, want int) {
		t.Helper()
		var count int
		err := s.db.QueryRow("SELECT COUNT(*) FROM work_artifact_blobs WHERE work_id = ?", work).Scan(&count)
		if err != nil || count != want {
			t.Fatalf("work %s has %d blobs, want %d, err %v", work, count, want, err)
		}
	}
	assertBlobCount(s, "one", 3)
	assertBlobCount(s, "two", 2)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	versions, err := reopened.ArtifactVersions("one", "report")
	if err != nil || len(versions) != 2 || versions[0] != second || versions[1] != first {
		t.Fatalf("versions after reopen = %+v, %v", versions, err)
	}
	for static, expected := range map[bool][]byte{false: original, true: preview} {
		name, got, err := reopened.ArtifactVersionBytes("one", "report", 1, static)
		if err != nil || name != "report.html" || !bytes.Equal(got, expected) {
			t.Fatalf("static=%t name=%q data=%q err=%v", static, name, got, err)
		}
	}
	if err := reopened.DeleteArtifactVersion("one", "report", 1); err != nil {
		t.Fatal(err)
	}
	assertBlobCount(reopened, "one", 3)
	if err := reopened.DeleteArtifactVersion("one", "copy", 1); err != nil {
		t.Fatal(err)
	}
	assertBlobCount(reopened, "one", 2)
	if err := reopened.Delete("one"); err != nil {
		t.Fatal(err)
	}
	assertBlobCount(reopened, "one", 0)
	assertBlobCount(reopened, "two", 2)
	if versions, err := reopened.LatestArtifactVersions("one"); err != nil || len(versions) != 0 {
		t.Fatalf("deleted work versions = %+v, %v", versions, err)
	}
}

func TestArtifactVersionsRetainNewestAndNeverReuseNumbers(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(api.Work{ID: "one"}); err != nil {
		t.Fatal(err)
	}
	meta := ArtifactVersion{ID: "report", Name: "report.txt"}
	for i := range 12 {
		v, err := s.SaveArtifactVersion("one", meta, []byte(strconv.Itoa(i)), nil)
		if err != nil || v.Revision != i+1 {
			t.Fatalf("capture %d = %+v, %v", i, v, err)
		}
	}
	versions, err := s.ArtifactVersions("one", meta.ID)
	if err != nil || len(versions) != 10 || versions[0].Revision != 12 || versions[9].Revision != 3 {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
	if _, _, err := s.ArtifactVersionBytes("one", meta.ID, 2, false); !errors.Is(err, ErrNoArtifactVersion) {
		t.Fatalf("pruned original lookup = %v", err)
	}
	if _, data, err := s.ArtifactVersionBytes("one", meta.ID, 12, true); err != nil || data != nil {
		t.Fatalf("non-HTML preview = %q, %v", data, err)
	}
	for _, v := range versions {
		if err := s.DeleteArtifactVersion("one", meta.ID, v.Revision); err != nil {
			t.Fatal(err)
		}
	}
	empty, err := s.SaveArtifactVersion("one", meta, nil, nil)
	if err != nil || empty.Revision != 13 || empty.Size != 0 {
		t.Fatalf("empty file = %+v, %v", empty, err)
	}
	if got, err := s.SaveArtifactVersion("one", meta, []byte{}, nil); err != nil || got != empty {
		t.Fatalf("repeated empty file = %+v, %v", got, err)
	}
}

func TestArtifactVersionsByteBudgetCountsSharedDataOnce(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(api.Work{ID: "one"}); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, maxWorkArtifactBytes/5)
	for _, id := range []string{"report", "copy", "2", "3", "4", "5"} {
		if id != "copy" {
			data[0]++
		}
		if _, err := s.SaveArtifactVersion("one", ArtifactVersion{ID: id}, data, nil); err != nil {
			t.Fatal(err)
		}
	}
	latest, err := s.LatestArtifactVersions("one")
	if err != nil || len(latest) != 6 {
		t.Fatalf("versions within byte budget = %d, %v", len(latest), err)
	}
	data[0]++
	if _, err := s.SaveArtifactVersion("one", ArtifactVersion{ID: "newest"}, data, nil); err != nil {
		t.Fatal(err)
	}
	latest, err = s.LatestArtifactVersions("one")
	if err != nil || len(latest) != 5 || latest[0].ID != "newest" || latest[4].ID != "2" {
		t.Fatalf("versions after byte limit = %+v, %v", latest, err)
	}
	var size int64
	if err := s.db.QueryRow("SELECT SUM(length(data)) FROM work_artifact_blobs WHERE work_id = 'one'").Scan(&size); err != nil || size != maxWorkArtifactBytes {
		t.Fatalf("retained bytes = %d, %v", size, err)
	}
}
