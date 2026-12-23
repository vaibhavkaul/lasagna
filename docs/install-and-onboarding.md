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
   - Claude Code is installed and logged in (`claude auth status`, which makes no API call).
   - `gh` is logged in.
   - For each repo Lasagna knows: its mise config is trusted, and if it uses git-crypt, its main checkout is unlocked.
   - Jira: `acli` logged in (`acli jira auth status`), else an Atlassian connector shown as connected by `claude mcp list` (which can take tens of seconds, so it runs only here, with a minute's limit). Either passes; with neither, the check fails and names both fixes.
2. **Offers fixes.** At a terminal it offers to run the ones it can (`claude auth login`, `gh auth login`, `mise trust`) and checks again. The rest are printed with the exact command, for example `git-crypt unlock <key file>`.
3. **Notes how Jira is reached** in `~/.lasagna/config.yaml` (`jira.via`: `acli`, `connector` or `none`, with `jira.checked`). Every other setting is kept.

With `acli`, the daemon creates tickets and refreshes their status. With the connector, the agents do both with their own Atlassian tools and report tickets through `ticket_link`; the daemon never runs `claude mcp list` and doesn't refresh those tickets. Run setup again after connecting either.

**Where your code lives.** The first time the Mac app or the web UI opens, it asks how you use Lasagna. Everyday work starts at once in `~/Documents/Lasagna`. Developer asks where your code lives (a folder picker on the Mac, a typed path on the web) and saves it as `workdir` in the config; change it later in Settings > Your Lasagna. A Developer without one is asked again the next time the app opens. None of this depends on the folder Lasagna was started from. On a machine without the apps, `lasagna setup --code-folder <dir>` saves it.

**Repos are learned, not scanned.** The first time a work's agent edits inside a git checkout (or runs a git command that changes one), the guard registers that checkout as a repo and makes the work's worktree of it. It skips worktrees, hidden folders, `node_modules` and the home folder itself. A repo a work needs on a machine that lacks it is cloned into that machine's code folder; see [cloud-machines.md](cloud-machines.md).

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

## What each agent gets

The daemon starts each work's Claude with three flags, for that one process, so your own settings and other Claude sessions are untouched:

- `--add-dir <code folder>`, when one is set: it can read your code, and the folder's own `CLAUDE.md` is loaded.
- `--mcp-config <state>/mcp/<work>.json`: Lasagna's tools (`work_get`, `work_set_summary`, `ticket_link`, `pr_link`, `link_add`, `repo_add`, `attachments_list`, `work_create`, `work_move`, and the read-only `box_read`, `box_find` and `box_grep`), served by `lasagna mcp` for that work.
- `--settings <state>/claude-settings.json`: hooks that report the agent's status (`lasagna hook <event>`), a guard that keeps edits out of main checkouts (`lasagna hook guard`), a hook that records the docs it publishes, and permissions that allow Lasagna's tools so Claude doesn't ask about them.

Each work's folder is also added as trusted in `~/.claude.json`, so Claude starts without asking whether to trust it. Only folders under `~/.lasagna` are added, and `lasagna uninstall` removes exactly those.

The agent opens PRs with `gh pr create` and makes tickets with its own Jira tools, under Claude Code's permission mode. Lasagna doesn't ask for them itself; it links what they make.

**PRs and tickets the agent touches join the work too.** When the agent pushes a branch that has an open PR, or merges, edits, comments on, reviews, readies, closes, reopens, checks out or updates a PR with `gh` or the GitHub tools, that PR is linked under PRs. When it opens a PR with `gh pr create`, the URL it prints is linked. When it creates, edits, transitions, comments on or assigns a ticket with `acli` or the Jira tools, the ticket is linked. Reads are not linked automatically; the agent is told to link a ticket it works from and a doc it reads or writes for the work with `ticket_link` and `link_add`, without being asked, and to skip what is already linked or belongs to other work.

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

## Later

Not in this stage yet:

- **Remote nodes:** one UI over daemons on other machines (a token, over the network).
- **Per-repo defaults learned with Claude:** setup commands, PR rules, which Jira project.
- **The ticket prefix to repo map**, to suggest repos for a work.
- **Homebrew:** a tap, once releases settle.
