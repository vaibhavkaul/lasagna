<h1 align="center">Lasagna</h1>

<p align="center">
  <strong>Run Claude Code, Codex and Muse side by side on your own machines.</strong>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#your-first-work">Your first work</a> ·
  <a href="#choose-an-agent">Compare agents</a> ·
  <a href="docs/user-guide.md">User guide</a> ·
  <a href="https://github.com/vaibhavkaul/lasagna/releases/latest">Latest release</a>
</p>

Ask Codex to investigate duplicate payments, Claude Code to plan a search fix, and Muse to draft release notes. Each task gets its own folder, conversation and terminal. The sidebar shows each task’s agent and status. Open any task to see its messages, files, tickets and pull requests together.

<img src="docs/images/agents-dark.png" width="100%" alt="Lasagna for Mac with Claude, Codex and Muse works in the sidebar, a Codex conversation and model menu in the center, and the selected work’s details on the right">

Lasagna calls each task a **work**. The agent runs in tmux, so you can close the Mac app, check in from your phone and come back to the same conversation. For writing, research or planning, you can start without a Git repository.

## Install

The Mac app requires macOS 14 or later. The web UI runs on macOS and Linux. You’ll need Git, tmux 3.4 or later, and at least one supported agent CLI. Install that CLI and sign in through your terminal on the machine where you’ll run it.

```sh
curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
```

The installer downloads the [latest release](https://github.com/vaibhavkaul/lasagna/releases/latest) and offers to run `lasagna setup`. If prompted, add `~/.local/bin` to your `PATH`. Then run `lasagna` to start the daemon and open the Mac app or get your local web link.

You can rerun `lasagna setup` to check dependencies. Sign in to `gh` for GitHub features. Jira and remote builds have their own [setup steps](docs/install-and-onboarding.md#setup).

> The installer follows published releases. Features described on this branch may be ahead of the latest release. [Build from this checkout](#build-from-source) to try them.

## Your first work

1. Choose **Everyday work** to save output under `~/Documents/Lasagna`, or **Developer** to tell Lasagna where your repositories live. Change this later in **Settings → Workspace**.
2. Open **Settings → Agents**. Lasagna detects the CLIs on each machine. Claude Code is the initial default. You can choose Codex or Muse without installing Claude.
3. Press **⌘N** or click **New Work**. Describe the task, choose the machine and pick an agent. The buttons show installed agents, and the menu shows all choices.
4. Open **Chat** to read formatted replies. Use the model menu below the message box to switch models. Press **⌘T** to open the same agent in **Terminal** for setup, native commands or approvals.

From the command line, start one task now and queue another for later. Run these commands after starting Lasagna.

```sh
lasagna work new "Find out why invoice retries run twice" --agent codex
lasagna work new "Draft a release checklist" --agent muse --queue
lasagna work list
```

## Choose an agent

| Lead agent | CLI ID | Views | Where to handle approvals |
| --- | --- | --- | --- |
| Claude Code | `claude` | Chat and Terminal | Chat cards or Terminal |
| Codex | `codex` | Chat and Terminal | Terminal, including the first hook review |
| Muse | `muse` | Chat and Terminal | Terminal |
| Antigravity **(experimental)** | `agy` | Terminal | Terminal |

**Claude Code** also supports plan approval, pairing with a simulated review profile, automatic messages from workflows and routing build commands to a build box.

**Model selection.** Codex and Muse show the active model and choices from the CLI’s local catalog. If a choice needs confirmation, Lasagna opens Terminal. If the agent is busy or a prompt is in the way, your draft stays in Chat.

**Voice on Mac.** Set up local transcription in **Settings → Voice**. Hold Right Option or use the microphone in Chat. Edit the text before you send it. [Voice setup and shortcuts](docs/user-guide.md#voice)

**Git worktrees.** Lasagna creates worktrees as needed. Claude Code’s write guard blocks edits to a shared checkout and points Claude to the worktree. Codex, Muse and Antigravity receive instructions to request a worktree with `repo_add` before editing. They can still write to a shared checkout if they ignore those instructions.

**Folder trust.** Lasagna skips the trust question only for its own work directories. Repositories and output folders keep their existing trust settings. [Agent setup and recovery](docs/install-and-onboarding.md#choose-an-agent)

## Pick up where you left off

- **Resume a conversation.** Lasagna reconnects to the running terminal or resumes the saved conversation ID. If no ID was saved, **Start fresh** keeps the files and tickets and starts a new conversation.
- **Check in from your phone.** Enable **Settings → Connections → Web access**, then choose **Open on Phone**. The QR code and link contain a sign-in token. Keep them private and use a trusted network or VPN. [Web access](docs/user-guide.md#web-and-phone)
- **Run work elsewhere.** Open **Machines** with ⇧⌘M to see capacity and connect another Mac, Linux host or cloud machine. Each machine uses its own CLI installations and logins. [Connect a machine](docs/machines.md)
- **Finish a work.** Save the output you want to keep and push your changes before choosing **Complete**. Lasagna stops the agent, cleans up the temporary folder and worktrees, and keeps a record in History. [Work lifecycle](docs/user-guide.md#works)

## Go further

| I want to… | Guide |
| --- | --- |
| Start a task from any Mac app | [Quick New Work with ⌥⌘N](docs/user-guide.md#quick-new-work) |
| Review a diff or open a pull request | [Diffs and pull requests](docs/user-guide.md#diffs-and-pull-requests) |
| Get notified when checks fail | [Workflows](docs/workflows-and-reviews.md#workflows) |
| Get a simulated review based on past GitHub feedback | [Review profiles](docs/workflows-and-reviews.md#review-profiles) |
| Run Claude’s builds on a separate machine | [Build boxes](docs/machines.md#build-boxes) |
| Understand the tools agents can call | [Lasagna MCP tools](docs/user-guide.md#what-the-agent-can-do) |
| Update, roll back or remove Lasagna | [Maintenance](docs/user-guide.md#updating-stopping-removing) |

## Build from source

The SwiftUI app, browser and CLI share a Go daemon. It stores work metadata in SQLite under `~/.lasagna`. The web bundle is checked in. For the full Go test suite, install tmux and git-crypt.

```sh
go build -o bin/lasagna ./cmd/lasagna
go test ./...
```

If no Lasagna daemon is running, try `LASAGNA_NO_APP=1 ./bin/lasagna` and open the web link it prints. After changing the web UI, run `go run ./cmd/webbuild` before rebuilding the binary.

On a Mac with Xcode, build and test the native app separately.

```sh
cd macapp
swift build
swift test
```

[Mac development](macapp/README.md) · [Configuration](docs/install-and-onboarding.md#config) · [Machine security](SECURITY.md) · [Releasing](docs/releasing.md)

## Credits

[Charlie DiGiovanna](https://github.com/chardigio) pioneered the idea of one Claude session per task, with its tickets and PRs alongside it, in [Pappardelle](https://github.com/chardigio/pappardelle). Lasagna began there and was later rewritten in Go. [T3 Code](https://github.com/pingdotgg/t3code) inspired the Mac sidebar, chat and approval cards.
