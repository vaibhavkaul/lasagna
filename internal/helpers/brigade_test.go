package helpers

import (
	"errors"
	"strings"
	"testing"
)

// How brigade was installed is told from where it is: mise's installs and
// shims, cargo's bin, and anything else (a Homebrew prefix, a download)
// is by hand.
func TestMethodOf(t *testing.T) {
	home := "/Users/pat"
	for _, tc := range []struct{ path, real, cargoHome, want string }{
		{home + "/.local/share/mise/installs/github-sddamico-brigade/0.18.0/brigade", "", "", MethodMise},
		{home + "/.local/share/mise/shims/brigade", "/opt/homebrew/Cellar/mise/2026.11.0/bin/mise", "", MethodMise},
		{"/usr/local/bin/brigade", home + "/.local/share/mise/installs/github-sddamico-brigade/0.20.0/brigade", "", MethodMise},
		{home + "/.cargo/bin/brigade", "", "", MethodCargo},
		{"/opt/rust/cargo/bin/brigade", "", "/opt/rust/cargo", MethodCargo},
		{"/opt/homebrew/bin/brigade", "", "", MethodManual},
		{home + "/bin/brigade", "", "", MethodManual},
	} {
		if got := MethodOf(tc.path, tc.real, home, tc.cargoHome); got != tc.want {
			t.Errorf("MethodOf(%s, %s) = %s, want %s", tc.path, tc.real, got, tc.want)
		}
	}
	if c := UpdateCommand(MethodManual, "/opt/homebrew/bin/brigade", "0.20.0"); !strings.HasPrefix(c, "curl -fsSL https://github.com/sddamico/brigade/releases/download/v0.20.0/brigade-v0.20.0-") ||
		!strings.HasSuffix(c, " | tar -xz -C /opt/homebrew/bin brigade") {
		t.Errorf("manual command %q", c)
	}
}

// A version's own folder under mise's installs, inherited on PATH from a
// shell where mise activated it, gives way to mise's shim.
func TestBrigadePathPrefersTheMiseShim(t *testing.T) {
	pinned := "/Users/pat/.local/share/mise/installs/github-sddamico-brigade/0.18.0/brigade"
	shim := "/Users/pat/.local/share/mise/shims/brigade"
	exists := map[string]bool{shim: true}
	f := Finder{
		LookPath:   func(string) (string, error) { return pinned, nil },
		Executable: func(p string) bool { return exists[p] },
	}
	if got := f.BrigadePath(); got != shim {
		t.Fatalf("BrigadePath = %s, want the shim", got)
	}
	exists[shim] = false
	if got := f.BrigadePath(); got != pinned {
		t.Fatalf("with no shim, BrigadePath = %s", got)
	}
	f.LookPath = func(string) (string, error) { return "", errors.New("not found") }
	if got := f.BrigadePath(); got != "" {
		t.Fatalf("with no brigade, BrigadePath = %s", got)
	}
}
