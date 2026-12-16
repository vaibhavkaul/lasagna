package cloud

import "testing"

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
}
