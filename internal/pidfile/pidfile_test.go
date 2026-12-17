package pidfile

import (
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// A process is signalled only when its command line matches: the file may
// name a pid that something else now has.
func TestSignalChecksTheCommand(t *testing.T) {
	c := exec.Command("sleep", "30")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Process.Kill()
	path := filepath.Join(t.TempDir(), "x.pid")
	if err := Write(path, c.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if p := Signal(path, syscall.SIGTERM, "lasagna"); p != nil {
		t.Fatal("signalled a process that isn't lasagna's")
	}
	if p := Signal(path, syscall.SIGTERM, "sleep", "30"); p == nil {
		t.Fatal("didn't signal the matching process")
	}
	if err := c.Wait(); err == nil {
		t.Fatal("sleep wasn't stopped")
	}
}
