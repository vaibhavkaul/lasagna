package cloud

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/shell"
)

// A Lasagna machine is a box agents run on: on top of a build box's tools
// it gets tmux, gh, git-crypt, Claude Code and Lasagna itself, its own
// daemon, and a way back to the main (the Mac) that never opens anything
// to the internet.

// MainPort is where a Lasagna machine reaches its main when its sshd
// won't forward a unix socket: the box's own daemon has 7433, so the
// tunnel listens on 7434 (loopback only). Any user on the box can reach a
// loopback port, which is why the box checks the main's certificate.
const MainPort = 7434

// MainSocket is where a Lasagna machine reaches its main first: a unix
// socket in its 0700 state folder, relative to its home, which the
// tunnel or relay listens on.
const MainSocket = ".lasagna/main.sock"

// MachineWorkdir is where the machine's code lives, relative to its home:
// where repos are cloned for its works.
const MachineWorkdir = "work"

// LasagnaBin is where install.sh puts lasagna on the box.
const LasagnaBin = "$HOME/.local/bin/lasagna"

// MachineEnvFile holds the box daemon's extra environment (a Claude token
// or API key the person chose), readable by the box's user only.
const MachineEnvFile = "$HOME/.lasagna/env"

// Only published releases (v1.2.3); test builds (v1.2.3-dev.4) aren't on
// GitHub.
var releaseTag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// IsRelease reports whether v is a release tag install.sh can fetch, as
// opposed to a development build ("dev").
func IsRelease(v string) bool { return releaseTag.MatchString(v) }

var claudeVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// MachineSteps are the first-boot install's extra steps for a Lasagna
// machine: the packages agents need, Claude Code (at claude's version when
// it's one, so the box matches the Mac) and Lasagna at lasagna's version,
// with install.sh as tagged for that release (skipped when that isn't a
// release: the daemon uploads its own build).
func MachineSteps(lasagna, claude string) []Step {
	steps := []Step{{What: "installing tmux, gh, git-crypt and socat", Script: `$SUDO apt-get install -y -qq tmux git curl git-crypt socat >/dev/null
if ! command -v gh >/dev/null 2>&1; then
  $SUDO apt-get install -y -qq gh >/dev/null 2>&1 || {
    curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg | $SUDO dd of=/usr/share/keyrings/githubcli-archive-keyring.gpg status=none
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" | $SUDO tee /etc/apt/sources.list.d/github-cli.list >/dev/null
    $SUDO apt-get update -qq && $SUDO apt-get install -y -qq gh >/dev/null
  }
fi
gh --version | head -1`}, {What: "making sure tmux is 3.4 or newer", Script: TmuxScript}}
	v := ""
	if claudeVersion.MatchString(claude) {
		v = " -s " + claude
	}
	steps = append(steps, Step{What: "installing Claude Code", Script: `if ! command -v claude >/dev/null 2>&1 && [ ! -x "$HOME/.local/bin/claude" ]; then
  curl -fsSL https://claude.ai/install.sh | bash` + v + `
fi
"$HOME/.local/bin/claude" --version 2>/dev/null || claude --version`})
	if IsRelease(lasagna) {
		steps = append(steps, Step{What: "installing Lasagna " + lasagna, Script: LasagnaInstallScript(lasagna)})
	}
	return steps
}

// LasagnaInstallScript installs release v of Lasagna on the box, with
// install.sh as tagged for it, when the box has another, and prints the
// version it has.
func LasagnaInstallScript(v string) string {
	return `if [ "$(` + LasagnaBin + ` version 2>/dev/null)" != "lasagna ` + v + `" ]; then
  curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/` + v + `/install.sh | LASAGNA_VERSION=` + v + ` LASAGNA_NO_APP=1 sh
fi
` + LasagnaBin + ` version`
}

// TmuxScript leaves tmux 3.4 or newer on a Debian or Ubuntu box: the
// distribution's, else its backports', else built from source into
// /usr/local. It fails when none of those gets there.
const TmuxScript = `tmux_ok() { v="$(tmux -V 2>/dev/null | sed -E 's/^tmux (next-)?([0-9]+)\.([0-9]+).*/\2 \3/')"; set -- $v; [ "${1:-0}" -gt 3 ] || { [ "${1:-0}" -eq 3 ] && [ "${2:-0}" -ge 4 ]; }; }
if ! tmux_ok; then
  codename="$(. /etc/os-release && echo "${VERSION_CODENAME:-}")"
  if [ -n "$codename" ] && ! grep -rqs "$codename-backports" /etc/apt/sources.list /etc/apt/sources.list.d; then
    if grep -qi debian /etc/os-release; then
      echo "deb http://deb.debian.org/debian $codename-backports main" | $SUDO tee /etc/apt/sources.list.d/lasagna-backports.list >/dev/null
      $SUDO apt-get update -qq >/dev/null 2>&1 || true
    fi
  fi
  [ -z "$codename" ] || $SUDO apt-get install -y -qq -t "$codename-backports" tmux >/dev/null 2>&1 || true
  hash -r
fi
if ! tmux_ok; then
  $SUDO apt-get install -y -qq build-essential pkg-config libevent-dev libncurses-dev bison curl >/dev/null
  d="$(mktemp -d)"
  curl -fsSL https://github.com/tmux/tmux/releases/download/` + TmuxSourceVersion + `/tmux-` + TmuxSourceVersion + `.tar.gz | tar -xz -C "$d"
  ( cd "$d/tmux-` + TmuxSourceVersion + `" && ./configure --prefix=/usr/local && make -j"$(nproc)" && $SUDO make install ) > "$d/build.log" 2>&1 || { tail -n 20 "$d/build.log"; exit 1; }
  rm -rf "$d"
  hash -r
fi
tmux -V
tmux_ok || { echo "tmux is still older than 3.4" >&2; exit 1; }`

// TmuxSourceVersion is the tmux built from source when a box's apt has no
// 3.4 or newer.
const TmuxSourceVersion = "3.5a"

// MachineSetup makes the box's Lasagna config when it has none (`lasagna
// setup` with its code folder, without a terminal) and prints its version.
const MachineSetup = `mkdir -p "$HOME/` + MachineWorkdir + `" && export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH" && ` +
	`{ [ -f "$HOME/.lasagna/config.yaml" ] || ` + LasagnaBin + ` setup --code-folder "$HOME/` + MachineWorkdir + `" </dev/null >/dev/null 2>&1; } && ` +
	LasagnaBin + ` version`

// DaemonScript keeps the box's daemon running: on a host with systemd (and
// root or passwordless sudo) a system unit that starts it at boot and
// restarts it (KillMode=process: a restart leaves the agents' tmux server
// running); elsewhere (a Daytona sandbox has no systemd, and its daemon
// dies on every stop) it starts one detached, which the Mac repeats after
// each wake. Either way the daemon reads MachineEnvFile. It prints
// "SYSTEMD" or "NOHUP", and "RUNNING" once the daemon answers.
func DaemonScript(restart bool) string {
	r := ""
	if restart {
		r = "1"
	}
	return `set -u
RESTART=` + r + `
export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH"
mkdir -p "$HOME/.lasagna" && chmod 700 "$HOME/.lasagna"
if [ "$(id -u)" = 0 ]; then SUDO=""; else SUDO="sudo -n"; fi
unit="lasagna-$(id -un).service"
if [ -d /run/systemd/system ] && { [ -z "$SUDO" ] || sudo -n true 2>/dev/null; }; then
  want="$(printf '[Unit]\nDescription=Lasagna daemon for %s\nAfter=network-online.target\n\n[Service]\nUser=%s\nEnvironment=HOME=%s\nEnvironment=` + CloudMachineEnv + `=1\nEnvironmentFile=-%s/.lasagna/env\nExecStart=%s/.local/bin/lasagna daemon\nKillMode=process\nRestart=always\nRestartSec=3\n\n[Install]\nWantedBy=multi-user.target\n' \
    "$(id -un)" "$(id -un)" "$HOME" "$HOME" "$HOME")"
  if [ "$(cat "/etc/systemd/system/$unit" 2>/dev/null)" != "$want" ]; then
    printf '%s\n' "$want" | $SUDO tee "/etc/systemd/system/$unit" >/dev/null
    $SUDO systemctl daemon-reload
    systemctl is-active --quiet "$unit" && RESTART=1
  fi
  # A daemon started by hand would hold the port.
  if ! systemctl is-active --quiet "$unit"; then
    pid="$(cat "$HOME/.lasagna/daemon.pid" 2>/dev/null)"; [ -n "$pid" ] && kill "$pid" 2>/dev/null
  fi
  $SUDO systemctl enable --now "$unit" >/dev/null 2>&1
  [ -n "$RESTART" ] && $SUDO systemctl restart "$unit"
  echo SYSTEMD
else
  pid="$(cat "$HOME/.lasagna/daemon.pid" 2>/dev/null)"
  if [ -n "$RESTART" ] && [ -n "$pid" ]; then kill "$pid" 2>/dev/null; sleep 1; pid=""; fi
  if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then
    # exec, and nothing left on the ssh session's output: a shell waiting
    # on the daemon would hold the session open.
    ( cd "$HOME"; export ` + CloudMachineEnv + `=1; set -a; [ -f "` + MachineEnvFile + `" ] && . "` + MachineEnvFile + `"; set +a
      exec setsid nohup "$HOME/.local/bin/lasagna" daemon >> "$HOME/.lasagna/daemon.log" 2>&1 < /dev/null ) > /dev/null 2>&1 < /dev/null &
  fi
  echo NOHUP
fi
for i in $(seq 1 50); do
  if curl -fsS -m 2 http://127.0.0.1:7433/health >/dev/null 2>&1; then echo RUNNING; exit 0; fi
  sleep 0.2
done
tail -n 20 "$HOME/.lasagna/daemon.log" 2>/dev/null
exit 1`
}

// CloudMachineEnv is set in a cloud machine's daemon: it sleeps and wakes,
// so it keeps state across restarts that a Mac's daemon doesn't.
const CloudMachineEnv = "LASAGNA_CLOUD_MACHINE"

// ParseDaemon reads DaemonScript's output: whether systemd keeps the
// daemon, and whether it answers.
func ParseDaemon(out string) (systemd, running bool) {
	return strings.Contains(out, "SYSTEMD"), strings.Contains(out, "RUNNING")
}

// JoinCommand joins the box's daemon to its main through the tunnel or
// relay: MainSocket, else MainPort. The invite comes on its stdin, so it
// never shows in the box's process list.
func JoinCommand(name string) string {
	return LasagnaBin + " join 127.0.0.1:" + strconv.Itoa(MainPort) + " - --name " + shell.Quote(name) +
		` --socket "$HOME/` + MainSocket + `"`
}

// RelayCommand runs the box's end of the relay over the ssh session,
// listening on MainSocket.
const RelayCommand = LasagnaBin + ` relay --listen "unix:$HOME/` + MainSocket + `"`

// SignOutScript signs the box out of GitHub and Claude and drops the
// daemon's token file and its node key, before the box is deleted or
// forgotten.
const SignOutScript = `export PATH="$HOME/.local/bin:$PATH"
gh auth logout -h github.com >/dev/null 2>&1 </dev/null
claude auth logout >/dev/null 2>&1 </dev/null
rm -f "` + MachineEnvFile + `" "$HOME/.claude/.credentials.json" "$HOME/.lasagna/node.pem"
echo signed out`
