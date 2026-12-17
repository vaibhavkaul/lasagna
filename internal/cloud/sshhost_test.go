package cloud

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// `ssh -G` output turns into a login Lasagna's own ssh config can use:
// the first key that exists, and a ProxyJump chain as a ProxyCommand.
func TestParseSSHG(t *testing.T) {
	out := "user dev\nhostname devbox.example.internal\nport 2222\n" +
		"identityfile ~/.ssh/id_missing\nidentityfile ~/.ssh/id_sample\n" +
		"proxycommand none\nproxyjump hop1.example.com,hop2.example.com\n"
	l := ParseSSHG(out, "/home/sample", func(p string) bool { return p == "/home/sample/.ssh/id_sample" })
	if l.Host != "devbox.example.internal" || l.User != "dev" || l.Port != 2222 || !l.ReverseForward {
		t.Fatalf("login = %+v", l)
	}
	if l.IdentityFile != "/home/sample/.ssh/id_sample" {
		t.Errorf("identity = %q", l.IdentityFile)
	}
	if want := "/usr/bin/ssh -J hop1.example.com -W [%h]:%p hop2.example.com"; l.ProxyCommand != want {
		t.Errorf("proxy = %q, want %q", l.ProxyCommand, want)
	}
	// ssh takes a destination's port only in ssh:// form.
	l = ParseSSHG("hostname devbox\nproxyjump ops@bastion.example.com:2222\n", "/home/sample", func(string) bool { return false })
	if want := "/usr/bin/ssh -W [%h]:%p ssh://ops@bastion.example.com:2222"; l.ProxyCommand != want {
		t.Errorf("proxy with a port = %q, want %q", l.ProxyCommand, want)
	}
}

// An ssh the timeout ends is an error, not a command that failed.
func TestSSHHostRunTimeout(t *testing.T) {
	prog := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := &SSHHost{Program: prog, Hosts: func() map[string]string { return map[string]string{"ssh-dev": "dev"} }}
	_, err := h.Run(context.Background(), "ssh-dev", "true", 100*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}
