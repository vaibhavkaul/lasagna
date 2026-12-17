//go:build unix

package relay

import (
	"context"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/vaibhavkaul/lasagna/internal/pidfile"
	"golang.org/x/sys/unix"
)

// Listen binds addr so that a newer relay can bind it too (SO_REUSEPORT):
// when the Mac renews the box's ssh login it starts a second relay before
// the first one's session ends. The newer one then asks the older one,
// named in pidFile, to stop taking connections (SIGUSR1), and the older one
// keeps what it has open until its session ends.
func Listen(addr, pidFile string) (net.Listener, error) {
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
	ln, err := lc.Listen(context.Background(), "tcp", addr)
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
