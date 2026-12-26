package daemon_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/hostkeys"
)

// Adding a host from ~/.ssh/config shows the key it presents; it's added
// only with a confirmed key, which is then pinned for every connection.
func TestAddSSHHostConfirmsItsKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host devbox\n  HostName devbox.example.internal\n  Port 2222\n"), 0o600)
	_, pub, _ := hostkeys.Generate("")
	// `ssh -G` resolves the alias; a connection with accept-new stores the
	// host's key in the known_hosts it was given, as ssh does.
	ssh := filepath.Join(t.TempDir(), "ssh")
	script := "#!/bin/sh\n[ \"$1\" = -G ] && printf 'hostname devbox.example.internal\\nport 2222\\nuser dev\\n' && exit 0\n" +
		"for a in \"$@\"; do case \"$a\" in UserKnownHostsFile=*) f=\"${a#UserKnownHostsFile=}\";; esac; done\n" +
		"case \" $* \" in *StrictHostKeyChecking=accept-new*) echo '[devbox.example.internal]:2222 " + pub + "' >> \"$f\";; esac\nexit 255\n"
	if err := os.WriteFile(ssh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	defer daemon.UseSSHProgram(ssh)()
	srv := nodeDaemon(t, t.TempDir(), "", nil)
	ctx := context.Background()

	k, err := srv.SSHHostKey(ctx, "devbox")
	want, _ := hostkeys.Fingerprint(pub)
	if err != nil || k.Key != pub || k.Fingerprint != want || k.Pinned || k.Changed {
		t.Fatalf("host key: %+v %v", k, err)
	}
	known := boxsync.KnownHostsPath(srv.StateDir)
	if _, err := srv.MakeMachine(ctx, api.MakeMachine{Provider: "ssh", Alias: "devbox"}); err == nil || hostkeys.Has(known, "[devbox.example.internal]:2222") {
		t.Fatalf("added without a confirmed key: %v", err)
	}
	if ms, err := srv.MakeMachine(ctx, api.MakeMachine{Provider: "ssh", Alias: "devbox", HostKey: k.Key, Agent: "muse"}); err != nil || ms.Agent != "muse" {
		t.Fatalf("SSH agent = %q, %v", ms.Agent, err)
	}
	if got := hostkeys.Keys(known, "[devbox.example.internal]:2222"); len(got) != 1 || got[0] != pub {
		t.Fatalf("pinned %v", got)
	}
	if k, _ := srv.SSHHostKey(ctx, "devbox"); !k.Pinned {
		t.Fatalf("after adding: %+v", k)
	}
}
