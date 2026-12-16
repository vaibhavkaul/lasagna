//go:build unix

package relay

import (
	"context"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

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
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid != os.Getpid() && pid > 1 {
				_ = syscall.Kill(pid, syscall.SIGUSR1)
			}
		}
		_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGUSR1)
		go func() {
			<-ch
			_ = ln.Close()
		}()
	}
	return ln, nil
}
