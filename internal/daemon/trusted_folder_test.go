package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestTrustedFolderOnlyOwnWork(t *testing.T) {
	state := t.TempDir()
	root := filepath.Join(state, "work")
	folder := filepath.Join(root, "w-1234")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{StateDir: state}
	w := api.Work{ID: "w-1234", Folder: folder}
	if got := s.trustedFolder(w); got != real {
		t.Fatalf("trusted %q, want %q", got, real)
	}
	outside := t.TempDir()
	for _, bad := range []api.Work{
		{ID: w.ID, Folder: outside},
		{ID: w.ID, Folder: root},
		{ID: w.ID, Folder: folder, Output: folder},
		{ID: "..", Folder: state},
		{ID: "other", Folder: folder},
	} {
		if got := s.trustedFolder(bad); got != "" {
			t.Fatalf("unexpected trust %s", got)
		}
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, folder); err != nil {
		t.Fatal(err)
	}
	if got := s.trustedFolder(w); got != "" {
		t.Fatalf("trusted replaced directory %s", got)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(outside, w.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, root); err != nil {
		t.Fatal(err)
	}
	if got := s.trustedFolder(w); got != "" {
		t.Fatalf("trusted replaced parent %s", got)
	}
}
