package relay

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// pipe is one direction-pair of an ssh session: what one side writes the
// other reads.
func pipe() (box, main io.ReadWriteCloser) {
	br, mw := io.Pipe()
	mr, bw := io.Pipe()
	return Stream{Reader: br, Writer: bw, Closers: []io.Closer{br, bw}},
		Stream{Reader: mr, Writer: mw, Closers: []io.Closer{mr, mw}}
}

// Several connections to the box's port reach the main's daemon at once,
// each its own stream, and the box's end stops once the session ends.
func TestRelayCarriesConcurrentConnections(t *testing.T) {
	daemon, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	go func() {
		for {
			c, err := daemon.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				fmt.Fprintf(c, "echo %s", line)
			}()
		}
	}()
	boxLn, err := Listen("127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	boxSide, mainSide := pipe()
	boxDone := make(chan error, 1)
	go func() { boxDone <- ServeBox(boxLn, boxSide) }()
	ready := make(chan struct{})
	mainDone := make(chan error, 1)
	go func() {
		mainDone <- ServeMain(mainSide, func() (net.Conn, error) { return net.Dial("tcp", daemon.Addr().String()) }, ready)
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the session never answered a ping")
	}

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c, err := net.Dial("tcp", boxLn.Addr().String())
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			fmt.Fprintf(c, "hello %d\n", i)
			got, _ := io.ReadAll(c)
			if want := fmt.Sprintf("echo hello %d\n", i); string(got) != want {
				t.Errorf("conn %d got %q, want %q", i, got, want)
			}
		}(i)
	}
	wg.Wait()

	_ = mainSide.Close()
	select {
	case <-boxDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the box's end kept running after the session ended")
	}
	if _, err := net.DialTimeout("tcp", boxLn.Addr().String(), time.Second); err == nil {
		t.Fatal("the box still listens after its session ended")
	}
}
