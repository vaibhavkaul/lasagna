package agents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if DiscoverCLI(t.Context(), "agy").Installed() {
		t.Fatal("missing executable")
	}
	for _, name := range []string{"agy", "muse", "codex"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\ncase $1 in --version) echo 1.2.3;; login) echo not signed in >&2; exit 1;; esac\n"), 0755); err != nil {
			t.Fatal(err)
		}
		d := DiscoverCLI(t.Context(), name)
		want := SignInSignedOut
		if name == "muse" {
			want = SignInUnknown
		}
		if !d.Installed() || d.Version != "1.2.3" || d.SignIn != want {
			t.Fatal(d)
		}
	}
}
