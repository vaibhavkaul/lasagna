// Package pidfile keeps a process's id in a file, and signals that process
// later only when it is still the one that wrote it: a pid is reused once
// its process ends, so a stale file can name anything.
package pidfile

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
)

// Write saves pid in the file at path.
func Write(path string, pid int) error {
	return fsutil.WriteFile(path, []byte(strconv.Itoa(pid)+"\n"), 0o600)
}

// Read is the pid in the file at path. ok is false when there is no file
// or it doesn't hold a pid above 1.
func Read(path string) (pid int, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return 0, false
	}
	return pid, true
}

// Signal sends sig to the process the file at path names, when it runs
// and its command line holds every string in mustContain, and returns
// that process. It returns nil when there is no such process, the pid is
// this process's own, or the signal fails.
func Signal(path string, sig syscall.Signal, mustContain ...string) *os.Process {
	pid, ok := Read(path)
	if !ok || pid == os.Getpid() {
		return nil
	}
	cmd, ok := Command(pid)
	if !ok {
		return nil
	}
	for _, s := range mustContain {
		if !strings.Contains(cmd, s) {
			return nil
		}
	}
	p, err := os.FindProcess(pid)
	if err != nil || p.Signal(sig) != nil {
		return nil
	}
	return p
}

// Command is the command line process pid runs, from /proc where there is
// one (a cloud box may have no ps), else from ps. ok is false when the
// process doesn't exist.
func Command(pid int) (string, bool) {
	if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline"); err == nil {
		return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " ")), true
	}
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}
