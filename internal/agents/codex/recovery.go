package codex

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// LiveSession only considers files open for writing by this pane's process.
// Never infer a thread from the newest file or a matching directory alone.
func LiveSession(home, folder string, pid int) string {
	if pid <= 0 {
		return ""
	}
	return leadSession(home, folder, writableFiles(pid))
}

func leadSession(home, folder string, files []string) string {
	root, err := filepath.EvalSymlinks(filepath.Join(codexStateDir(home), "sessions"))
	if err != nil {
		return ""
	}
	work, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return ""
	}
	var lead string
	for _, path := range files {
		if !strings.HasPrefix(path, root+string(filepath.Separator)) || !strings.HasPrefix(filepath.Base(path), "rollout-") || !strings.HasSuffix(path, ".jsonl") {
			continue
		}
		// An unreadable or partially written header might be another lead.
		// Wait for the next check instead of guessing.
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			return ""
		}
		head, err := readHeader(path)
		if err != nil || head.Type != "session_meta" {
			return ""
		}
		m := head.Payload
		// The CLI inherits the originator when Lasagna is launched from Codex
		// Desktop. Source, pane PID, work folder and rollout identity still
		// have to identify this pane's CLI lead.
		if m.Parent != "" || m.Source != "cli" || (m.Originator != "codex-tui" && m.Originator != "Codex Desktop") {
			continue
		}
		cwd, err := filepath.EvalSymlinks(m.CWD)
		if err != nil || cwd != work || (lead != "" && lead != m.ID) {
			return ""
		}
		// Require the exact same file that Chat will open for this ID.
		verified, err := TranscriptPath(home, m.ID)
		if err != nil {
			return ""
		}
		real, err := filepath.EvalSymlinks(verified)
		if err != nil || real != path {
			return ""
		}
		lead = m.ID
	}
	return lead
}

func writableFiles(pid int) []string {
	var files []string
	switch runtime.GOOS {
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", strconv.Itoa(pid), "-F0an").Output()
		if err != nil {
			return nil
		}
		// NUL-separated fields. Newlines are valid in filenames.
		var writable bool
		for _, field := range bytes.Split(out, []byte{0}) {
			switch {
			case bytes.HasPrefix(field, []byte("\nf")):
				writable = false
			case string(field) == "aw", string(field) == "au":
				writable = true
			case writable && len(field) > 1 && field[0] == 'n':
				files = append(files, string(field[1:]))
			}
		}
	case "linux":
		base := fmt.Sprintf("/proc/%d/", pid)
		fds, _ := os.ReadDir(base + "fd")
		for _, fd := range fds {
			path, err := os.Readlink(base + "fd/" + fd.Name())
			if err != nil || !strings.HasSuffix(path, ".jsonl") {
				continue
			}
			info, err := os.ReadFile(base + "fdinfo/" + fd.Name())
			if err != nil {
				return nil
			}
			for _, line := range strings.Split(string(info), "\n") {
				if flags, ok := strings.CutPrefix(line, "flags:"); ok {
					mode, err := strconv.ParseUint(strings.TrimSpace(flags), 8, 64)
					if err != nil {
						return nil
					}
					if mode&uint64(os.O_WRONLY|os.O_RDWR) != 0 {
						files = append(files, path)
					}
				}
			}
		}
	}
	return files
}
