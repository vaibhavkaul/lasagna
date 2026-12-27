package cloud

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/shell"
)

// A Lasagna machine is a box agents run on: on top of a build box's tools
// it gets tmux, gh, selected agent CLIs and Lasagna itself, its own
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

// MachineSteps adds the packages agents need, the selected agent CLI, and
// Lasagna at its release version. An empty agent selects Claude Code.
// Claude Code uses the Mac's version when specified. For a development
// build of Lasagna, the daemon uploads its own binary.
func MachineSteps(lasagna, claude, agent string) []Step {
	return machineSteps(lasagna, claude, []string{agent}, true)
}

// MachineBootstrap keeps explicit opt-outs across retries. Absent tool
// selections retain the behavior of clients predating the Review controls.
func MachineBootstrap(needs []api.Need, version, claude string, selected, tools []string) string {
	return machineBootstrap(needs, version, claude, selected, tools)
}

func machineBootstrap(needs []api.Need, version, claude string, selected, tools []string, first ...Step) string {
	steps := machineSteps(version, claude, selected, tools == nil || slices.Contains(tools, "git-crypt"))
	return bootstrap(needs, steps, tools == nil || slices.Contains(tools, "mise"), first...)
}

// MachineBootstrapWithSecurity applies Debian security updates before installing
// tools. The daemon selects it for new stock Debian machines that opt in.
func MachineBootstrapWithSecurity(needs []api.Need, version, claude string, selected, tools []string) string {
	return machineBootstrap(needs, version, claude, selected, tools,
		Step{What: "installing Debian security updates", Script: debianSecurityUpdates})
}

// Load security.conf after the system's apt.conf.d. Clear both lists because
// unattended-upgrade combines them and APT appends list entries. APT_CONFIG
// applies only to this invocation and leaves the periodic upgrade policy intact.
const debianSecurityUpdates = `(
  if [ "$(. /etc/os-release; printf '%s' "${ID:-}")" != debian ] ||
     ! command -v unattended-upgrade >/dev/null 2>&1; then
    echo "Debian security updates require unattended-upgrade on Debian" >&2
    exit 1
  fi

  security_config=$($SUDO mktemp -d /run/lasagna-security.XXXXXX)
  trap '$SUDO rm -rf "$security_config"' EXIT
  printf 'Dir::Etc::main "%s/security.conf";\n' "$security_config" |
    $SUDO tee "$security_config/entry.conf" >/dev/null
  {
    if [ -f /etc/apt/apt.conf ]; then printf '#include "/etc/apt/apt.conf";\n'; fi
    cat <<'LASAGNA_SECURITY'
#clear Unattended-Upgrade::Allowed-Origins;
#clear Unattended-Upgrade::Origins-Pattern;
Unattended-Upgrade::Origins-Pattern {
  "origin=Debian,codename=${distro_codename},label=Debian-Security";
  "origin=Debian,codename=${distro_codename}-security,label=Debian-Security";
};
Unattended-Upgrade::Automatic-Reboot "false";
Unattended-Upgrade::AutoFixInterruptedDpkg "false";
Unattended-Upgrade::Remove-Unused-Kernel-Packages "false";
Unattended-Upgrade::Remove-New-Unused-Dependencies "false";
Unattended-Upgrade::Remove-Unused-Dependencies "false";
LASAGNA_SECURITY
  } | $SUDO tee "$security_config/security.conf" >/dev/null

  retry_apt_lock() {
    retries=120
    while :; do
      if output=$("$@" 2>&1); then
        printf '%s\n' "$output"
        return 0
      else
        code=$?
      fi
      printf '%s\n' "$output" >&2
      case "$output" in
        *"Could not get lock"*|*"Unable to acquire"*"lock"*|*"Lock file is already taken"*|*"Cache lock can not be acquired"*|*"Lock could not be acquired"*)
          [ "$retries" -gt 0 ] || return "$code"
          retries=$((retries - 1))
          sleep 5
          ;;
        *) return "$code" ;;
      esac
    done
  }

  retry_apt_lock $SUDO env LC_ALL=C apt-get update -qq --error-on=any -o Acquire::Retries=3
  retry_apt_lock $SUDO env LC_ALL=C DEBIAN_FRONTEND=noninteractive \
    APT_CONFIG="$security_config/entry.conf" unattended-upgrade --verbose
)`

func machineSteps(lasagna, claude string, selected []string, gitCrypt bool) []Step {
	steps := []Step{{What: "installing tmux, gh, socat and lsof", Script: `$SUDO apt-get install -y -qq tmux git curl socat lsof >/dev/null
if ! command -v gh >/dev/null 2>&1; then
  $SUDO apt-get install -y -qq gh >/dev/null 2>&1 || {
    curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg | $SUDO dd of=/usr/share/keyrings/githubcli-archive-keyring.gpg status=none
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" | $SUDO tee /etc/apt/sources.list.d/github-cli.list >/dev/null
    $SUDO apt-get update -qq && $SUDO apt-get install -y -qq gh >/dev/null
  }
fi
gh --version | head -1`}, {What: "making sure tmux is 3.4 or newer", Script: TmuxScript}}
	if gitCrypt {
		steps = append(steps, Step{What: "installing git-crypt", Script: "$SUDO apt-get install -y -qq git-crypt >/dev/null"})
	}
	for _, agent := range selected {
		steps = append(steps, MachineAgentInstall(claude, agent))
	}
	if IsRelease(lasagna) {
		steps = append(steps, Step{What: "installing Lasagna " + lasagna, Script: LasagnaInstallScript(lasagna)})
	}
	return steps
}

// MachineAgentInstall is shared by initial provisioning and later installs.
func MachineAgentInstall(claude, agent string) Step {
	switch agents.ID(agent) {
	case "", agents.Claude:
		args := ""
		if claudeVersion.MatchString(claude) {
			args = " " + claude
		}
		return Step{What: "installing Claude Code", Script: agentInstallScript(
			"https://claude.ai/install.sh", `bash "$installer"`+args, "claude")}
	case agents.Muse:
		return Step{What: "installing Muse Code", Script: agentInstallScript(
			"https://dev.meta.ai/install.sh",
			`MUSE_LOGIN=0 MUSE_INSTALL_DIR="$HOME/.local/bin" bash "$installer"`,
			"MUSE_NO_AUTO_UPDATE=1 muse")}
	case agents.Codex:
		return Step{What: "installing Codex", Script: agentInstallScript(
			"https://chatgpt.com/codex/install.sh",
			`CODEX_NON_INTERACTIVE=1 CODEX_INSTALL_DIR="$HOME/.local/bin" sh "$installer"`,
			"codex")}
	default:
		return Step{What: "checking the remote agent", Script: unsupportedMachineAgent}
	}
}

const unsupportedMachineAgent = `echo "A remote machine requires Claude Code, Muse Code, or Codex" >&2
exit 1`

// The installer and version commands are fixed strings, with a validated
// optional version argument for Claude Code.
func agentInstallScript(url, install, check string) string {
	return `(
  export PATH="$HOME/.local/bin:$PATH"
  agent_version() { ` + check + ` --version </dev/null; }
  if version="$(agent_version 2>/dev/null)" && [ -n "$version" ]; then
    printf '%s\n' "$version"
    exit 0
  fi
  installer="$(mktemp)" || exit 1
  trap 'rm -f "$installer"' EXIT
  curl -fsSL --proto '=https' -o "$installer" ` + url + ` || { echo "Could not download the agent installer" >&2; exit 1; }
  ` + install + ` </dev/null || { echo "The agent installer failed" >&2; exit 1; }
  hash -r
  if ! version="$(agent_version)" || [ -z "$version" ]; then
    echo "Could not verify the installed agent version" >&2
    exit 1
  fi
  printf '%s\n' "$version"
)`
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

// MachineSetupScript creates the box's Lasagna config if missing and prints
// its version. New configs use the selected agent as their default.
func MachineSetupScript(agent string) string {
	var agentArg string
	switch agents.ID(agent) {
	case "", agents.Claude:
	case agents.Muse:
		agentArg = " --agent muse"
	case agents.Codex:
		agentArg = " --agent codex"
	default:
		return unsupportedMachineAgent
	}
	return `mkdir -p "$HOME/` + MachineWorkdir + `" && export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH" && ` +
		`{ [ -f "$HOME/.lasagna/config.yaml" ] || "` + LasagnaBin + `" setup --code-folder "$HOME/` + MachineWorkdir + `"` + agentArg + ` </dev/null >/dev/null 2>&1; } && ` +
		`"` + LasagnaBin + `" version`
}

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

// MachineSignOutScript signs the box out of GitHub and its selected agent
// and removes Lasagna's daemon environment and node key before deletion.
func MachineSignOutScript(agent string) string {
	const logout = " >/dev/null 2>&1 </dev/null || true\n"
	var agentLogout string
	switch agents.ID(agent) {
	case "", agents.Claude:
		agentLogout = "claude auth logout" + logout + `rm -f "$HOME/.claude/.credentials.json"` + "\n"
	case agents.Muse:
		agentLogout = "MUSE_NO_AUTO_UPDATE=1 muse logout" + logout
	case agents.Codex:
		agentLogout = "codex logout" + logout
	}
	return `export PATH="$HOME/.local/bin:$PATH"
gh auth logout -h github.com` + logout + agentLogout + `rm -f "` + MachineEnvFile + `" "$HOME/.lasagna/node.pem"
echo signed out`
}
