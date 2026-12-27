# Install and onboarding

One binary and two commands, with nothing installed into Claude Code. For what Lasagna does once it's running, see the [README](../README.md).

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
```

`install.sh` downloads the binary for your OS and CPU from the latest GitHub release into `~/.local/bin/lasagna`, and tells you how to add that folder to your `PATH` if it isn't there. At a terminal it then asks "Check this machine now with lasagna setup?" and runs [setup](#setup) for you (it reads your answers from the terminal even under `curl | sh`). Say no, or run it from a script, and it prints the next step instead. If Lasagna is already set up it skips the question, and if its daemon is running it restarts it on the new binary. It doesn't matter which folder you run it from.

That's the whole install:

- no plugin, marketplace or skills
- no edits to `~/.claude/settings.json`
- no services

`LASAGNA_VERSION=v0.1.0` pins a release, and `LASAGNA_BIN_DIR` picks another folder. Developers can build from source instead:

```sh
go install github.com/vaibhavkaul/lasagna/cmd/lasagna@latest
```

**Releases.** `scripts/release.sh v0.1.0`, run on the maintainer's Mac, builds static binaries for darwin-arm64, darwin-amd64, linux-arm64 and linux-amd64 with `CGO_ENABLED=0`, plus `Lasagna.app.zip`, and attaches them and a checksum file to a GitHub release. See [releasing.md](releasing.md). The same binary runs on a laptop or a remote Linux box.

## Setup

```sh
lasagna setup
```

`lasagna setup` checks the machine and doesn't look for repos:

1. **Checks.**
   - tmux is 3.4 or newer, and git is installed.
   - If Claude Code is installed, setup checks its login. A local machine with Codex, Muse or Antigravity can skip Claude installation.
   - `gh` is logged in.
   - For each repo Lasagna knows: its mise config is trusted, and if it uses git-crypt, its main checkout is unlocked.
   - Jira: `acli` logged in (`acli jira auth status`), else an Atlassian connector shown as connected by `claude mcp list` (which can take tens of seconds, so it runs only here, with a minute's limit). Either passes; with neither, the check fails and names both fixes.
2. **Offers fixes.** At a terminal it offers to run the ones it can (`claude auth login`, `gh auth login`, `mise trust`) and checks again. The rest are printed with the exact command, for example `git-crypt unlock <key file>`.
3. **Notes how Jira is reached** in `~/.lasagna/config.yaml` (`jira.via`: `acli`, `connector` or `none`, with `jira.checked`). Every other setting is kept.

With `acli`, the daemon creates tickets and refreshes their status. With the connector, the agents do both with their own Atlassian tools and report tickets through `ticket_link`; the daemon never runs `claude mcp list` and doesn't refresh those tickets. Run setup again after connecting either.

**Where your code lives.** The first time the Mac app or the web UI opens, it asks how you use Lasagna. Everyday work starts at once in `~/Documents/Lasagna`. Developer asks where your code lives (a folder picker on the Mac, a typed path on the web) and saves it as `workdir` in the config; change it later in Settings > Workspace. A Developer without one is asked again the next time the app opens. None of this depends on the folder Lasagna was started from. On a machine without the apps, `lasagna setup --code-folder <dir>` saves it.

## Choose an agent

The initial default is Claude Code. If you installed only Codex or Muse, set your default before you start or pick the agent in New Work. If an installed CLI is missing, check that the daemon can find an executable on its PATH. Shell aliases won’t work. On Mac, Lasagna also checks `~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin` and mise shims.

The New Work form discovers installed agents on the machine selected to run the work. In **Settings → Agents**, check installed versions and sign-in status, choose the default for this Mac or configure Helper Models. A different selection in **New Work** applies to just that work. Existing conversations keep their agent. The CLI accepts the same per-work choice:

```sh
lasagna work new "Fix invoice retries" --agent muse
```

The IDs are `claude`, `codex`, `muse` and `agy` (Antigravity). For local work, install your chosen CLI on your Mac, sign in through Terminal and refresh agent availability in Settings or New Work. For a cloud machine, Lasagna supports [remote installation and sign-in](machines.md#remote-sign-in) for Claude Code, Codex and Muse. An installed CLI is not proof that it is signed in; the status may be unknown.

Mac Settings are organized into **Workspace**, **Agents**, **General**, **Appearance**, **Voice**, and **Connections** (Web access and Jira). **Machines** is in the main sidebar, opened with ⇧⌘M. The web UI and phone use the same organization where those controls are available; Mac-only General options are not shown on the web.

Lasagna skips the folder trust question for its own work directory (`~/.lasagna/work/<id>`) on launch and resume. Claude saves trust for that path. Codex, Muse and Antigravity receive it for the current launch. Your repositories and output folders keep their own trust settings. Sign-in, hook review and command approvals still happen in Terminal when required.

Claude Code keeps the app's chat, permission cards, plan mode, automatic write guard and Claude-specific workflow features. Codex and Muse show formatted messages in Chat and keep their terminal available with ⌘T. Use the Mac composer for Voice and the terminal for setup and approvals. Antigravity is marked Experimental in Settings and uses Terminal only. These agents run without Claude’s automatic write guard. They receive work-specific `AGENTS.md` instructions and MCP configuration. Those instructions ask the agent to call `repo_add` before repository writes and to stop and report if the tool is unavailable. The instruction cannot prevent an agent from writing to a shared checkout if it ignores it. Ordinary folders that are not repositories can be used directly without a worktree.

Lasagna resumes a saved native conversation ID when the agent reports one. If no ID was reported, choose **Start fresh** and confirm. Your files and tickets stay in the work. Child works inherit their parent’s agent unless you choose another.

### Tested terminal versions

| CLI | First launch and recovery |
| --- | --- |
| Claude Code 2.1.358 | Verified terminal startup, plan mode, MCP, write guard and exact resume with a local test server providing scripted model replies. Sign in to Claude Code in your terminal before use. |
| Codex 0.180.0 | Review the Lasagna hooks in Terminal when prompted. The hooks report the conversation ID. If they don’t run, Lasagna on macOS and Linux also checks for a single main transcript open for writing by the work’s Codex process. If it can’t verify a match, Terminal remains available. This version accepts per-work MCP overrides via `-c` but warns that this mechanism is deprecated. |
| Muse 1.5.5 | The MCP connection supplies the conversation ID. Lasagna checks sign-in with `muse usage --json`. If the check times out or Muse returns an unexpected response, Settings shows “Sign-in unknown.” |
| Antigravity 1.6.4 (experimental) | The first turn can start before MCP tools are available. Open `/mcp`, check that Lasagna is connected, then ask the agent to run `work_get` before continuing. Lasagna never resends the task automatically. |


**Repos are learned, not scanned.** Claude's guard can register a checkout on its first write and make the work's worktree. For other agents, call `repo_add` before repository edits and use the returned worktree. A repo a work needs on a machine that lacks it is cloned into that machine's code folder; see [cloud-machines.md](cloud-machines.md).

A bare `lasagna` starts the daemon and opens the Mac app, or on other systems prints the web UI's link.

### Config

`~/.lasagna/config.yaml` also takes:

| Key | Default | Does |
| --- | --- | --- |
| `jira.issue_type` | `Task` | The type of ticket a new work creates. |
| `mouse` | on | `mouse: false` leaves the mouse to your terminal instead of Lasagna's tmux server. |
| `web.port` | the daemon's port | The port the web UI listens on for other devices, on every interface, once `lasagna web on`. |
| `web.host` | this machine's main IP | The host the web UI's link and node invites name, such as `mac.example.lan`. |

## Update

```sh
lasagna update
```

It finds the newest release on the machine's channel (Stable, or Beta for pre-releases too; Settings > General > Updates in the Mac app), downloads the binary and the Mac app into `~/.lasagna/updates/<version>/` and checks them against the release's checksums. Only then does it swap them in, each in one rename, keeping the versions it replaces in `~/.lasagna/previous/`. Then it restarts the daemon; every agent keeps running. A download that fails or doesn't match leaves everything as it was. While an approval is waiting (copying a repo's secrets to another machine) it refuses, so answer it first or pass `--force`.

- `--revert` goes back to the version the last update replaced, the same way.
- `--json` reports each stage (checking, downloading with bytes done and total, verifying, installing, restarting, done, or error) as one JSON object per line. The Mac app's update window reads it.
- `--download-only` stops once the release is downloaded and checked. The daemon runs it in the background when automatic installs are on.

The daemon checks for a new release once a day (unless that's turned off). The Mac app then opens its update window once for that version; the web UI says "Lasagna vX is out: update from the Mac app or run `lasagna update`".

## What Claude Code gets

For Claude works, the daemon starts Claude Code with three flags, for that one process, so your own settings and other Claude sessions are untouched:

- `--add-dir <code folder>`, when one is set: it can read your code, and the folder's own `CLAUDE.md` is loaded.
- `--mcp-config <state>/mcp/<work>.json`: Lasagna's tools (`work_get`, `work_set_summary`, `ticket_link`, `pr_link`, `link_add`, `repo_add`, `attachments_list`, `work_create`, `work_move`, and the read-only `box_read`, `box_find` and `box_grep`), served by `lasagna mcp` for that work.
- `--settings <state>/claude-settings-<light|dark>.json`: hooks that report the agent's status (`lasagna hook <event>`), a guard that keeps edits out of main checkouts (`lasagna hook guard`), a hook that records the docs it publishes, and permissions that allow Lasagna's tools so Claude doesn't ask about them.

Each work's folder is also added as trusted in `~/.claude.json`, so Claude starts without asking whether to trust it. Only folders under `~/.lasagna` are added, and `lasagna uninstall` removes exactly those.

Claude opens PRs with `gh pr create` and makes tickets with its own Jira tools, under Claude Code's permission mode. Lasagna doesn't ask for them itself; it links what they make.

Codex, Muse and Antigravity get work-specific `AGENTS.md` instructions and MCP configuration. Codex and Muse Chat follow the same session as Terminal. The [model menu](user-guide.md#the-mac-app) uses the CLI’s local catalog and shows the model reported by that session. Antigravity uses Terminal only. Claude’s permission mode, write guard, pairing, plan mode and build boxes remain specific to Claude Code.

**Claude’s hooks can link PRs and tickets automatically.** When the agent pushes a branch that has an open PR, or merges, edits, comments on, reviews, readies, closes, reopens, checks out or updates a PR with `gh` or the GitHub tools, that PR is linked under PRs. When it opens a PR with `gh pr create`, the URL it prints is linked. When it creates, edits, transitions, comments on or assigns a ticket with `acli` or the Jira tools, the ticket is linked. Reads are not linked automatically; the agent is told to link a ticket it works from and a doc it reads or writes for the work with `ticket_link` and `link_add`, without being asked, and to skip what is already linked or belongs to other work.

## Uninstall

```sh
lasagna uninstall
```

It lists what it will remove, asks, then:

- stops the daemon and ends every session on Lasagna's tmux socket
- removes the folders Lasagna trusted from `~/.claude.json`, and only those
- removes each work's worktrees with `git worktree remove`, and their branches when git calls them merged (`git branch -d`); a branch that isn't merged is kept and named
- deletes `~/.lasagna`, and the binary when it is install.sh's `~/.local/bin/lasagna`

It refuses while a work holds uncommitted changes or commits that are on no remote and no other branch, and names them. `--keep-works` leaves the works' folders, worktrees and branches and removes everything else; `--force` removes them anyway; `--yes` skips the question (needed without a terminal). Your main checkouts, your Claude settings and your conversations are never touched.
