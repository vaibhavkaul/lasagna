// Package selfupdate is how `lasagna update` replaces Lasagna on this
// machine: it downloads a release into a folder of its own and checks it
// there, and only then swaps the CLI and the Mac app in, each in one
// rename, keeping the versions it replaces to go back to. Nothing in place
// is touched until the new files are whole and match the release's
// checksums.
//
// Layout under the state directory:
//
//	updates/<tag>/   a release downloaded and checked, ready to install
//	previous/        the CLI and app an update replaced, for --revert
package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
	"github.com/vaibhavkaul/lasagna/internal/macapp"
	"github.com/vaibhavkaul/lasagna/internal/release"
)

// Event is one line of `lasagna update --json`: what the update is doing.
type Event struct {
	Stage   string `json:"stage"`
	Version string `json:"version,omitempty"`
	// Done and Total are bytes, while downloading; Total is 0 when the
	// server doesn't say.
	Done    int64  `json:"done,omitempty"`
	Total   int64  `json:"total,omitempty"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Stages, in the order an update goes through them.
const (
	StageChecking    = "checking"
	StageUpToDate    = "up-to-date" // nothing newer: the update ends here
	StageDownloading = "downloading"
	StageVerifying   = "verifying"
	StageReady       = "ready" // downloaded and checked; --download-only ends here
	StageInstalling  = "installing"
	StageRestarting  = "restarting" // the daemon and Lasagna's panes
	// StageRelaunch says the new app waits beside the running one: the
	// app quits, swaps it in and opens again.
	StageRelaunch = "relaunch"
	StageDone     = "done"
	StageError    = "error"
	StageInfo     = "info" // a line of news, such as the release's notes
)

// Paths says where an update reads and writes.
type Paths struct {
	// Home is the state directory: updates/ and previous/ are in it.
	Home string
	// Exe is the CLI binary to replace.
	Exe string
	// AppDir is where Lasagna.app lives; "" leaves the app alone.
	AppDir string
}

func (p Paths) stageDir(tag string) string { return filepath.Join(p.Home, "updates", tag) }

// PreviousDir holds what the last update replaced.
func (p Paths) PreviousDir() string { return filepath.Join(p.Home, "previous") }

// Staged is a release downloaded and checked, ready to install.
type Staged struct {
	Tag string
	CLI string // the binary
	App string // Lasagna.app, or "" when the release has none or the app is left alone
	dir string
}

// manifest is updates/<tag>/ready.json, written last: a folder without it
// is an unfinished download.
type manifest struct {
	Tag string `json:"tag"`
	CLI string `json:"cli_sha256"`
	App bool   `json:"app"`
}

const (
	cliName      = "lasagna"
	manifestName = "ready.json"
	versionName  = "version"
)

// ReadStaged is tag's download when it is complete and its binary still
// matches what was checked.
func ReadStaged(p Paths, tag string) (Staged, bool) {
	dir := p.stageDir(tag)
	b, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return Staged{}, false
	}
	var m manifest
	if json.Unmarshal(b, &m) != nil || m.Tag != tag {
		return Staged{}, false
	}
	st := Staged{Tag: tag, CLI: filepath.Join(dir, cliName), dir: dir}
	if sum, err := fileSum(st.CLI); err != nil || sum != m.CLI {
		return Staged{}, false
	}
	if m.App {
		st.App = filepath.Join(dir, macapp.Name)
		if _, err := os.Stat(filepath.Join(st.App, "Contents", "Info.plist")); err != nil {
			return Staged{}, false
		}
	}
	return st, true
}

// IsStaged reports whether tag is downloaded and ready to install.
func IsStaged(home, tag string) bool {
	if tag == "" {
		return false
	}
	_, ok := ReadStaged(Paths{Home: home}, tag)
	return ok
}

// Prepare downloads tag's CLI (and app, when AppDir is set and the release
// has one) into updates/<tag>, checking each against the release's
// checksums.txt. A download already there is reused.
func Prepare(p Paths, tag string, emit func(Event)) (Staged, error) {
	if st, ok := ReadStaged(p, tag); ok {
		emit(Event{Stage: StageReady, Version: tag, Message: "Already downloaded."})
		return st, nil
	}
	if err := os.MkdirAll(filepath.Join(p.Home, "updates"), 0o700); err != nil {
		return Staged{}, err
	}
	// Older downloads are no use now.
	clean(p, tag)
	tmp, err := os.MkdirTemp(filepath.Join(p.Home, "updates"), ".partial-")
	if err != nil {
		return Staged{}, err
	}
	defer os.RemoveAll(tmp)

	sums, err := release.Checksums(tag)
	if err != nil {
		return Staged{}, err
	}
	asset := release.Asset()
	want, ok := sums[asset]
	if !ok {
		return Staged{}, fmt.Errorf("the release's checksums.txt has no %s", asset)
	}
	cli := filepath.Join(tmp, cliName)
	if err := download(tag, asset, want, cli, emit); err != nil {
		return Staged{}, err
	}
	if err := os.Chmod(cli, 0o755); err != nil {
		return Staged{}, err
	}
	m := manifest{Tag: tag, CLI: want}
	if appSum, ok := sums[macapp.Asset]; ok && p.AppDir != "" {
		zip := filepath.Join(tmp, macapp.Asset)
		if err := download(tag, macapp.Asset, appSum, zip, emit); err != nil {
			return Staged{}, err
		}
		if err := macapp.Unzip(zip, tmp); err != nil {
			return Staged{}, err
		}
		_ = os.Remove(zip)
		if _, err := os.Stat(filepath.Join(tmp, macapp.Name, "Contents", "Info.plist")); err != nil {
			return Staged{}, fmt.Errorf("%s holds no %s", macapp.Asset, macapp.Name)
		}
		m.App = true
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(tmp, manifestName), b, 0o600); err != nil {
		return Staged{}, err
	}
	dir := p.stageDir(tag)
	_ = os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		return Staged{}, err
	}
	st, ok := ReadStaged(p, tag)
	if !ok {
		return Staged{}, errors.New("the download went missing")
	}
	emit(Event{Stage: StageReady, Version: tag})
	return st, nil
}

// clean removes downloads of other versions, and unfinished ones.
func clean(p Paths, keep string) {
	entries, _ := os.ReadDir(filepath.Join(p.Home, "updates"))
	for _, e := range entries {
		if e.Name() != keep {
			_ = os.RemoveAll(filepath.Join(p.Home, "updates", e.Name()))
		}
	}
}

// download saves one of tag's files to path, reporting its progress, and
// checks it against want. A file that doesn't match is removed.
func download(tag, name, want, path string, emit func(Event)) error {
	body, total, err := release.Open(release.FileURL(tag, name))
	if err != nil {
		return err
	}
	defer body.Close()
	if total < 0 {
		total = 0
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	pr := &progress{tag: tag, name: name, total: total, emit: emit, h: sha256.New()}
	emit(Event{Stage: StageDownloading, Version: tag, Total: total, Message: name})
	_, err = io.Copy(f, io.TeeReader(body, pr))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return fmt.Errorf("downloading %s: %w", name, err)
	}
	pr.report(true)
	emit(Event{Stage: StageVerifying, Version: tag, Message: name})
	if hex.EncodeToString(pr.h.Sum(nil)) != strings.ToLower(want) {
		os.Remove(path)
		return fmt.Errorf("%s doesn't match the release's checksum; nothing was installed", name)
	}
	return nil
}

// progress hashes what passes and reports it at most ten times a second.
type progress struct {
	tag, name string
	done      int64
	total     int64
	last      time.Time
	emit      func(Event)
	h         hash.Hash
}

func (p *progress) Write(b []byte) (int, error) {
	p.h.Write(b)
	p.done += int64(len(b))
	p.report(false)
	return len(b), nil
}

func (p *progress) report(final bool) {
	if !final && time.Since(p.last) < 100*time.Millisecond {
		return
	}
	p.last = time.Now()
	total := p.total
	if final && total == 0 {
		total = p.done
	}
	p.emit(Event{Stage: StageDownloading, Version: p.tag, Done: p.done, Total: total, Message: p.name})
}

// Result is what Install did with the app.
type Result struct {
	// AppWaiting: the app runs, so the new one waits beside it until it
	// quits (StageRelaunch).
	AppWaiting bool
	// AppInstalled: the app was swapped in.
	AppInstalled bool
	// AppError is why the app wasn't updated; the CLI update stands.
	AppError error
}

// Install swaps a staged release in. It first keeps the CLI and app it
// replaces in previous/ (as version current), then replaces the CLI in one
// rename and the app in two (or stages it beside a running app). Until the
// CLI's rename, nothing in place has changed.
func Install(p Paths, st Staged, current string, emit func(Event)) (Result, error) {
	emit(Event{Stage: StageInstalling, Version: st.Tag, Message: "Keeping " + current + " to go back to"})
	if err := keepPrevious(p, current); err != nil {
		return Result{}, fmt.Errorf("keeping the current version: %w", err)
	}
	emit(Event{Stage: StageInstalling, Version: st.Tag, Message: "Installing the lasagna command"})
	if err := replaceFile(st.CLI, p.Exe); err != nil {
		return Result{}, fmt.Errorf("replacing %s: %w", p.Exe, err)
	}
	var res Result
	if st.App != "" && p.AppDir != "" {
		emit(Event{Stage: StageInstalling, Version: st.Tag, Message: "Installing Lasagna.app"})
		r, err := placeApp(st.App, p.AppDir)
		switch {
		case err != nil:
			res.AppError = err
		case r == macapp.Waiting:
			res.AppWaiting = true
		default:
			res.AppInstalled = true
		}
	}
	_ = os.RemoveAll(st.dir)
	return res, nil
}

// replaceFile copies src next to dst and renames it over dst, so dst is
// always either the old file or the new one.
func replaceFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return fsutil.WriteReader(dst, in, 0o755)
}

// placeApp copies a staged app into a folder on dir's volume, then hands
// it to macapp.Place.
func placeApp(app, dir string) (macapp.Result, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.MkdirTemp(dir, ".lasagna-app-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	got := filepath.Join(tmp, macapp.Name)
	if err := macapp.Copy(app, got); err != nil {
		return 0, err
	}
	return macapp.Place(got, dir)
}

// keepPrevious copies the CLI and app in place into previous/, replacing
// what was there only once the copy is whole.
func keepPrevious(p Paths, current string) error {
	if err := os.MkdirAll(p.Home, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(p.Home, ".previous-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := copyFile(p.Exe, filepath.Join(tmp, cliName)); err != nil {
		return err
	}
	if p.AppDir != "" {
		app := filepath.Join(p.AppDir, macapp.Name)
		if _, err := os.Stat(filepath.Join(app, "Contents", "Info.plist")); err == nil {
			if err := macapp.Copy(app, filepath.Join(tmp, macapp.Name)); err != nil {
				return err
			}
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, versionName), []byte(current+"\n"), 0o600); err != nil {
		return err
	}
	_ = os.RemoveAll(p.PreviousDir())
	return os.Rename(tmp, p.PreviousDir())
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Previous is the version an update replaced and kept, or "" when there is
// none to go back to.
func Previous(home string) string {
	dir := Paths{Home: home}.PreviousDir()
	b, err := os.ReadFile(filepath.Join(dir, versionName))
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, cliName)); err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// StagePrevious turns previous/ into a staged release, to Install the same
// way as a download (which keeps what it replaces in previous/ again, so a
// revert can be reverted).
func StagePrevious(p Paths) (Staged, error) {
	tag := Previous(p.Home)
	if tag == "" {
		return Staged{}, errors.New("there's no previous version to go back to")
	}
	dir := p.PreviousDir()
	sum, err := fileSum(filepath.Join(dir, cliName))
	if err != nil {
		return Staged{}, err
	}
	_, appErr := os.Stat(filepath.Join(dir, macapp.Name, "Contents", "Info.plist"))
	m := manifest{Tag: tag, CLI: sum, App: appErr == nil && p.AppDir != ""}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, manifestName), b, 0o600); err != nil {
		return Staged{}, err
	}
	if err := os.MkdirAll(filepath.Join(p.Home, "updates"), 0o700); err != nil {
		return Staged{}, err
	}
	stage := p.stageDir(tag)
	_ = os.RemoveAll(stage)
	if err := os.Rename(dir, stage); err != nil {
		return Staged{}, err
	}
	st, ok := ReadStaged(p, tag)
	if !ok {
		return Staged{}, errors.New("the previous version is incomplete")
	}
	return st, nil
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Revert installs the version previous/ holds in place of current, the same
// way as an update. If it fails, previous/ is left as it was.
func Revert(p Paths, current string, emit func(Event)) (Staged, Result, error) {
	st, err := StagePrevious(p)
	if err != nil {
		return Staged{}, Result{}, err
	}
	res, err := Install(p, st, current, emit)
	if err != nil {
		if _, statErr := os.Stat(p.PreviousDir()); errors.Is(statErr, os.ErrNotExist) {
			_ = os.Rename(st.dir, p.PreviousDir())
		}
		return st, res, err
	}
	return st, res, nil
}
