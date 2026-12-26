package cloud

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestMachineBootstrapSecurityStep(t *testing.T) {
	need := []api.Need{{Kind: "tool", Name: "node", Version: "22"}}
	agents := []string{"codex"}
	tools := []string{"mise", "git-crypt"}
	standard := MachineBootstrap(need, "dev", "", agents, tools)
	secured := MachineBootstrapWithSecurity(need, "dev", "", agents, tools)
	if strings.Contains(standard, "unattended-upgrade --verbose") {
		t.Fatal("security updates should be optional")
	}
	last := -1
	for _, step := range []string{"cloud-init status --wait", "1/9 installing Debian security updates", "2/9 installing base packages", "installing mise", "installing node 22", "installing Codex", "touch " + ReadyMarker} {
		next := strings.Index(secured, step)
		if next <= last {
			t.Fatalf("missing or out-of-order step: %q", step)
		}
		last = next
	}
}

func TestDebianSecurityUpdatesHandlesLocksAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		exit string
	}{{"success", "0"}, {"package failure", "42"}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, contents string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			write("os-release", "ID=debian\n")
			write("sleep", "#!/bin/sh\nexit 0\n")
			write("apt-get", `#!/bin/sh
printf '%s\n' "$*" >> "$TEST_DIR/apt.log"
if [ "$(wc -l < "$TEST_DIR/apt.log")" -eq 1 ]; then
  echo "E: Could not get lock /var/lib/apt/lists/lock" >&2
  exit 100
fi
`)
			write("unattended-upgrade", `#!/bin/sh
test "$1" = --verbose && test "$DEBIAN_FRONTEND" = noninteractive &&
  grep -q 'Dir::Etc::main' "$APT_CONFIG" || exit 2
cp "$(dirname "$APT_CONFIG")/security.conf" "$TEST_DIR/observed.conf"
echo "$*" >> "$TEST_DIR/unattended.log"
if [ "$(wc -l < "$TEST_DIR/unattended.log")" -eq 1 ]; then
  echo "Cache lock can not be acquired, exiting" >&2
  exit 1
fi
exit "$UPGRADE_EXIT"
`)
			script := strings.NewReplacer(
				"/etc/os-release", filepath.Join(dir, "os-release"),
				"/run/lasagna-security.", filepath.Join(dir, "security."),
				"/etc/apt/apt.conf", filepath.Join(dir, "apt.conf"),
			).Replace(debianSecurityUpdates)
			cmd := exec.Command("/bin/sh", "-c", "set -eu\nSUDO=\n"+script+"\nprintf 'continued\\n'\n")
			cmd.Env = append(cmd.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "TEST_DIR="+dir, "UPGRADE_EXIT="+tc.exit)
			out, err := cmd.CombinedOutput()
			if tc.exit == "0" {
				if err != nil || !strings.Contains(string(out), "continued") {
					t.Fatalf("bootstrap did not continue: %v\n%s", err, out)
				}
			} else if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 42 || strings.Contains(string(out), "continued") {
				t.Fatalf("bootstrap did not propagate the package failure: %v\n%s", err, out)
			}
			for _, name := range []string{"apt.log", "unattended.log"} {
				log, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || strings.Count(string(log), "\n") != 2 {
					t.Fatalf("%s should show exactly one lock retry: %v\n%s", name, err, log)
				}
			}
			data, err := os.ReadFile(filepath.Join(dir, "observed.conf"))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				"#clear Unattended-Upgrade::Allowed-Origins;",
				"#clear Unattended-Upgrade::Origins-Pattern;",
				"origin=Debian,codename=${distro_codename}-security,label=Debian-Security",
				"Unattended-Upgrade::Automatic-Reboot \"false\";",
			} {
				if !strings.Contains(string(data), want) {
					t.Errorf("security configuration lacks %q", want)
				}
			}
			if paths, err := filepath.Glob(filepath.Join(dir, "security.*")); err != nil || len(paths) != 0 {
				t.Errorf("temporary configuration was left behind: %v %v", paths, err)
			}
		})
	}
}
