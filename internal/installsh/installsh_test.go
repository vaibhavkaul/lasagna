// Package installsh tests install.sh against a fake release server.
package installsh

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeLasagna answers `version`, and records `setup` with the folder it ran
// in and the first line it read, so a test sees setup got the terminal.
const fakeLasagna = `#!/bin/sh
case "$1" in
version) echo "lasagna v9.9.9" ;;
setup) IFS= read -r line || true; echo "setup in $(pwd) read:$line" >> "$MARK" ;;
esac
`

func sumOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func install(t *testing.T, answer *string, prepare ...func(home string)) (string, string) {
	t.Helper()
	arch := map[string]string{"arm64": "arm64", "amd64": "amd64"}[runtime.GOARCH]
	asset := "/latest/download/lasagna-" + runtime.GOOS + "-" + arch
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case asset:
			_, _ = w.Write([]byte(fakeLasagna))
		case "/latest/download/checksums.txt":
			_, _ = w.Write([]byte(sumOf(fakeLasagna) + "  " + strings.TrimPrefix(asset, "/latest/download/") + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	for _, p := range prepare {
		p(dir)
	}
	mark := filepath.Join(dir, "mark")
	work := filepath.Join(dir, "workdir")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	cmd.Dir = work
	cmd.Env = []string{
		"HOME=" + dir, "PATH=/usr/bin:/bin", "SHELL=/bin/zsh", "MARK=" + mark,
		"LASAGNA_RELEASES_URL=" + srv.URL, "LASAGNA_BIN_DIR=" + filepath.Join(dir, "bin"),
	}
	if answer != nil {
		tty := filepath.Join(dir, "tty")
		if err := os.WriteFile(tty, []byte(*answer), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(cmd.Env, "LASAGNA_INSTALL_TTY="+tty)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh: %v\n%s", err, out)
	}
	b, _ := os.ReadFile(mark)
	return string(out), string(b)
}

func TestInstallOffersSetupAtATerminal(t *testing.T) {
	yes := "\nfirst-setup-answer\n"
	out, mark := install(t, &yes)
	if !strings.Contains(out, "Installed lasagna v9.9.9") || !strings.Contains(out, "Run lasagna setup now in") {
		t.Fatalf("output:\n%s", out)
	}
	if !strings.Contains(mark, "/workdir read:first-setup-answer") {
		t.Fatalf("setup didn't run in the current folder with the terminal: %q", mark)
	}
	// ~/.local/bin isn't on this PATH, so the script says how to add it.
	if !strings.Contains(out, "is not on your PATH") || !strings.Contains(out, ".zshrc") {
		t.Fatalf("no PATH guidance:\n%s", out)
	}
}

func TestInstallSkipsSetupWhenDeclinedOrNoTerminal(t *testing.T) {
	no := "n\n"
	for name, answer := range map[string]*string{"declined": &no, "no terminal": nil} {
		out, mark := install(t, answer)
		if mark != "" {
			t.Fatalf("%s: setup ran: %q", name, mark)
		}
		if !strings.Contains(out, "Next: cd into the folder that holds your repos and run: lasagna setup") {
			t.Fatalf("%s: no next step:\n%s", name, out)
		}
	}
}

// With no release to download, the installer says so and fails, instead of
// leaving a bare curl 404.
func TestInstallSaysWhenThereIsNoRelease(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	script, err := filepath.Abs("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "SHELL=/bin/zsh",
		"LASAGNA_RELEASES_URL=" + srv.URL, "LASAGNA_BIN_DIR=" + filepath.Join(dir, "bin")}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("install.sh succeeded with no release:\n%s", out)
	}
	if !strings.Contains(string(out), "no published release has lasagna-") {
		t.Fatalf("no clear message:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "bin", "lasagna")); !os.IsNotExist(err) {
		t.Fatal("a binary was left behind")
	}
}

// A machine that is already set up isn't asked again.
func TestInstallSkipsSetupWhenAlreadySetUp(t *testing.T) {
	yes := "\nfirst-setup-answer\n"
	out, mark := install(t, &yes, func(home string) {
		state := filepath.Join(home, ".lasagna")
		if err := os.MkdirAll(state, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, "config.yaml"), []byte("workdir: /w\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	if mark != "" || strings.Contains(out, "Run lasagna setup now") || !strings.Contains(out, "Already set up") {
		t.Fatalf("setup offered on a set-up machine (mark %q):\n%s", mark, out)
	}
}

// A binary that doesn't match the release's checksums.txt isn't installed.
func TestInstallRefusesABinaryThatDoesntMatch(t *testing.T) {
	arch := map[string]string{"arm64": "arm64", "amd64": "amd64"}[runtime.GOARCH]
	asset := "lasagna-" + runtime.GOOS + "-" + arch
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/download/" + asset:
			_, _ = w.Write([]byte(fakeLasagna))
		case "/latest/download/checksums.txt":
			_, _ = w.Write([]byte(sumOf("something else") + "  " + asset + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	script, _ := filepath.Abs("../../install.sh")
	cmd := exec.Command("sh", script)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "LASAGNA_RELEASES_URL=" + srv.URL, "LASAGNA_BIN_DIR=" + filepath.Join(dir, "bin")}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "doesn't match the release's checksum") {
		t.Fatalf("install.sh: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "bin", "lasagna")); err == nil {
		t.Fatal("installed a binary that failed its checksum")
	}
}
