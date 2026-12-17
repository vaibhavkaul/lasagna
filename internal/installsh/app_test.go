package installsh

import (
	"archive/zip"
	"bytes"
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

// installApp runs install.sh against a release with the binary and, when
// sum isn't "none", Lasagna.app.zip listed in checksums.txt with that sum
// ("" for its real one). It returns the output and the app folder.
func installApp(t *testing.T, sum string, env ...string) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("unzip"); err != nil {
		if _, err := exec.LookPath("ditto"); err != nil {
			t.Skip("no unzip or ditto")
		}
	}
	arch := map[string]string{"arm64": "arm64", "amd64": "amd64"}[runtime.GOARCH]
	asset := "lasagna-" + runtime.GOOS + "-" + arch
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.Create("Lasagna.app/Contents/Info.plist")
	_, _ = w.Write([]byte("<plist/>"))
	_ = z.Close()
	app := buf.Bytes()
	h := sha256.Sum256(app)
	real := hex.EncodeToString(h[:])
	sums := sumOf(fakeLasagna) + "  " + asset + "\n"
	switch sum {
	case "none":
	case "":
		sums += real + "  Lasagna.app.zip\n"
	default:
		sums += sum + "  Lasagna.app.zip\n"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/download/" + asset:
			_, _ = w.Write([]byte(fakeLasagna))
		case "/latest/download/checksums.txt":
			_, _ = w.Write([]byte(sums))
		case "/latest/download/Lasagna.app.zip":
			_, _ = w.Write(app)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	apps := filepath.Join(dir, "Applications")
	// Set up already, so install.sh asks nothing.
	_ = os.MkdirAll(filepath.Join(dir, ".lasagna"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".lasagna", "config.yaml"), []byte("x"), 0o644)
	script, _ := filepath.Abs("../../install.sh")
	cmd := exec.Command("sh", script)
	cmd.Dir = dir
	cmd.Env = append([]string{"HOME=" + dir, "PATH=/usr/bin:/bin", "SHELL=/bin/zsh",
		"LASAGNA_RELEASES_URL=" + srv.URL, "LASAGNA_BIN_DIR=" + filepath.Join(dir, "bin"),
		"LASAGNA_APP_DIR=" + apps}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh: %v\n%s", err, out)
	}
	return string(out), apps
}

func TestInstallPutsTheAppInApplications(t *testing.T) {
	out, apps := installApp(t, "")
	if _, err := os.Stat(filepath.Join(apps, "Lasagna.app", "Contents", "Info.plist")); err != nil {
		t.Fatalf("no app installed:\n%s", out)
	}
	if !strings.Contains(out, "Installed Lasagna.app to "+apps) {
		t.Fatalf("output:\n%s", out)
	}
}

// A broken app download only warns: the CLI is installed all the same.
func TestInstallWarnsWhenTheAppIsBad(t *testing.T) {
	out, apps := installApp(t, strings.Repeat("0", 64))
	if _, err := os.Stat(filepath.Join(apps, "Lasagna.app")); err == nil {
		t.Fatal("installed an app that failed its checksum")
	}
	if !strings.Contains(out, "warning: the Mac app wasn't installed: Lasagna.app.zip doesn't match") ||
		!strings.Contains(out, "Installed lasagna v9.9.9") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestInstallSkipsTheApp(t *testing.T) {
	for name, c := range map[string]struct {
		sum string
		env []string
	}{
		"opted out":       {"", []string{"LASAGNA_NO_APP=1"}},
		"release without": {"none", nil},
	} {
		out, apps := installApp(t, c.sum, c.env...)
		if _, err := os.Stat(apps); err == nil || strings.Contains(out, "Lasagna.app") || strings.Contains(out, "warning") {
			t.Fatalf("%s: output:\n%s", name, out)
		}
	}
}
