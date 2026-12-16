// Package browser opens links in a browser, for `lasagna web open`.
package browser

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Swapped in tests, so no test starts a real browser.
var (
	goos = runtime.GOOS
	// start runs a command without waiting for it.
	start = func(name string, args ...string) error { return exec.Command(name, args...).Start() }
	// chrome reports whether Google Chrome is installed (on a Mac).
	chrome = func() bool {
		home, _ := os.UserHomeDir()
		for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
			if _, err := os.Stat(filepath.Join(dir, "Google Chrome.app")); err == nil {
				return true
			}
		}
		return false
	}
)

// OpenCommand is the command that opens url: Google Chrome on a Mac that
// has it, else the default browser.
func OpenCommand(url string) []string {
	if goos == "darwin" {
		if chrome() {
			return []string{"open", "-a", "Google Chrome", url}
		}
		return []string{"open", url}
	}
	return []string{"xdg-open", url}
}

// Open opens url in a browser.
func Open(url string) error {
	argv := OpenCommand(url)
	return start(argv[0], argv[1:]...)
}
