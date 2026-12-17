package daemon

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A work's build output (test reports, logs, compiled files) stays on its
// build box: the sync ignores it. These read-only looks let the agent read
// it there instead of running the command again: read a file, list files,
// search them. Each look wakes the box like a command does, runs one
// fixed script over ssh with every input passed as a quoted argument, and
// is confined to the work's worktrees on the box: a path is mapped to one
// of them here, and the box resolves it (symlinks too) and refuses it when
// it leads anywhere else.

// Caps on what a look returns.
const (
	lookReadLines = 2000      // lines a read returns by default
	lookMaxBytes  = 256 << 10 // bytes any look returns
	lookLineChars = 2000      // characters kept of one long line
	lookFindMax   = 200       // files a find lists by default
	lookGrepMax   = 200       // matches a grep shows by default
	lookHardMax   = 5000      // the most lines or files asked for at once
)

// lookTimeout bounds one look's ssh call.
var lookTimeout = time.Minute

// lookScript runs on the box (POSIX sh). Arguments: op, the number of
// roots, the roots (the work's worktrees, relative to the home folder),
// four op parameters, then the targets. It prints a header (each root's
// real path, and for a read the file's size and NUL count), the line
// "lasagna-data", then what was asked for, already capped. Exit 3: a
// target isn't there; 4: it resolves outside every root; 5: a read of
// something that isn't a file.
const lookScript = `cd "$HOME" || exit 6
export LANG=C.UTF-8 LC_ALL=C.UTF-8
op=$1 n=$2
shift 2
roots=
while [ "$n" -gt 0 ]; do
	if r=$(realpath -- "$1" 2>/dev/null); then
		roots="$roots$r
"
		printf 'root\t%s\t%s\n' "$1" "$r"
	fi
	shift
	n=$((n-1))
done
p1=$1 p2=$2 p3=$3 p4=$4
shift 4
inside() (
	printf '%s' "$roots" | {
		while IFS= read -r r; do
			case "$1/" in "$r"/*) exit 0 ;; esac
		done
		exit 1
	}
)
n=$#
for t in "$@"; do
	real=$(realpath -- "$t" 2>/dev/null) && [ -e "$real" ] || exit 3
	inside "$real" || exit 4
	set -- "$@" "$real"
done
shift "$n"
case $op in
read)
	[ -f "$1" ] || exit 5
	size=$(wc -c < "$1")
	nul=$(head -c 8192 "$1" | LC_ALL=C tr -dc '\000' | wc -c)
	printf 'file\t%s\t%s\n' $size $nul
	echo lasagna-data
	[ "$nul" -gt 0 ] && exit 0
	tail -n "+$p1" "$1" | head -n "$p2" | head -c "$p3"
	;;
find)
	echo lasagna-data
	for t in "$@"; do
		if [ "$p3" -gt 0 ]; then
			find "$t" -name .git -prune -o -type f -name "$p1" -mmin "-$p3" -printf '%T@\t%s\t%p\n'
		else
			find "$t" -name .git -prune -o -type f -name "$p1" -printf '%T@\t%s\t%p\n'
		fi
	done 2>/dev/null | sort -rn | head -n "$p2" | head -c "$p4"
	;;
grep)
	echo lasagna-data
	grep -rHnIEs --exclude-dir=.git --include="$p2" -e "$p1" -- "$@" | head -n "$p3" | head -c "$p4"
	;;
esac
`

// boxRoot is one of a work's worktrees: here, and on its box (relative to
// the box's home folder).
type boxRoot struct {
	repo, local, remote string
}

func boxRoots(w api.Work) []boxRoot {
	var out []boxRoot
	for _, r := range w.Repos {
		if r.Worktree != "" {
			out = append(out, boxRoot{repo: r.Name, local: filepath.Clean(r.Worktree), remote: RemoteDir(w.ID, r.Name)})
		}
	}
	return out
}

// boxTarget maps a path the agent gave to the same place on the box,
// relative to its home folder. The path is relative to a worktree (led by
// the repo's name when the work has more than one), absolute in one of the
// worktrees here, or absolute on the box as a box command printed it
// (…/lasagna/<work>/<repo>/…). Anything that leads out of the worktrees is
// refused; the box checks again once symlinks are resolved.
func boxTarget(workID string, roots []boxRoot, p string) (string, error) {
	if strings.ContainsAny(p, "\x00\n\r") {
		return "", errors.New("the path has a line break or NUL in it")
	}
	if filepath.IsAbs(p) {
		clean := filepath.Clean(p)
		best := -1
		for i, r := range roots {
			if (clean == r.local || strings.HasPrefix(clean, r.local+string(filepath.Separator))) &&
				(best < 0 || len(r.local) > len(roots[best].local)) {
				best = i
			}
		}
		if best >= 0 {
			rel, _ := filepath.Rel(roots[best].local, clean)
			return path.Join(roots[best].remote, filepath.ToSlash(rel)), nil
		}
		marker := "/lasagna/" + workID + "/"
		i := strings.Index(clean+"/", marker)
		if i < 0 {
			return "", fmt.Errorf("%s isn't in one of this work's worktrees", p)
		}
		rel := strings.TrimSuffix((clean + "/")[i+len(marker):], "/")
		return boxRelative(roots, rel, p, true)
	}
	return boxRelative(roots, p, p, false)
}

// boxRelative maps a path relative to a worktree; needRepo says it must
// start with the repo's name.
func boxRelative(roots []boxRoot, rel, orig string, needRepo bool) (string, error) {
	clean := path.Clean(filepath.ToSlash(rel))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%s leads outside this work's worktrees", orig)
	}
	first, rest, _ := strings.Cut(clean, "/")
	for _, r := range roots {
		if r.repo == first {
			return path.Join(r.remote, rest), nil
		}
	}
	if len(roots) == 1 && !needRepo {
		return path.Join(roots[0].remote, clean), nil
	}
	names := make([]string, len(roots))
	for i, r := range roots {
		names[i] = r.repo
	}
	return "", fmt.Errorf("%s: start the path with the repo it's in, one of: %s", orig, strings.Join(names, ", "))
}

// BoxLook reads a file, lists files or searches them on a work's build
// box, as text for the agent.
func (s *Server) BoxLook(ctx context.Context, workID string, req api.BoxLook) (string, error) {
	w, err := s.Store.Get(workID)
	if err != nil {
		return "", err
	}
	if w.BuildBox == nil {
		return "This work has no build box: its commands run on this Mac, so their output is here. Read it with the usual tools.", nil
	}
	roots := boxRoots(w)
	if len(roots) == 0 {
		return "This work has no worktrees yet, so none of it is on its build box.", nil
	}
	clamp := func(v, def int) int {
		if v <= 0 {
			return def
		}
		return min(v, lookHardMax)
	}
	var params [4]string
	switch req.Op {
	case api.BoxRead:
		if req.Path == "" {
			return "", errors.New("say which file to read")
		}
		req.Offset = max(req.Offset, 1)
		req.Limit = clamp(req.Limit, lookReadLines)
		params = [4]string{strconv.Itoa(req.Offset), strconv.Itoa(req.Limit + 1), strconv.Itoa(lookMaxBytes + 1), ""}
	case api.BoxFind:
		req.Max = clamp(req.Max, lookFindMax)
		params = [4]string{cmp.Or(req.Name, "*"), strconv.Itoa(req.Max + 1), strconv.Itoa(max(req.Minutes, 0)), strconv.Itoa(lookMaxBytes + 1)}
	case api.BoxGrep:
		if req.Pattern == "" {
			return "", errors.New("say what to search for")
		}
		req.Max = clamp(req.Max, lookGrepMax)
		params = [4]string{req.Pattern, cmp.Or(req.Glob, "*"), strconv.Itoa(req.Max + 1), strconv.Itoa(lookMaxBytes + 1)}
	default:
		return "", fmt.Errorf("unknown look %q", req.Op)
	}
	var targets []string
	if req.Path == "" {
		for _, r := range roots {
			targets = append(targets, r.remote)
		}
	} else {
		t, err := boxTarget(w.ID, roots, req.Path)
		if err != nil {
			return "", err
		}
		targets = []string{t}
	}

	// The box is readied as for a command (woken, the sync flushed so the
	// sources match this Mac's), and released without waiting on the sync:
	// a look writes nothing.
	var note string
	p, err := s.PrepareBox(ctx, w.ID, false)
	if errors.Is(err, errBoxWaking) {
		note = fmt.Sprintf("Waking %s… (about 30s)\n\n", cmp.Or(w.BuildBox.Name, w.BuildBox.ID))
		p, err = s.PrepareBox(ctx, w.ID, true)
	}
	if err != nil {
		return "", err
	}
	if p.Local {
		return "", fmt.Errorf("build box %s isn't available (%s), so its files can't be read now", cmp.Or(w.BuildBox.Name, w.BuildBox.ID), p.Reason)
	}
	defer s.releaseBox(w, p.Run)

	args := []string{req.Op, strconv.Itoa(len(roots))}
	for _, r := range roots {
		args = append(args, r.remote)
	}
	args = append(args, params[:]...)
	args = append(args, targets...)
	command := "sh -c " + shellQuote(lookScript) + " lasagna-look"
	for _, a := range args {
		command += " " + shellQuote(a)
	}
	lctx, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(lctx, sshProgram, "-F", p.SSHConfig, "-o", "BatchMode=yes", p.Alias, command)
	cmd.Stdout, cmd.Stderr = &capped{buf: &stdout, n: 2 * lookMaxBytes}, &capped{buf: &stderr, n: 4096}
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		shown := cmp.Or(req.Path, "this work's worktrees")
		switch exit.ExitCode() {
		case 3:
			return "", fmt.Errorf("%s: nothing there on the box", shown)
		case 4:
			return "", fmt.Errorf("%s leads outside this work's worktrees on the box", shown)
		case 5:
			return "", fmt.Errorf("%s is a folder, not a file: list it with box_find", shown)
		case 255:
			return "", errors.New("couldn't reach the build box over ssh: " + strings.TrimSpace(stderr.String()))
		}
		return "", fmt.Errorf("looking on the box failed: %s %s", exit, strings.TrimSpace(stderr.String()))
	}
	if err != nil {
		return "", err
	}
	head, data, ok := strings.Cut(stdout.String(), "lasagna-data\n")
	if !ok {
		return "", errors.New("the box gave no answer: " + strings.TrimSpace(stderr.String()))
	}
	lk := lookOut{roots: roots, head: head, data: data}
	var text string
	switch req.Op {
	case api.BoxRead:
		text = lk.read(req.Path, req.Offset, req.Limit)
	case api.BoxFind:
		text = lk.find(req.Max)
	case api.BoxGrep:
		if data == "" && strings.TrimSpace(stderr.String()) != "" {
			return "", errors.New(strings.TrimSpace(stderr.String()))
		}
		text = lk.grep(req.Max)
	}
	return note + text, nil
}

// capped keeps the first n bytes written to it and drops the rest.
type capped struct {
	buf *bytes.Buffer
	n   int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.n - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// lookOut is the box's answer to a look.
type lookOut struct {
	roots []boxRoot
	head  string
	data  string
}

// header returns the fields of the header lines that start with tag.
func (l lookOut) header(tag string) [][]string {
	var out [][]string
	for _, line := range strings.Split(l.head, "\n") {
		f := strings.Split(line, "\t")
		if len(f) > 1 && f[0] == tag {
			out = append(out, f[1:])
		}
	}
	return out
}

// local maps a path on the box (as the box resolved it) back to the
// same place here, so the agent can pass it to another look.
func (l lookOut) local(remote string) string {
	type pair struct{ real, local string }
	var pairs []pair
	for _, f := range l.header("root") {
		if len(f) < 2 {
			continue
		}
		for _, r := range l.roots {
			if r.remote == f[0] {
				pairs = append(pairs, pair{f[1], r.local})
			}
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return len(pairs[i].real) > len(pairs[j].real) })
	for _, p := range pairs {
		if remote == p.real {
			return p.local
		}
		if strings.HasPrefix(remote, p.real+"/") {
			return filepath.Join(p.local, filepath.FromSlash(remote[len(p.real)+1:]))
		}
	}
	return remote
}

// cutData is the data up to the byte cap, ending on a whole line when it
// was cut, and whether it was.
func (l lookOut) cutData() (string, bool) {
	d := l.data
	if len(d) <= lookMaxBytes {
		return d, false
	}
	d = d[:lookMaxBytes]
	if i := strings.LastIndexByte(d, '\n'); i > 0 {
		d = d[:i+1]
	}
	return d, true
}

func lines(d string) []string {
	if d == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(d, "\n"), "\n")
}

func clip(line string, n int) string {
	if len(line) <= n {
		return line
	}
	return line[:n] + " …(line cut)"
}

func (l lookOut) read(name string, offset, limit int) string {
	var size, nul int
	if f := l.header("file"); len(f) > 0 && len(f[0]) >= 2 {
		size, _ = strconv.Atoi(f[0][0])
		nul, _ = strconv.Atoi(f[0][1])
	}
	if nul > 0 {
		return fmt.Sprintf("%s is a binary file (%d bytes), not shown.", name, size)
	}
	d, cut := l.cutData()
	ls := lines(d)
	more := len(ls) > limit
	if more {
		ls = ls[:limit]
	}
	if len(ls) == 0 {
		if size == 0 {
			return name + " is empty."
		}
		return fmt.Sprintf("%s has no lines from line %d on.", name, offset)
	}
	var b strings.Builder
	for i, line := range ls {
		fmt.Fprintf(&b, "%6d\t%s\n", offset+i, clip(line, lookLineChars))
	}
	last := offset + len(ls) - 1
	switch {
	case cut:
		fmt.Fprintf(&b, "\n[Cut at %d KB: showing lines %d-%d of a %d-byte file. Read on with offset=%d.]\n", lookMaxBytes>>10, offset, last, size, last+1)
	case more:
		fmt.Fprintf(&b, "\n[Showing lines %d-%d; the file goes on. Read on with offset=%d.]\n", offset, last, last+1)
	}
	return b.String()
}

func (l lookOut) find(maxFiles int) string {
	d, cut := l.cutData()
	ls := lines(d)
	if len(ls) > maxFiles {
		ls, cut = ls[:maxFiles], true
	}
	if len(ls) == 0 {
		return "No files match."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d files, newest first (modified, bytes, path):\n", len(ls))
	for _, line := range ls {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 {
			continue
		}
		secs, _ := strconv.ParseFloat(f[0], 64)
		when := time.Unix(int64(secs), 0).UTC().Format(time.RFC3339)
		fmt.Fprintf(&b, "%s\t%s\t%s\n", when, f[1], l.local(f[2]))
	}
	if cut {
		fmt.Fprintf(&b, "\n[Showing the newest %d; more match. Narrow it with dir, name or changed_within_minutes, or raise max.]\n", len(ls))
	}
	return b.String()
}

func (l lookOut) grep(maxMatches int) string {
	d, cut := l.cutData()
	ls := lines(d)
	if len(ls) > maxMatches {
		ls, cut = ls[:maxMatches], true
	}
	if len(ls) == 0 {
		return "No matches."
	}
	var b strings.Builder
	for _, line := range ls {
		file, rest, ok := strings.Cut(line, ":")
		if ok {
			line = l.local(file) + ":" + rest
		}
		b.WriteString(clip(line, 500) + "\n")
	}
	if cut {
		fmt.Fprintf(&b, "\n[Showing the first %d matches; there are more. Narrow it with dir or glob, or raise max.]\n", len(ls))
	}
	return b.String()
}

// HTTP: POST /works/{id}/box/look.
func (s *Server) boxLookHandler(w http.ResponseWriter, r *http.Request) {
	var req api.BoxLook
	if err := decode(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	text, err := s.BoxLook(r.Context(), r.PathValue("id"), req)
	if err != nil {
		if _, gerr := s.Store.Get(r.PathValue("id")); gerr != nil {
			reply(w, http.StatusOK, nil, gerr)
			return
		}
		writeJSON(w, http.StatusOK, api.BoxLooked{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, api.BoxLooked{Text: text})
}
