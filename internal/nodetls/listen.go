package nodetls

import (
	"bufio"
	"errors"
	"net"
	"sync"
	"time"
)

// Limit lets at most n connections from ln be open at once: past that,
// a new one is closed at once rather than queued.
func Limit(ln net.Listener, n int) net.Listener {
	return &limited{Listener: ln, sem: make(chan struct{}, n)}
}

type limited struct {
	net.Listener
	sem chan struct{}
}

func (l *limited) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.sem <- struct{}{}:
			return &limitedConn{Conn: c, release: func() { <-l.sem }}, nil
		default:
			_ = c.Close()
		}
	}
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

// Split sorts ln's connections by their first byte: a TLS handshake goes
// to tlsLn, anything else (plain HTTP) to plain. One port then serves
// both the web UI and the nodes' TLS. A connection that sends nothing
// within a few seconds is closed.
func Split(ln net.Listener) (plain, tlsLn net.Listener) {
	s := &splitter{ln: ln, done: make(chan struct{})}
	p := &half{s: s, ch: make(chan net.Conn)}
	t := &half{s: s, ch: make(chan net.Conn)}
	go s.run(p, t)
	return p, t
}

type splitter struct {
	ln   net.Listener
	done chan struct{}
	once sync.Once
	err  error
}

func (s *splitter) close() error {
	s.once.Do(func() { close(s.done) })
	return s.ln.Close()
}

func (s *splitter) run(plain, tlsLn *half) {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			s.err = err
			_ = s.close()
			return
		}
		go func() {
			_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
			br := bufio.NewReader(c)
			b, err := br.Peek(1)
			_ = c.SetReadDeadline(time.Time{})
			if err != nil {
				_ = c.Close()
				return
			}
			to := plain
			// 0x16 starts a TLS handshake record.
			if b[0] == 0x16 {
				to = tlsLn
			}
			select {
			case to.ch <- &peeked{Conn: c, r: br}:
			case <-s.done:
				_ = c.Close()
			}
		}()
	}
}

type half struct {
	s  *splitter
	ch chan net.Conn
}

func (h *half) Accept() (net.Conn, error) {
	select {
	case c := <-h.ch:
		return c, nil
	case <-h.s.done:
		return nil, net.ErrClosed
	}
}

func (h *half) Close() error   { return h.s.close() }
func (h *half) Addr() net.Addr { return h.s.ln.Addr() }

// peeked is a connection whose first bytes were read to sort it.
type peeked struct {
	net.Conn
	r *bufio.Reader
}

func (p *peeked) Read(b []byte) (int, error) { return p.r.Read(b) }
