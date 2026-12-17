// Package gitdiff reads what a work changed in one of its worktrees:
// everything on its branch since the branch it started from, committed or
// not, as files and hunks a client can show.
package gitdiff

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Limits that keep an answer small: the lines one file and one repo
// show, and the new files read that git doesn't track yet.
var (
	MaxFileLines  = 3000
	MaxRepoLines  = 20000
	MaxNewFiles   = 200
	MaxNewFileLen = 256 << 10
)

// Repo reads the changes in the worktree at dir, against the first base
// that exists: origin's default branch, then origin/main, origin/master,
// main and master.
func Repo(name, dir, branch string) api.RepoDiff {
	d := api.RepoDiff{Repo: name, Branch: branch, Files: []api.FileDiff{}}
	base := Base(dir)
	if base == "" {
		d.Error = "no main or master branch to compare with"
		return d
	}
	d.Base = base
	mb, err := git(dir, "merge-base", "HEAD", base)
	if err != nil {
		d.Error = "no common history with " + base
		return d
	}
	mb = strings.TrimSpace(mb)
	room := MaxRepoLines
	err = gitRead(dir, func(r io.Reader) error {
		var err error
		d.Files, err = Parse(r, &room)
		return err
	}, "-c", "core.quotepath=off", "diff", "--no-color", "--no-ext-diff", "-M", mb)
	if err != nil {
		d.Files = []api.FileDiff{}
		d.Error = "git diff: " + err.Error()
		return d
	}
	d.Truncated = room <= 0
	if out, err := git(dir, "ls-files", "--others", "--exclude-standard", "-z"); err == nil {
		for i, path := range strings.Split(strings.TrimRight(out, "\x00"), "\x00") {
			if path == "" {
				continue
			}
			if i >= MaxNewFiles {
				d.Truncated = true
				break
			}
			d.Files = append(d.Files, newFile(dir, path, &room))
		}
	}
	for _, f := range d.Files {
		d.Added += f.Added
		d.Removed += f.Removed
		if f.Truncated {
			d.Truncated = true
		}
	}
	if out, err := git(dir, "status", "--porcelain=v1", "-z"); err == nil {
		for _, e := range strings.Split(out, "\x00") {
			// A rename's entry is followed by its old path, which has no
			// status of its own.
			if len(e) > 3 && e[2] == ' ' {
				d.Uncommitted++
			}
		}
	}
	upstream := "@{upstream}"
	if _, err := git(dir, "rev-parse", "--verify", "--quiet", upstream); err != nil {
		upstream = mb
	}
	if out, err := git(dir, "rev-list", "--count", upstream+"..HEAD"); err == nil {
		d.Unpushed, _ = strconv.Atoi(strings.TrimSpace(out))
	}
	return d
}

// Base is the branch the work's branch is compared with, or "" when the
// repo has none of the usual ones.
func Base(dir string) string {
	var bases []string
	if out, err := git(dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		bases = append(bases, strings.TrimSpace(out))
	}
	bases = append(bases, "origin/main", "origin/master", "main", "master")
	for _, b := range bases {
		if b == "" {
			continue
		}
		if _, err := git(dir, "rev-parse", "--verify", "--quiet", b+"^{commit}"); err == nil {
			return b
		}
	}
	return ""
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// Parse reads a unified diff as git writes it into files, a line at a
// time, so a huge diff never sits in memory whole. room is how many more
// lines may be kept across files; each line kept uses one, and once it
// runs out the rest are counted but not kept.
func Parse(patch io.Reader, room *int) ([]api.FileDiff, error) {
	files := []api.FileDiff{}
	var f *api.FileDiff
	var h *api.DiffHunk
	kept := 0
	done := func() {
		if f != nil {
			files = append(files, *f)
		}
		f, h, kept = nil, nil, 0
	}
	br := bufio.NewReader(patch)
	for {
		l, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, err
		}
		if err == io.EOF && l == "" {
			break
		}
		l = strings.TrimSuffix(l, "\n")
		switch {
		case strings.HasPrefix(l, "diff --git "):
			done()
			f = &api.FileDiff{Status: "modified", Hunks: []api.DiffHunk{}}
			// Kept in case the file has no ---/+++ lines (binary, mode
			// only): the half after " b/".
			rest := strings.TrimPrefix(l, "diff --git ")
			if i := strings.LastIndex(rest, " b/"); i >= 0 {
				f.Path = rest[i+3:]
			}
		case f == nil:
		case h == nil && strings.HasPrefix(l, "new file mode"):
			f.Status = "added"
		case h == nil && strings.HasPrefix(l, "deleted file mode"):
			f.Status = "deleted"
		case h == nil && strings.HasPrefix(l, "rename from "):
			f.Status, f.From = "renamed", strings.TrimPrefix(l, "rename from ")
		case h == nil && strings.HasPrefix(l, "rename to "):
			f.Path = strings.TrimPrefix(l, "rename to ")
		case h == nil && strings.HasPrefix(l, "Binary files "):
			f.Binary = true
		case h == nil && strings.HasPrefix(l, "--- "):
			if p := strings.TrimPrefix(l, "--- "); p != "/dev/null" && f.Status == "deleted" {
				f.Path = strings.TrimPrefix(p, "a/")
			}
		case h == nil && strings.HasPrefix(l, "+++ "):
			if p := strings.TrimPrefix(l, "+++ "); p != "/dev/null" {
				f.Path = strings.TrimPrefix(p, "b/")
			}
		case strings.HasPrefix(l, "@@"):
			m := hunkHeader.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			old, _ := strconv.Atoi(m[1])
			nu, _ := strconv.Atoi(m[2])
			if kept >= MaxFileLines || *room <= 0 {
				f.Truncated = true
				h = &api.DiffHunk{} // counted, not kept
				continue
			}
			f.Hunks = append(f.Hunks, api.DiffHunk{Header: l, OldStart: old, NewStart: nu, Lines: []string{}})
			h = &f.Hunks[len(f.Hunks)-1]
		case h != nil && l != "" && (l[0] == '+' || l[0] == '-' || l[0] == ' ' || l[0] == '\\'):
			if l[0] == '\\' {
				continue // "\ No newline at end of file"
			}
			switch l[0] {
			case '+':
				f.Added++
			case '-':
				f.Removed++
			}
			if f.Truncated || h.Header == "" {
				continue
			}
			if kept >= MaxFileLines || *room <= 0 {
				f.Truncated = true
				continue
			}
			h.Lines = append(h.Lines, l)
			kept++
			*room--
		}
	}
	done()
	return files, nil
}

// newFile reads a file git doesn't track yet as a diff that adds it.
func newFile(dir, path string, room *int) api.FileDiff {
	f := api.FileDiff{Path: path, Status: "added", Hunks: []api.DiffHunk{}}
	b, err := readHead(filepath.Join(dir, path), MaxNewFileLen+1)
	if err != nil {
		return f
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		f.Binary = true
		return f
	}
	if len(b) > MaxNewFileLen {
		b = b[:MaxNewFileLen]
		f.Truncated = true
	}
	text := strings.TrimSuffix(string(b), "\n")
	if text == "" {
		return f
	}
	lines := strings.Split(text, "\n")
	f.Added = len(lines)
	h := api.DiffHunk{Header: fmt.Sprintf("@@ -0,0 +1,%d @@", len(lines)), NewStart: 1, Lines: []string{}}
	for _, l := range lines {
		if len(h.Lines) >= MaxFileLines || *room <= 0 {
			f.Truncated = true
			break
		}
		h.Lines = append(h.Lines, "+"+l)
		*room--
	}
	f.Hunks = append(f.Hunks, h)
	return f
}

func readHead(path string, n int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, int64(n)))
}

// gitTimeout bounds one git command, so a diff of a huge or wedged repo
// can't hold its caller forever.
const gitTimeout = time.Minute

// gitRead runs git and hands its output to read as it comes.
func gitRead(dir string, read func(io.Reader) error, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	rerr := read(out)
	// Whatever read left is drained, so git doesn't block on a full pipe.
	_, _ = io.Copy(io.Discard, out)
	if err := cmd.Wait(); err != nil {
		if msg := strings.TrimSpace(errOut.String()); msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return err
	}
	return rerr
}

func git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(errOut.String()); msg != "" {
			return out.String(), fmt.Errorf("%s", msg)
		}
		return out.String(), err
	}
	return out.String(), nil
}
