// Package config says where Lasagna keeps its state and which tmux socket
// it uses. Everything can be moved with environment variables, which
// is how tests keep away from a real install.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
)

// DefaultAddr is where the daemon listens unless told otherwise.
const DefaultAddr = "127.0.0.1:7433"

// Addr is where the daemon listens: $LASAGNA_ADDR, else DefaultAddr.
func Addr() string {
	if a := os.Getenv("LASAGNA_ADDR"); a != "" {
		return a
	}
	return DefaultAddr
}

// Home is the state directory: $LASAGNA_HOME, else ~/.lasagna.
func Home() string {
	if h := os.Getenv("LASAGNA_HOME"); h != "" {
		return h
	}
	d, _ := os.UserHomeDir()
	return filepath.Join(d, ".lasagna")
}

// HomeFromEnv reports whether $LASAGNA_HOME chose the state directory.
func HomeFromEnv() bool { return os.Getenv("LASAGNA_HOME") != "" }

// Socket is the tmux socket name (-L) the works live on: $LASAGNA_SOCKET,
// else "lasagna".
func Socket() string {
	if s := os.Getenv("LASAGNA_SOCKET"); s != "" {
		return s
	}
	return "lasagna"
}

// LegacyHome and LegacySocket are where the first builds of the rewrite
// kept their state, moved on first start (package migrate).
func LegacyHome() string {
	d, _ := os.UserHomeDir()
	return filepath.Join(d, ".lasagna-spike")
}

// LegacySocket is the tmux socket the first builds used.
const LegacySocket = "lasagna-spike"

// HookSocket is the daemon's unix socket in home. Only this user can reach
// it, so it needs no token: Claude's hooks and local commands use it.
func HookSocket(home string) string { return filepath.Join(home, "daemon.sock") }

// PIDPath holds the running daemon's process id.
func PIDPath(home string) string { return filepath.Join(home, "daemon.pid") }

// DBPath is the node's database file.
func DBPath(home string) string { return filepath.Join(home, "lasagna.db") }

// EnsureToken returns the daemon's bearer token, creating it on first use.
func EnsureToken(home string) (string, error) {
	if t, err := ReadToken(home); err == nil {
		return t, nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", err
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	t := hex.EncodeToString(buf)
	return t, fsutil.WriteFile(filepath.Join(home, "token"), []byte(t+"\n"), 0o600)
}

// ReadToken reads the token a daemon wrote.
func ReadToken(home string) (string, error) {
	b, err := os.ReadFile(filepath.Join(home, "token"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// WriteAddr records where the running daemon listens, for local clients.
func WriteAddr(home, addr string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	return fsutil.WriteFile(filepath.Join(home, "addr"), []byte(addr+"\n"), 0o600)
}

// ReadAddr reads the address a daemon recorded.
func ReadAddr(home string) (string, error) {
	b, err := os.ReadFile(filepath.Join(home, "addr"))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}
