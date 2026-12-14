// Package release finds Lasagna's latest release and downloads its binary
// for this machine, checked against the release's checksums.
package release

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Release is one published version.
type Release struct {
	Tag        string `json:"tag_name"`
	Name       string `json:"name"`
	Body       string `json:"body"`
	URL        string `json:"html_url"`
	Prerelease bool   `json:"prerelease"`
	Draft      bool   `json:"draft"`
	Published  string `json:"published_at"`
}

// Update channels: stable takes full releases only, beta pre-releases too.
const (
	ChannelStable = "stable"
	ChannelBeta   = "beta"
)

// NormalizeChannel is a channel's name, stable for anything unknown.
func NormalizeChannel(c string) string {
	if strings.EqualFold(strings.TrimSpace(c), ChannelBeta) {
		return ChannelBeta
	}
	return ChannelStable
}

// ListURL is where the releases are listed, newest first:
// $LASAGNA_RELEASE_LIST_API, else GitHub's API.
func ListURL() string {
	if u := os.Getenv("LASAGNA_RELEASE_LIST_API"); u != "" {
		return u
	}
	return "https://api.github.com/repos/vaibhavkaul/lasagna/releases?per_page=30"
}

// DownloadsURL is where release files are: $LASAGNA_RELEASES_URL (as
// install.sh reads it), else GitHub's release pages.
func DownloadsURL() string {
	if u := os.Getenv("LASAGNA_RELEASES_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "https://github.com/vaibhavkaul/lasagna/releases"
}

var client = &http.Client{Timeout: 60 * time.Second}

// Latest describes the latest full release.
func Latest() (Release, error) { return LatestOn(ChannelStable) }

// LatestOn describes the newest release on a channel.
func LatestOn(channel string) (Release, error) {
	rs, err := List()
	if err != nil {
		return Release{}, err
	}
	r, ok := Pick(rs, channel)
	if !ok {
		return Release{}, errors.New("no release found")
	}
	return r, nil
}

// List reads the published releases.
func List() ([]Release, error) { return ListFrom(ListURL()) }

// ListFrom reads the releases GitHub's API lists at url: Lasagna's, or
// another project's.
func ListFrom(url string) ([]Release, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("looking up the latest release: %s", resp.Status)
	}
	var rs []Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&rs); err != nil {
		return nil, fmt.Errorf("reading the releases: %w", err)
	}
	return rs, nil
}

// Pick is the newest release a channel takes: never a draft or a tag that
// isn't a version, and a pre-release only on beta.
func Pick(rs []Release, channel string) (Release, bool) {
	beta := NormalizeChannel(channel) == ChannelBeta
	var best Release
	found := false
	for _, r := range rs {
		if r.Draft || r.Tag == "" || (r.Prerelease && !beta) {
			continue
		}
		if _, ok := Parse(r.Tag); !ok {
			continue
		}
		if !found {
			best, found = r, true
			continue
		}
		if newer, _ := Newer(r.Tag, best.Tag); newer {
			best = r
		}
	}
	return best, found
}

// Parse reads a version like v1.2.3 (the v is optional), with or without a
// pre-release suffix (v1.2.3-beta.1). ok is false for anything else, such
// as "dev".
func Parse(v string) (parts [3]int, ok bool) {
	v, _ = split(v)
	fields := strings.Split(v, ".")
	if len(fields) != 3 {
		return parts, false
	}
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}

// split parts a version into its numbers and its pre-release suffix.
func split(v string) (core, pre string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	core, pre, _ = strings.Cut(v, "-")
	return core, pre
}

// Newer reports whether version a is newer than b. ok is false when either
// isn't a version. A pre-release comes before its release: v1.2.0-beta.2
// is newer than v1.2.0-beta.1 and older than v1.2.0.
func Newer(a, b string) (newer, ok bool) {
	pa, oka := Parse(a)
	pb, okb := Parse(b)
	if !oka || !okb {
		return false, false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i], true
		}
	}
	_, xa := split(a)
	_, xb := split(b)
	switch {
	case xa == xb:
		return false, true
	case xa == "":
		return true, true
	case xb == "":
		return false, true
	}
	return comparePre(xa, xb) > 0, true
}

// comparePre orders pre-release suffixes field by field, numbers as
// numbers.
func comparePre(a, b string) int {
	fa, fb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(fa) && i < len(fb); i++ {
		na, ea := strconv.Atoi(fa[i])
		nb, eb := strconv.Atoi(fb[i])
		switch {
		case ea == nil && eb == nil && na != nb:
			if na > nb {
				return 1
			}
			return -1
		case (ea != nil || eb != nil) && fa[i] != fb[i]:
			return strings.Compare(fa[i], fb[i])
		}
	}
	return len(fa) - len(fb)
}

// Asset is the binary's file name for this machine.
func Asset() string { return "lasagna-" + runtime.GOOS + "-" + runtime.GOARCH }

// Download fetches tag's binary for this machine into a new file in dir,
// checks it against the release's checksums.txt and makes it executable.
// It returns the file's path; the caller moves it into place.
func Download(tag, dir string) (string, error) {
	base := DownloadsURL() + "/download/" + tag + "/"
	sums, err := fetch(base + "checksums.txt")
	if err != nil {
		return "", err
	}
	want, err := sumFor(sums, Asset())
	if err != nil {
		return "", err
	}
	bin, err := fetch(base + Asset())
	if err != nil {
		return "", err
	}
	got := sha256.Sum256(bin)
	if hex.EncodeToString(got[:]) != want {
		return "", fmt.Errorf("%s doesn't match the release's checksum; not installing it", Asset())
	}
	f, err := os.CreateTemp(dir, ".lasagna-update-*")
	if err != nil {
		return "", err
	}
	if _, err := f.Write(bin); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	if err := os.Chmod(f.Name(), 0o755); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// ErrNoAsset means a release has no file of that name.
var ErrNoAsset = errors.New("the release has no such file")

// Fetch downloads one of tag's files, checked against the release's
// checksums.txt. A file the checksums don't list is ErrNoAsset.
func Fetch(tag, name string) ([]byte, error) {
	base := DownloadsURL() + "/download/" + tag + "/"
	sums, err := fetch(base + "checksums.txt")
	if err != nil {
		return nil, err
	}
	want, err := sumFor(sums, name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, ErrNoAsset)
	}
	data, err := fetch(base + name)
	if err != nil {
		return nil, err
	}
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != want {
		return nil, fmt.Errorf("%s doesn't match the release's checksum; not installing it", name)
	}
	return data, nil
}

// Checksums reads tag's checksums.txt as file name -> SHA-256.
func Checksums(tag string) (map[string]string, error) {
	data, err := fetch(FileURL(tag, "checksums.txt"))
	if err != nil {
		return nil, err
	}
	sums := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 {
			sums[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	return sums, nil
}

// FileURL is where one of tag's files is downloaded from.
func FileURL(tag, name string) string { return DownloadsURL() + "/download/" + tag + "/" + name }

// downloads has no overall timeout: an app on a slow line takes a while.
var downloads = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	ResponseHeaderTimeout: 60 * time.Second,
	IdleConnTimeout:       30 * time.Second,
}}

// Open starts downloading url and returns its body and size (-1 when the
// server doesn't say).
func Open(url string) (io.ReadCloser, int64, error) {
	resp, err := downloads.Get(url)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, 0, fmt.Errorf("downloading %s: %s", url, resp.Status)
	}
	return resp.Body, resp.ContentLength, nil
}

func fetch(url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 256<<20))
}

// sumFor finds name's SHA-256 in a checksums.txt (`<hex>  <name>` lines).
func sumFor(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("the release's checksums.txt has no %s", name)
}

// Executable is the running binary's real path, links resolved, so a
// replacement lands on the file and not on a link to it.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}
