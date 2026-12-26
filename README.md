<h1 align="center">Lasagna</h1>

<p align="center">
  <strong>A native Mac app for running coding agents side by side, built with Swift and SwiftUI.</strong>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#choose-an-agent">Agents</a> ·
  <a href="#run-work-on-remote-machines">Remote machines</a> ·
  <a href="#pair-with-a-review-profile">Review profiles</a> ·
  <a href="#automate-the-follow-up">Workflows</a> ·
  <a href="#connect-your-phone">Phone</a> ·
  <a href="docs/user-guide.md">User guide</a>
</p>

Ask Codex to trace a duplicate payment, Claude Code to fix the retry logic, and Muse to draft release notes. Follow all three from one Mac window. The sidebar shows who’s working and who needs you. Select a task to see its conversation, terminal, code changes and pull requests together.

<img src="docs/images/agents-dark.png" width="100%" alt="Lasagna for Mac with Claude Code, Codex and Muse in the sidebar, a Codex conversation in the center, and the work’s details on the right">

Lasagna calls each task a **work**. It has its own folder and agent session. Close the window and the agent keeps running in tmux. You can check in from your phone, or give the next task a bigger machine without leaving the Mac app.

## Install

You’ll need macOS 14 or later, Git, tmux 3.4 or later, and at least one supported agent CLI. Sign in to that CLI in Terminal.

```sh
curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
```

The installer downloads the [latest release](https://github.com/vaibhavkaul/lasagna/releases/latest) and offers to run `lasagna setup`. Add `~/.local/bin` to your `PATH` if prompted, then run `lasagna` to open the app. Sign in to `gh` for GitHub features. [Setup and troubleshooting](docs/install-and-onboarding.md#setup)

> This README follows the current branch. [Build from source](#build-from-source) to try changes that haven’t shipped yet.

## Your first work

1. In **Settings → Workspace**, choose **Developer** and point Lasagna at your repositories, or choose **Everyday work** for writing, research and planning without a repository.
2. In **Settings → Agents**, choose the default agent for this Mac. Each machine has its own installed agents and sign-ins.
3. Press **⌘N**, describe what you need, and pick a machine and agent. Try “Find where we retry payments and explain what happens if the first request times out.”
4. Use **Terminal** for trust prompts and sign-in. Press **⌘T** to switch between Terminal and formatted **Chat** in the same session.

## Choose an agent

Run several works in parallel and choose a different lead for each one. Changing the default leaves existing conversations with their original agent.

| Agent | CLI ID | Views | Where to handle approvals |
| --- | --- | --- | --- |
| Claude Code | `claude` | Chat and Terminal | Chat cards or Terminal |
| Codex | `codex` | Chat and Terminal | Terminal, including the first hook review |
| Muse | `muse` | Chat and Terminal | Terminal |
| Antigravity (experimental) | `agy` | Terminal | Terminal |

Use the model menu below the Chat composer to switch models. On Mac you can also [dictate a message locally](docs/user-guide.md#voice) and edit it before sending.

## Run work on remote machines

When your Mac is full, press **⇧⌘M** and choose **New machine**. Connect another Mac or Linux host over SSH, or provision a machine with **AWS EC2** or **Daytona**. Choose the CPU, memory, agents and developer tools, then follow setup and sign-in from the Mac app.

The **Machines** page shows available capacity. Pick a remote machine in **New Work** to run the whole agent there, or send just Claude’s builds and tests to a [build box](docs/machines.md#build-boxes). Cloud machines sleep after 60 idle minutes by default. Storage can still cost money while they sleep. [Configure a remote machine](docs/machines.md#cloud-machines)

## Pair with a review profile

Build a **Review profile** from a teammate’s GitHub reviews and pull requests. Choose **Pair with** in a Claude Code work to get feedback while you code. For the payment fix, you might ask “Would Dana expect a test for a retry after a timeout?” Inspect the examples behind a suggestion, send it to Claude, or ignore it.

<img src="docs/images/hero-pair-dark.png" width="100%" alt="A Claude Code work with a simulated pairing suggestion and controls to send it to the agent or ignore it">

The feedback is a simulation. Lasagna uses history your GitHub account can read, keeps the profile on your Mac and never posts as your teammate. [Build and use a review profile](docs/workflows-and-reviews.md#pair-with-a-review-profile)

## Automate the follow-up

Open **Workflows** and describe a rule in plain language. For example, “When a PR opens in the payments repo, have Codex review it and notify me.” Check the trigger, scope and actions before saving. Enable **Ask me first** if you want to approve each run. The work’s conversation records what triggered the rule and what it did. [Workflow examples](docs/workflows-and-reviews.md#workflows)

## Connect your phone

Turn on access from other devices in **Settings → Connections**. Choose **Open on Phone** and scan the QR code to open the same work in your phone’s browser. Read replies, answer prompts or review a diff while the agent keeps running on its machine. The link contains a sign-in token. Keep it private and use a trusted network or VPN. [Phone setup](docs/user-guide.md#web-and-phone)

## Make the workspace yours

- **Appearance** — Choose a [theme](docs/user-guide.md#themes) in **Settings → Appearance** and set light or dark mode.
- **Work areas** — Group tasks by project, drag works between areas, and pin the ones you check most. Use **⌥⌘N** for [Quick New Work](docs/user-guide.md#quick-new-work) from another Mac app.
- **Context** — Press **⌘L** to attach a PR, ticket or document. Keep the spec and review discussion beside the conversation as you [inspect changes and open a pull request](docs/user-guide.md#diffs-and-pull-requests).
- **Completed** — Save your output and push changes before completing a work. Open its card later to revisit links and any saved conversation without restarting the agent. [Work lifecycle](docs/user-guide.md#works)

<details>
<summary>CLI, worktrees and folder trust</summary>

The CLI and browser also run on Linux. After starting Lasagna, you can start one work and queue another from a terminal.

```sh
lasagna work new "Find out why invoice retries run twice" --agent codex
lasagna work new "Draft a release checklist" --agent muse --queue
lasagna work list
```

Lasagna creates Git worktrees as needed. Claude Code’s write guard blocks edits to a shared checkout and points Claude to the worktree. Codex, Muse and Antigravity receive instructions to request a worktree with `repo_add` before editing. They can still write to a shared checkout if they ignore those instructions.

Lasagna skips the trust question only for its own work directories. Repositories and output folders keep their existing trust settings.

[Agent setup and recovery](docs/install-and-onboarding.md#choose-an-agent) · [Lasagna MCP tools](docs/user-guide.md#what-the-agent-can-do) · [Updates and removal](docs/user-guide.md#updating-stopping-removing)

</details>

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
