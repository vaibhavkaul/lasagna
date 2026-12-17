// Package relay carries TCP connections over one byte stream, such as an
// ssh session's stdin and stdout. A Lasagna machine on Daytona can't get an
// ssh -R forward (the gateway refuses them), so the box runs `lasagna
// relay`: it listens on a unix socket in the box's 0700 state folder and
// sends every connection it takes over the session to the Mac, which dials
// its node listener for each (never the rest of its daemon). The
// connections are multiplexed with yamux, which also pings, so a dead
// session is noticed.
package relay

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
)

// Stream joins a reader and a writer (an ssh session's stdout and stdin, or
// the relay's own stdin and stdout) into the connection yamux runs on.
type Stream struct {
	io.Reader
	io.Writer
	// Closers are closed, in order, by Close.
	Closers []io.Closer
}

func (s Stream) Close() error {
	var first error
	for _, c := range s.Closers {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func config() *yamux.Config {
	c := yamux.DefaultConfig()
	c.LogOutput = io.Discard
	c.KeepAliveInterval = 20 * time.Second
	c.ConnectionWriteTimeout = 30 * time.Second
	return c
}

// ServeBox is the box's end: every connection ln accepts becomes a stream
// to the main. It returns when the session ends (the Mac went away); the
// listener is closed then. Closing ln early (a newer relay took over)
// stops taking new connections but keeps the open ones until the session
// ends.
func ServeBox(ln net.Listener, conn io.ReadWriteCloser) error {
	sess, err := yamux.Client(conn, config())
	if err != nil {
		return err
	}
	go func() {
		<-sess.CloseChan()
		_ = ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if sess.IsClosed() {
				return nil
			}
			// The listener was handed over: serve what's open, then go.
			<-sess.CloseChan()
			return nil
		}
		st, err := sess.OpenStream()
		if err != nil {
			_ = c.Close()
			if sess.IsClosed() {
				return nil
			}
			continue
		}
		go join(c, st)
	}
}

// MaxStreams is how many streams the Mac's end carries at once; past it,
// a new one is closed at once. A box's daemon keeps one.
const MaxStreams = 32

// ServeMain is the Mac's end: every stream the box opens is joined to a
// fresh connection from dial (to the node listener), up to MaxStreams at
// once. ready, when not nil, is closed once the session answers a ping.
// It returns when the session ends.
func ServeMain(conn io.ReadWriteCloser, dial func() (net.Conn, error), ready chan<- struct{}) error {
	slots := make(chan struct{}, MaxStreams)
	sess, err := yamux.Server(conn, config())
	if err != nil {
		return err
	}
	defer sess.Close()
	if ready != nil {
		go func() {
			for i := 0; i < 60 && !sess.IsClosed(); i++ {
				if _, err := sess.Ping(); err == nil {
					close(ready)
					return
				}
				time.Sleep(500 * time.Millisecond)
			}
		}()
	}
	for {
		st, err := sess.AcceptStream()
		if err != nil {
			if errors.Is(err, yamux.ErrSessionShutdown) || errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = st.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			c, err := dial()
			if err != nil {
				_ = st.Close()
				return
			}
			join(c, st)
		}()
	}
}

// join copies both ways until either side ends.
func join(a, b net.Conn) {
	var once sync.Once
	done := func() { once.Do(func() { _ = a.Close(); _ = b.Close() }) }
	go func() { _, _ = io.Copy(a, b); done() }()
	_, _ = io.Copy(b, a)
	done()
}
