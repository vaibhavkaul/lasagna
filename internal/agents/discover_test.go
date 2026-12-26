package agents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if DiscoverCLI(t.Context(), "agy").Installed() {
		t.Fatal("missing executable")
	}
	for _, name := range []string{"agy", "codex"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\ncase $1 in --version) echo 1.2.3;; login) echo not signed in >&2; exit 1;; esac\n"), 0755); err != nil {
			t.Fatal(err)
		}
		d := DiscoverCLI(t.Context(), name)
		if !d.Installed() || d.Version != "1.2.3" || d.SignIn != SignInSignedOut {
			t.Fatal(d)
		}
	}
}

func TestDiscoverMuse(t *testing.T) {
	const signedOut = "muse usage: not logged in: run `muse login` first"
	for _, tc := range []struct {
		name, stdout, stderr, exit string
		want                       SignInState
	}{
		{"allowance", `{"schemaVersion":1,"allowance":{"window":{"usedPercent":12}},"reason":null}`, "warning on stderr", "0", SignInSignedIn},
		{"no allowance", `{"schemaVersion":1,"allowance":null,"reason":"no_allowance","hint":null}`, "", "0", SignInSignedIn},
		{"signed out", "", signedOut, "1", SignInSignedOut},
		{"signed out with stdout", signedOut, "", "1", SignInSignedOut},
		{"transient error", "", "muse usage: network request timed out", "1", SignInUnknown},
		{"transient usage result", `{"schemaVersion":1,"allowance":null,"reason":"server_sent_no_usage"}`, "", "0", SignInUnknown},
		{"wrong schema", `{"schemaVersion":2,"allowance":null,"reason":"no_allowance"}`, "", "0", SignInUnknown},
		{"missing allowance", `{"schemaVersion":1,"reason":"no_allowance"}`, "", "0", SignInUnknown},
		{"malformed allowance", `{"schemaVersion":1,"allowance":{"unexpected":42}}`, "", "0", SignInUnknown},
		{"unrecognized text", "ok", "", "0", SignInUnknown},
		{"malformed JSON", `{"schemaVersion":1,`, "", "0", SignInUnknown},
		{"auth mention in error", "", "diagnostic: " + signedOut, "1", SignInUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("MUSE_NO_AUTO_UPDATE", "0")
			t.Setenv("MUSE_TEST_STDOUT", tc.stdout)
			t.Setenv("MUSE_TEST_STDERR", tc.stderr)
			t.Setenv("MUSE_TEST_EXIT", tc.exit)
			const script = `#!/bin/sh
test "$MUSE_NO_AUTO_UPDATE" = 1 || exit 90
if [ "$1" = --version ]; then
  printf '%s\n' '1.2.3'
  exit
fi
test "$#" = 2 && test "$1" = usage && test "$2" = --json || exit 91
if read -r line; then exit 92; fi
printf '%s\n' "$MUSE_TEST_STDOUT"
printf '%s\n' "$MUSE_TEST_STDERR" >&2
exit "$MUSE_TEST_EXIT"
`
			path := filepath.Join(dir, "muse")
			if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			got := DiscoverCLI(t.Context(), "muse")
			if want := (Discovery{Executable: path, Version: "1.2.3", SignIn: tc.want}); got != want {
				t.Fatalf("DiscoverCLI = %+v, want %+v", got, want)
			}
		})
	}
}
