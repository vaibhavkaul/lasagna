package cloud

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/shell"
)

// ReadyMarker is the file the first-boot install leaves when it finishes.
const ReadyMarker = "$HOME/.lasagna-ready"

// SetupDir holds the first-boot install on the box: the script, its log,
// the step it's on, its exit code once done, and the versions it found.
const SetupDir = "$HOME/.lasagna-setup"

// miseTools maps a scanned tool to its mise name.
var miseTools = map[string]string{
	"node": "node", "pnpm": "pnpm", "yarn": "yarn", "java": "java", "gradle": "gradle",
	"maven": "maven", "go": "go", "python": "python", "ruby": "ruby",
	"uv": "uv", "bun": "bun", "deno": "deno",
}

// aptServices maps a scanned service to its Debian packages, the service to
// start and a command a machine that has it knows.
var aptServices = map[string]struct{ packages, service, has string }{
	"postgres": {"postgresql postgresql-contrib", "postgresql", "psql"},
	"redis":    {"redis-server", "redis-server", "redis-server"},
	"mysql":    {"default-mysql-server", "mariadb", "mysql"},
}

// missing is a shell condition that holds when a command isn't there, so an
// image that comes with the tools skips installing them.
func missing(commands ...string) string {
	return "! command -v " + strings.Join(commands, " >/dev/null 2>&1 || ! command -v ") + " >/dev/null 2>&1"
}

// safe is what a tool name or version may hold before it goes into a shell
// command: the scan reads them from repo files.
var safe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

// Bootstrap is the first-boot install for a stock Linux image: base
// packages through apt, mise and each tool at the version asked for, and
// the services, started. Before each step it writes "i/n what" to the step
// file, and it ends by writing the installed versions and ReadyMarker. No
// repos are cloned and no secrets are written: the repos arrive by sync
// later. It's idempotent, and what the image already has is left as it is.
func Bootstrap(needs []api.Need) string { return BootstrapWith(needs, nil) }

// Step is one extra step of a first-boot install: what the step file says
// while it runs, and its shell.
type Step struct {
	What   string
	Script string
}

// BootstrapWith is Bootstrap with extra steps run after the tools and
// services, before the versions are read.
func BootstrapWith(needs []api.Need, extra []Step) string {
	return bootstrap(needs, extra, true)
}

func bootstrap(needs []api.Need, extra []Step, mise bool, first ...Step) string {
	var tools, skipped []string
	var pkgs, services, has []string
	for _, n := range needs {
		switch n.Kind {
		case "tool":
			if !mise {
				skipped = append(skipped, n.Name)
				continue
			}
			name, ok := miseTools[n.Name]
			version := n.Version
			if version == "" {
				version = "latest"
			}
			if !ok || !safe.MatchString(version) {
				skipped = append(skipped, n.Name)
				continue
			}
			tools = append(tools, name+"@"+version)
		case "service":
			svc, ok := aptServices[n.Name]
			if !ok {
				skipped = append(skipped, n.Name)
				continue
			}
			pkgs = append(pkgs, svc.packages)
			services = append(services, svc.service)
			has = append(has, svc.has)
		case "docker":
			// The box's image has Docker Engine and the provider starts it;
			// the versions check below reports it.
		}
	}
	total := 3 + len(tools) + len(first) + len(extra) // base packages, mise, each tool, extras, versions
	if !mise {
		total--
	}
	if len(pkgs) > 0 {
		total++
	}
	n := 0
	step := func(b *strings.Builder, what string) {
		n++
		fmt.Fprintf(b, "echo %s > %s/step\necho %s\n", shell.Quote(strconv.Itoa(n)+"/"+strconv.Itoa(total)+" "+what), SetupDir,
			shell.Quote("==> "+what))
	}
	var b strings.Builder
	b.WriteString(`set -eu
export DEBIAN_FRONTEND=noninteractive
if [ "$(id -u)" = 0 ]; then SUDO=""; else SUDO="sudo -n"; fi
mkdir -p ` + SetupDir + "\n" + aptWait)
	for _, e := range first {
		step(&b, e.What)
		b.WriteString(strings.TrimRight(e.Script, "\n") + "\n")
	}
	step(&b, "installing base packages")
	b.WriteString("if " + missing("curl", "git", "gcc", "make", "unzip", "xz") + `; then
$SUDO apt-get update -qq
$SUDO apt-get install -y -qq curl ca-certificates git build-essential unzip xz-utils >/dev/null
fi
`)
	if mise {
		step(&b, "installing mise")
		b.WriteString(`if ! command -v mise >/dev/null 2>&1 && [ ! -x "$HOME/.local/bin/mise" ]; then
  curl -fsSL https://mise.run | sh
fi
export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH"
grep -q 'mise activate' "$HOME/.bashrc" 2>/dev/null || echo 'eval "$($HOME/.local/bin/mise activate bash)"' >> "$HOME/.bashrc"
grep -q 'mise/shims' "$HOME/.profile" 2>/dev/null || echo 'export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH"' >> "$HOME/.profile"
`)
	}
	for _, t := range tools {
		step(&b, "installing "+strings.Replace(t, "@", " ", 1))
		fmt.Fprintf(&b, "mise use -g --yes %s\n", t)
	}
	if len(pkgs) > 0 {
		step(&b, "installing "+strings.Join(services, ", "))
		// An image that had the base packages may come without apt's lists.
		fmt.Fprintf(&b, "if %s; then\n$SUDO apt-get update -qq\n$SUDO apt-get install -y -qq %s >/dev/null\nfi\n", missing(has...), strings.Join(pkgs, " "))
		for _, s := range services {
			fmt.Fprintf(&b, "$SUDO service %s start || echo \"could not start %s\"\n", s, s)
		}
	}
	for _, e := range extra {
		step(&b, e.What)
		b.WriteString(strings.TrimRight(e.Script, "\n") + "\n")
	}
	if len(skipped) > 0 {
		// The names come from the repos' files, so they're quoted, not trusted.
		fmt.Fprintf(&b, "echo %s\n", shell.Quote("skipped (not installed automatically): "+strings.Join(skipped, " ")))
	}
	step(&b, "checking versions")
	b.WriteString("{ command -v mise >/dev/null && mise ls 2>&1 || true\n" +
		"  command -v java >/dev/null && java -version 2>&1 | head -1\n" +
		"  command -v node >/dev/null && echo \"node $(node -v)\"\n" +
		"  command -v psql >/dev/null && psql --version\n" +
		"  command -v redis-server >/dev/null && redis-server --version | cut -d' ' -f1-3\n" +
		"  command -v docker >/dev/null && { docker info >/dev/null 2>&1 && echo \"docker $(docker version -f '{{.Server.Version}}' 2>/dev/null) (running)\" || echo \"docker: not running\"; }\n" +
		"  true\n} > " + SetupDir + "/versions\n")
	b.WriteString("touch " + ReadyMarker + "\necho \"==> ready\"\n")
	return b.String()
}

// StartSetup starts script on the box, detached, so it doesn't depend on a
// long-held command: it's written to a file and run with bash, its output
// goes to the log and its exit code to the exit file when it ends. The
// command itself returns at once.
func StartSetup(script string) string {
	enc := base64.StdEncoding.EncodeToString([]byte(script))
	d := SetupDir
	return "mkdir -p " + d + " && rm -f " + d + "/exit " + d + "/step " + d + "/versions " + ReadyMarker +
		" && echo " + enc + " | base64 -d > " + d + "/setup.sh" +
		" && (nohup bash -c 'bash " + d + "/setup.sh > " + d + "/log 2>&1; echo $? > " + d + "/exit' > /dev/null 2>&1 &)" +
		" && echo started"
}

// PollSetup prints the step the install is on and, once it ended, its exit
// code: "STEP:3/6 installing java 21" and "EXIT:0" (or "EXIT:running").
const PollSetup = `echo "STEP:$(cat ` + SetupDir + `/step 2>/dev/null)"; ` +
	`if [ -f ` + SetupDir + `/exit ]; then echo "EXIT:$(cat ` + SetupDir + `/exit)"; else echo "EXIT:running"; fi`

// SetupLog prints the end of the install's log.
const SetupLog = "tail -n 40 " + SetupDir + "/log 2>/dev/null"

// CheckSetup succeeds only when the install finished and left its marker,
// and prints the versions it found.
const CheckSetup = "test -f " + ReadyMarker + " && cat " + SetupDir + "/versions"

// SetupStatus is what PollSetup said: the step, and the exit code once the
// install ended.
type SetupStatus struct {
	Step     string
	Done     bool
	ExitCode int
}

// ParseSetup reads PollSetup's output.
func ParseSetup(out string) SetupStatus {
	var s SetupStatus
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "STEP:"):
			s.Step = strings.TrimSpace(strings.TrimPrefix(line, "STEP:"))
		case strings.HasPrefix(line, "EXIT:"):
			v := strings.TrimSpace(strings.TrimPrefix(line, "EXIT:"))
			if code, err := strconv.Atoi(v); err == nil {
				s.Done, s.ExitCode = true, code
			}
		}
	}
	return s
}

// aptWait lets a fresh machine finish its own first boot before Lasagna
// installs anything: cloud images (EC2's Debian and Ubuntu among them) run
// cloud-init and unattended upgrades right after boot, which hold apt's
// lock, and apt-get fails at once on a held lock ("Could not get lock
// /var/lib/dpkg/lock-frontend"). So wait for cloud-init, then have every
// apt-get wait up to 10 minutes for the lock instead of failing.
const aptWait = `if command -v cloud-init >/dev/null 2>&1; then
  echo "==> waiting for the machine's first boot to finish"
  $SUDO cloud-init status --wait >/dev/null 2>&1 || true
fi
echo 'DPkg::Lock::Timeout "600";' | $SUDO tee /etc/apt/apt.conf.d/90lasagna-lock-wait >/dev/null 2>&1 || true
`
