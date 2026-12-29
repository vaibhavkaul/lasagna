// Package boxlog keeps a copy of what a task's build-box commands print, so
// the app can show what is happening on the box while the agent waits on it.
// `lasagna box exec` writes it on this Mac as the output streams back; the
// daemon serves its end.
package boxlog

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/config"
)

// A command's lines start and end with these, so a reader can find the
// last command and whether it finished.
const (
	startMark = "### lasagna start "
	endMark   = "### lasagna exit "
)

// maxSize is how large a task's log grows before its next command starts
// it over.
const maxSize = 4 << 20

// Path is the log of a task's box commands.
func Path(work string) string {
	return filepath.Join(config.Home(), "box-logs", filepath.Base(work)+".log")
}

// Begin opens a task's log for one command and writes its start.
func Begin(work, command string) (*os.File, error) {
	p := Path(work)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if st, err := os.Stat(p); err == nil && st.Size() > maxSize {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(p, flags, 0o600)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(f, "\n%s%d %s\n", startMark, time.Now().Unix(), strings.ReplaceAll(command, "\n", " "))
	return f, nil
}

// End writes a command's exit code and closes the log.
func End(f *os.File, code int) {
	fmt.Fprintf(f, "\n%s%d %d\n", endMark, time.Now().Unix(), code)
	_ = f.Close()
}

// Last is a task's latest box command: what ran, when, how it ended (nil
// while it runs) and the end of its output.
type Last struct {
	Command string `json:"command,omitempty"`
	Started int64  `json:"started,omitempty"`
	Ended   int64  `json:"ended,omitempty"`
	Exit    *int   `json:"exit,omitempty"`
	Text    string `json:"text"`
}

// Read gives a task's latest command with at most tail bytes of its output.
func Read(work string, tail int64) (Last, error) {
	f, err := os.Open(Path(work))
	if os.IsNotExist(err) {
		return Last{}, nil
	}
	if err != nil {
		return Last{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Last{}, err
	}
	// Read enough to find the latest start in most cases.
	from := st.Size() - tail*4
	if from < 0 {
		from = 0
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return Last{}, err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return Last{}, err
	}
	return parse(string(b), tail), nil
}

func parse(s string, tail int64) Last {
	var out Last
	if i := strings.LastIndex(s, "\n"+startMark); i >= 0 {
		s = s[i+1:]
		line, rest, _ := strings.Cut(s, "\n")
		at, cmd, _ := strings.Cut(strings.TrimPrefix(line, startMark), " ")
		out.Started, _ = strconv.ParseInt(at, 10, 64)
		out.Command = cmd
		s = rest
	}
	if i := strings.LastIndex(s, "\n"+endMark); i >= 0 {
		line, _, _ := strings.Cut(s[i+1+len(endMark):], "\n")
		at, code, _ := strings.Cut(line, " ")
		out.Ended, _ = strconv.ParseInt(at, 10, 64)
		if c, err := strconv.Atoi(strings.TrimSpace(code)); err == nil {
			out.Exit = &c
		}
		s = s[:i]
	}
	if int64(len(s)) > tail {
		s = s[int64(len(s))-tail:]
		if j := strings.IndexByte(s, '\n'); j >= 0 {
			s = s[j+1:]
		}
	}
	out.Text = strings.TrimRight(s, "\n")
	return out
}
