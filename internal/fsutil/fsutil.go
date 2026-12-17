// Package fsutil writes files so a reader, or a crash, never sees one half
// written.
package fsutil

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
)

// WriteFile writes data to path whole: it writes a temporary file in the
// same folder, with mode perm, and renames it over path. A reader sees the
// old file or the new one, and writers racing on one path each rename a
// complete file of their own. The folder must exist.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	return WriteReader(path, bytes.NewReader(data), perm)
}

// WriteReader is WriteFile with what r reads.
func WriteReader(path string, r io.Reader, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = f.Chmod(perm)
	if err == nil {
		_, err = io.Copy(f, r)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
