<h1 align="center">Lasagna</h1>

<p align="center">
  <strong>A native Mac app for running coding agents side by side, built with Swift and SwiftUI.</strong>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#coding-agents">Agents</a> ·
  <a href="#remote-machines">Remote machines</a> ·
  <a href="#remote-machine-security">Security</a> ·
  <a href="#review-profiles">Review profiles</a> ·
  <a href="#workflows">Workflows</a> ·
  <a href="#phone-access">Phone</a> ·
  <a href="#themes">Themes</a> ·
  <a href="docs/user-guide.md">User guide</a>
</p>

While Codex investigates a billing bug on EC2, Claude Code can review a pull request on your Mac and Muse can draft the release notes. Lasagna keeps all three conversations in one window, each with its own terminal, files and links.

<img src="docs/images/agents-dark.png" width="100%" alt="Codex replaying webhooks on the AWS machine al-dente, with other Claude Code, Codex and Muse tasks in the sidebar and the ticket, pull request and test plan on the right">

*Lasagna’s Mac and web interfaces with fictional projects, accounts, results and sign-in codes. Prices are examples.*

## Install

macOS 14 or later · Git · tmux 3.4 or later · At least one supported agent CLI

```sh
curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
```

The [latest release](https://github.com/vaibhavkaul/lasagna/releases/latest) includes the Mac app and CLI. To get only the Mac app, download [Lasagna.app.zip](https://github.com/vaibhavkaul/lasagna/releases/latest/download/Lasagna.app.zip). GitHub features require [GitHub CLI](https://cli.github.com/).

[Setup and troubleshooting](docs/install-and-onboarding.md#setup) · [Build from source](#build-from-source)

---

**✨ Inside Lasagna**

Each task, called a *work*, has its own folder and tmux session. You can close the main window and leave agents running in the menu bar. From the first test run to the final review, the conversation, code changes and pull requests stay together.

## Coding agents

Your Mac has a default agent, and each task can use a different one. Lasagna shows installed versions and sign-in status when available.

- **Claude Code** supports Chat, Terminal and approval cards. [Brigade](docs/user-guide.md#other-models-brigade) lets Claude delegate reviews and research to other models.
- **Codex and Muse** support Terminal and rich-text Chat when Lasagna can read the session. Chat handles supported questions, command approvals and model pickers. Terminal remains available for setup and prompts that need a closer look.
- **Antigravity** is experimental and supports Terminal only.

<img src="docs/images/agent-settings-dark.png" width="100%" alt="Agents settings showing installed versions, Codex as the default, sign-in states and the helper models available through Brigade">

<br>

## Remote machines

When your Mac runs out of room, another machine can run the entire agent session. Lasagna provisions **AWS EC2** instances and **Daytona** sandboxes, connects to **Linux servers over SSH**, and pairs with [other Macs](docs/machines.md#more-machines).

### Cloud configuration

Cloud machines support multiple agents, a default agent per machine, optional developer tools and an idle timer. The AWS cost estimate reflects the selected instance size.

<p align="center">
  <img src="docs/images/machine-review-dark.png" width="654" alt="Review for al-dente with three agents selected, Codex as default, four vCPUs, 16 GiB of memory, Debian updates enabled and a one-hour idle timer">
</p>

<a name="sign-in-to-github-and-your-remote-agent"></a>

### Remote sign-in

Each machine has its own **GitHub** sign-in. Lasagna runs `gh auth login` remotely and displays the device code on your Mac for browser approval.

<img src="docs/images/machine-github-dark.png" width="100%" alt="The AWS machine has installed Lasagna and connected to the Mac. Setup is waiting for GitHub approval, with a device code and a button to open GitHub.">

**Codex and Muse** support device codes. Codex requires [device code login](https://developers.openai.com/codex/auth/) to be enabled in ChatGPT. **Claude Code** supports a browser sign-in link and a return code.

<p align="center">
  <img src="docs/images/signin-codex-dark.png" width="618" alt="GitHub is signed in on al-dente. Codex is waiting for a separate device code to be approved at auth.openai.com.">
</p>

### Machine availability

Lasagna estimates how many more agents each machine can run. It also tracks which machines are asleep, which agents are installed and which accounts are signed in.

<img src="docs/images/remote-machines-dark.png" width="100%" alt="Machines shows this Mac, a Mac mini, a sleeping Daytona machine and an AWS machine named al-dente. Codex is the default on al-dente, Claude Code is signed in and Muse has a Sign in button.">

### Where work runs

Each task can run locally or remotely. A [build box](docs/machines.md#build-boxes) can also run just the builds and tests while Claude Code stays on your Mac.

<p align="center">
  <img src="docs/images/new-work-remote-dark.png" width="520" alt="New Work with the webhook replay request, al-dente selected alongside This Mac, mini and zesty-orzo, and Codex selected as the agent">
</p>

Cloud machines running agents sleep after **60 idle minutes** by default. An agent waiting for input keeps its machine awake. Storage charges can continue during sleep. EC2 build boxes require a separate stop. [Machine setup and costs](docs/machines.md#cloud-machines)

### Remote machine security

- **EC2 authentication** — Each instance gets a separate Ed25519 SSH login key pair. Lasagna keeps the private key on your Mac and uses it for both connection methods. Anyone with a copy and network access could use it.
- **Network access** — With [AWS Session Manager](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-getting-started-enable-ssh-connections.html), Lasagna creates a security group with no inbound rules. Direct SSH allows port 22 only from your Mac’s current public IPv4 address.
- **Host verification** — Lasagna pins the server’s SSH host key before the first connection and rejects mismatches. The server’s private host key passes through EC2 user data. [AWS key handling](docs/aws-provider.md#what-a-machine-is)
- **Machine pairing** — Single-use invitations expire in 10 minutes. Newly joined machines verify each other’s certificates over TLS 1.3. [Older connections](SECURITY.md#how-machines-connect-to-your-main-mac)
- **Security updates** — With the standard Debian image and login, setup includes security updates by default on new EC2 Lasagna machines.

<br>

## Review profiles

Claude Code can pair with a profile built from a teammate’s GitHub reviews and pull requests. In a session on your main Mac, the profile can flag concerns, answer questions and cite the reviews behind a suggestion.

<img src="docs/images/hero-pair-dark.png" width="100%" alt="A simulated review profile discussing retry limits beside the billing release, with a link to an earlier review and controls to send a suggestion to Claude or ignore it">

**The feedback is simulated.** Profiles live on your Mac. Claude Code processes selected GitHub excerpts and can receive the profile, code changes, recent messages and questions during pairing. [How pairing works](docs/workflows-and-reviews.md#pair-with-a-review-profile)

<br>

## Workflows

Changes to pull requests, CI checks and tickets can trigger [workflows](docs/workflows-and-reviews.md#workflows) in Claude Code sessions. A failed check can prompt Claude to investigate. A merge can move the linked ticket to Done. Rules can run automatically or wait for approval.

<img src="docs/images/workflows-dark.png" width="100%" alt="Workflow rules for reviewing billing PRs, reporting failed checks, updating tickets and asking before addressing review comments">

<br>

## Phone access

A QR code opens the same conversation in a phone browser. The web app supports replies, terminal access, diff review and Claude Code approvals.

<p align="center">
  <img src="docs/images/phone-sheet-dark.png" width="46%" alt="Open on Phone for Ship the billing release, using an inactive example code">
  &nbsp;
  <img src="docs/images/phone-web-dark.png" width="33%" alt="The billing release in a phone browser, with a PR status update and a follow-up question about PDF tests">
</p>

🔒 The [phone link](docs/user-guide.md#web-and-phone) works once and expires in 10 minutes. It grants access to other tasks too. The link uses HTTP, so it’s intended for a trusted network or encrypted VPN.

<br>

## Workspace

- **Work areas** group tasks by project, with drag-and-drop organization and pinned tasks.
- **Context** keeps tickets, [pull requests](docs/user-guide.md#diffs-and-pull-requests), reviewers and documents beside the conversation.
- **Input** supports keyboard shortcuts, [Quick New Work](docs/user-guide.md#quick-new-work) from other apps and [local dictation](docs/user-guide.md#voice).

<img src="docs/images/workspace-dark.png" width="100%" alt="Lasagna in the Dracula theme with Billing release and Web work areas on the left and tickets, pull requests, reviewers and documents on the right">

<br>

## Themes

Lasagna includes [**14 built-in themes**](docs/user-guide.md#themes), each with light and dark variants. **NyC** borrows its yellow, ink black and warm paper colors from the [Lasagna website](https://lasagna.vaibhavkaul.com/). The Mac app and web UI share the same theme, and both can follow the system appearance.

<p align="center">
  <img src="docs/images/appearance-dark.png" width="772" alt="The Mac Appearance pane with Dracula selected. Other themes include Lasagna, Solarized, Gruvbox, Monokai, Terminal, MS-DOS, C64, Windows 95, Windows 3.1, Workers Unite, Comrade and High contrast.">
</p>

<br>

## Developer reference

<details>
<summary>CLI, worktrees and folder trust</summary>

The CLI and browser also run on Linux. The CLI supports agent selection, queued tasks and work listings.

Lasagna creates Git worktrees as needed. For Claude Code, a hook intercepts built-in file edits and recognized Git writes to shared checkouts and directs Claude to retry in a worktree. Codex, Muse and Antigravity receive instructions to call `repo_add` before editing. Those instructions don’t enforce isolation.

Lasagna only grants automatic agent folder trust to its own managed work directories. An agent may still ask you to trust a repository or an output folder.

[Agent setup and recovery](docs/install-and-onboarding.md#choose-an-agent) · [Lasagna MCP tools](docs/user-guide.md#what-the-agent-can-do) · [Updates and removal](docs/user-guide.md#updating-stopping-removing)

</details>

### Build from source

<details>
<summary>Go daemon, web UI and Swift app</summary>

The SwiftUI app, browser and CLI share a Go daemon. By default it stores work metadata in `~/.lasagna/lasagna.db` (SQLite). The web bundle is checked in. Use the Go version in [go.mod](go.mod). Install tmux and git-crypt for the Go tests.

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

</details>

[Mac development](macapp/README.md) · [Configuration](docs/install-and-onboarding.md#config) · [Machine security](SECURITY.md) · [Releasing](docs/releasing.md)

## Credits

- [Charlie DiGiovanna](https://github.com/chardigio) built [Pappardelle](https://github.com/chardigio/pappardelle), the inspiration for organizing Claude sessions by task with their tickets and pull requests.
- [Stephen D’Amico](https://github.com/sddamico) created [Brigade](https://github.com/sddamico/brigade), which lets Claude Code delegate tasks to other models in their own CLIs.
- [T3 Code](https://github.com/pingdotgg/t3code) inspired the Mac sidebar, chat and approval cards.
