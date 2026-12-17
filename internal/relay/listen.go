//go:build unix

package relay

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/vaibhavkaul/lasagna/internal/pidfile"
	"golang.org/x/sys/unix"
)

// Listen binds addr so that a newer relay can bind it too: when the Mac
// renews the box's ssh login it starts a second relay before the first
// one's session ends. The newer one then asks the older one, named in
// pidFile, to stop taking connections (SIGUSR1), and the older one keeps
// what it has open until its session ends.
//
// addr is host:port, bound with SO_REUSEPORT, or unix:PATH, a socket in a
// folder only this user may enter: the newer relay replaces the older
// one's socket file, and no relay removes the file when it stops (it may
// be a newer one's by then).
func Listen(addr, pidFile string) (net.Listener, error) {
	var ln net.Listener
	var err error
	if path, ok := strings.CutPrefix(addr, "unix:"); ok {
		ln, err = listenUnix(path)
	} else {
		ln, err = listenTCP(addr)
	}
	if err != nil {
		return nil, err
	}
	if pidFile != "" {
		pidfile.Signal(pidFile, syscall.SIGUSR1, "lasagna", "relay")
		_ = pidfile.Write(pidFile, os.Getpid())
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGUSR1)
		go func() {
			<-ch
			_ = ln.Close()
		}()
	}
	return ln, nil
}

func listenUnix(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, fmt.Errorf("%s is open to other users and can't be closed: %w", dir, err)
		}
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	return ln, nil
}

func listenTCP(addr string) (net.Listener, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	return lc.Listen(context.Background(), "tcp", addr)
}
