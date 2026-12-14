package helpers

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/release"
)

// brigade's releases, how it was installed, and updating it. Its README
// (github.com/sddamico/brigade) gives three ways to install it: mise
// (`mise use -g github:sddamico/brigade`), a release download, or
// `cargo install --git ... --tag v<version>`. It has no Homebrew formula
// (Homebrew's brigade-cli is another project) and no crate on crates.io.

// BrigadeRepo is where brigade is published.
const BrigadeRepo = "github.com/sddamico/brigade"

// Install methods.
const (
	MethodMise   = "mise"
	MethodCargo  = "cargo"
	MethodManual = "manual"
)

// BrigadeReleasesURL lists brigade's releases, newest first:
// $LASAGNA_BRIGADE_RELEASES_API, else GitHub's API.
func BrigadeReleasesURL() string {
	if u := os.Getenv("LASAGNA_BRIGADE_RELEASES_API"); u != "" {
		return u
	}
	return "https://api.github.com/repos/sddamico/brigade/releases?per_page=30"
}

// Release is one of brigade's full releases.
type Release struct {
	Version string `json:"version"`
	Body    string `json:"body,omitempty"`
	URL     string `json:"url,omitempty"`
}

// BrigadeReleases reads brigade's full releases from url, newest first:
// no drafts, pre-releases or tags that aren't versions.
func BrigadeReleases(url string) ([]Release, error) {
	rs, err := release.ListFrom(url)
	if err != nil {
		return nil, err
	}
	var out []Release
	for _, r := range rs {
		if r.Draft || r.Prerelease {
			continue
		}
		if _, ok := release.Parse(r.Tag); !ok {
			continue
		}
		out = append(out, Release{Version: strings.TrimPrefix(r.Tag, "v"), Body: strings.TrimSpace(r.Body), URL: r.URL})
	}
	sort.SliceStable(out, func(i, j int) bool { n, _ := release.Newer(out[i].Version, out[j].Version); return n })
	return out, nil
}

// LatestFor is the newest of rs (newest first) against the installed
// version, with the notes of every release after it. ok is false when
// there is no release or installed isn't a version.
func LatestFor(rs []Release, installed string) (api.HelperLatest, bool) {
	if len(rs) == 0 {
		return api.HelperLatest{}, false
	}
	newer, ok := release.Newer(rs[0].Version, installed)
	if !ok {
		return api.HelperLatest{}, false
	}
	l := api.HelperLatest{Version: rs[0].Version, Newer: newer, URL: rs[0].URL}
	for _, r := range rs {
		if n, _ := release.Newer(r.Version, installed); !n {
			break
		}
		l.Notes = append(l.Notes, api.HelperReleaseNote{Version: r.Version, Body: r.Body})
	}
	return l, true
}

// BrigadePath is the brigade to run: the first on PATH, except that a
// version's own folder under mise's installs gives way to mise's shim.
// A shell where mise activated a version puts that folder on PATH, and a
// daemon started from it would keep running that version after an update;
// the shim runs whichever version mise's config says.
func (f Finder) BrigadePath() string {
	p, err := f.LookPath(Brigade)
	if err != nil {
		return ""
	}
	if i := strings.Index(p, "/mise/installs/"); i >= 0 {
		shim := filepath.Join(p[:i], "mise", "shims", Brigade)
		if f.executable(shim) {
			return shim
		}
	}
	return p
}

func (f Finder) executable(p string) bool {
	if f.Executable != nil {
		return f.Executable(p)
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// MethodOf tells how the brigade at path (and its real path, after
// symlinks) was installed: under mise's folders, under cargo's bin, or
// any other way, which Lasagna can't update by itself.
func MethodOf(path, real, home, cargoHome string) string {
	if cargoHome == "" {
		cargoHome = filepath.Join(home, ".cargo")
	}
	for _, p := range []string{path, real} {
		switch {
		case p == "":
		case strings.Contains(p, "/mise/installs/") || strings.Contains(p, "/mise/shims/"):
			return MethodMise
		case filepath.Dir(p) == filepath.Join(cargoHome, "bin"):
			return MethodCargo
		}
	}
	return MethodManual
}

// UpdateCommand is the command that installs version (like "0.20.0") the
// way method says; for a manual install it downloads the release over
// the binary at path.
func UpdateCommand(method, path, version string) string {
	switch method {
	case MethodMise:
		return "mise use -g github:sddamico/brigade@" + version
	case MethodCargo:
		return "cargo install --git https://" + BrigadeRepo + " --tag v" + version + " --force"
	}
	asset := fmt.Sprintf("brigade-v%s-%s.tar.gz", version, target())
	return fmt.Sprintf("curl -fsSL https://%s/releases/download/v%s/%s | tar -xz -C %s brigade",
		BrigadeRepo, version, asset, shellQuote(filepath.Dir(path)))
}

// target is brigade's name for this machine in its release files.
func target() string {
	arch := "x86_64"
	if runtime.GOARCH == "arm64" {
		arch = "aarch64"
	}
	if runtime.GOOS == "darwin" {
		return arch + "-apple-darwin"
	}
	return arch + "-unknown-linux-musl"
}

func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " '\"\\$`!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Install is how the brigade at path was installed and the command that
// updates it to version; auto says Lasagna runs that command itself.
func (f Finder) Install(path, version string) (method, command string, auto bool) {
	real := path
	if r, err := filepath.EvalSymlinks(path); err == nil {
		real = r
	}
	method = MethodOf(path, real, f.Home, os.Getenv("CARGO_HOME"))
	return method, UpdateCommand(method, path, version), method != MethodManual
}

// Upgrade installs version of the brigade at path with mise or cargo, in
// the home folder (so no project's mise config applies), and returns the
// command's output. A manual install isn't run.
func (f Finder) Upgrade(ctx context.Context, path, version string) ([]byte, error) {
	method, _, auto := f.Install(path, version)
	if !auto {
		return nil, fmt.Errorf("lasagna can't update a brigade installed by hand")
	}
	switch method {
	case MethodMise:
		return f.Exec(ctx, f.Home, f.tool("mise", path), "use", "-g", "github:sddamico/brigade@"+version)
	default:
		return f.Exec(ctx, f.Home, f.tool("cargo", path), "install", "--git", "https://"+BrigadeRepo, "--tag", "v"+version, "--force")
	}
}

// tool finds mise or cargo for an update: a mise shim is a link to mise
// itself, and cargo sits beside what it installed; else PATH.
func (f Finder) tool(name, brigade string) string {
	if name == "mise" && strings.Contains(brigade, "/mise/shims/") {
		if r, err := filepath.EvalSymlinks(brigade); err == nil && filepath.Base(r) == "mise" {
			return r
		}
	}
	if name == "cargo" {
		if p := filepath.Join(filepath.Dir(brigade), "cargo"); f.executable(p) {
			return p
		}
	}
	if p, err := f.LookPath(name); err == nil {
		return p
	}
	return name
}

// execIn runs a command in dir and returns everything it printed.
func execIn(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MISE_YES=1")
	return cmd.CombinedOutput()
}

// Tail is the last n lines of out.
func Tail(out []byte, n int) string {
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
