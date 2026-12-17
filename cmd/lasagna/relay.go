package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"

	"github.com/vaibhavkaul/lasagna/internal/config"
	"github.com/vaibhavkaul/lasagna/internal/relay"
)

// runRelay is the box's end of a Lasagna machine's relay to its main: the
// Mac runs it over ssh, and every connection to the listen address goes
// over this process's stdin and stdout to the Mac's daemon. Its stdout
// carries the relay, so it prints nothing there.
func runRelay(args []string) error {
	fs := flag.NewFlagSet("relay", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:7434", "where the box's daemon reaches its main: host:port or unix:PATH")
	if err := fs.Parse(args); err != nil {
		return err
	}
	home := config.Home()
	_ = os.MkdirAll(home, 0o700)
	ln, err := relay.Listen(*listen, filepath.Join(home, "relay.pid"))
	if err != nil {
		return err
	}
	return relay.ServeBox(ln, relay.Stream{Reader: os.Stdin, Writer: os.Stdout, Closers: []io.Closer{os.Stdin, os.Stdout}})
}
