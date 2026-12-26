<h1 align="center">Lasagna</h1>

<p align="center">
  <strong>A native Mac app for running coding agents side by side, built with Swift and SwiftUI.</strong>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#choose-an-agent">Agents</a> ·
  <a href="#run-work-on-remote-machines">Remote machines</a> ·
  <a href="#sign-in-to-github-and-your-remote-agent">Remote sign-in</a> ·
  <a href="#remote-machine-security">Security</a> ·
  <a href="#pair-with-a-review-profile">Review profiles</a> ·
  <a href="#automate-the-follow-up">Workflows</a> ·
  <a href="#connect-your-phone">Phone</a> ·
  <a href="docs/user-guide.md">User guide</a>
</p>

A customer reports a duplicate charge. Run a webhook replay with Codex on EC2, keep Claude Code on your Mac to check the release PRs, and ask Muse to draft the release notes. Lasagna puts all three tasks in one sidebar. Select one to see its agent, machine, conversation and linked pull requests.

<img src="docs/images/agents-dark.png" width="100%" alt="Codex replaying webhooks on the AWS machine al-dente, with other Claude Code, Codex and Muse tasks in the sidebar and the ticket, pull request and test plan on the right">

*Screenshots show Lasagna’s Mac and web interfaces with fictional projects, accounts, test results and sign-in codes. Prices are example estimates.*

## Install

You’ll need macOS 14 or later, Git, tmux 3.4 or later, and at least one supported agent CLI. Sign in to that CLI in Terminal.

```sh
curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
```

The installer downloads the [latest release](https://github.com/vaibhavkaul/lasagna/releases/latest). On macOS it installs the CLI in `~/.local/bin` and the app in `~/Applications` by default. In an interactive terminal it offers to run `lasagna setup`. Follow any `PATH` instructions, then run `lasagna` to open the app. For GitHub features, install [GitHub CLI](https://cli.github.com/) and run `gh auth login`. [Setup and troubleshooting](docs/install-and-onboarding.md#setup)

> This README follows the current branch. [Build from source](#build-from-source) to try changes that haven’t shipped yet.

## ✨ What you can do with Lasagna

Lasagna calls each task a **work**. Each running work has its own folder and terminal session. Closing the Mac app leaves the agent running in tmux on the machine you chose.

Here’s how a billing team could use Lasagna to reproduce a bug, review the fix and follow the release from a phone.

### Choose an agent

Set a default for this Mac in **Settings → Agents**. The page shows installed versions and sign-in status when Lasagna can detect them. Override the default for an individual task in **New Work**. Existing conversations keep their agent.

<img src="docs/images/agent-settings-dark.png" width="100%" alt="Agents settings showing installed versions, Codex as the default, sign-in states and the helper models available through Brigade">

- **Claude Code** supports Chat and Terminal, with approval cards in Chat. With [Brigade](docs/user-guide.md#other-models-brigade) installed and enabled, use **Helper Models** to tell Claude which models to ask for a second opinion.
- **Codex and Muse** support Chat when Lasagna can read the running session. Use Terminal for setup, trust prompts and approvals.
- **Antigravity** is experimental and runs in Terminal only.

**⌨️ Shortcuts** · Start a work with **⌘N**. Press **⌘T** to switch between Chat and Terminal when both are available. Use Chat’s model menu to change models, or [set up local dictation](docs/user-guide.md#voice) to speak a draft and edit it before sending.

### Run work on remote machines

Keep working on your Mac while another machine runs the agent and its tests. Open **Machines** with **⇧⌘M** to see which computers are connected, where there’s room for more agents and which cloud machines are asleep.

#### Set up a machine

Choose **New machine…** to provision an **AWS EC2** instance or a **Daytona** sandbox, or to connect a Linux server listed in `~/.ssh/config`. To add another Mac, install Lasagna there and use **Invite a machine** on your main Mac. [Joining another Mac](docs/machines.md#more-machines)

For the webhook replay, choose **AWS → A Lasagna machine**. Select an AWS profile, check its permissions and choose a size. On **Review**, choose the agents to install, set Codex as the default and expand **Developer tools** to adjust the selection. Check the estimated cost and idle timer before choosing **Create machine**.

<p align="center">
  <img src="docs/images/machine-review-dark.png" width="654" alt="Review for al-dente with three agents selected, Codex as default, four vCPUs, 16 GiB of memory, Debian updates enabled and a one-hour idle timer">
</p>

#### Sign in to GitHub and your remote agent

**1. Authorize GitHub on the remote machine.** Watch the installation and connection checks on the machine’s page. Under **Sign in to GitHub**, select **Get a code**. Lasagna runs `gh auth login` on the remote host. Choose **Copy code and open github.com**, then paste the code and approve the sign-in in your Mac’s browser.

<img src="docs/images/machine-github-dark.png" width="100%" alt="The AWS machine has installed Lasagna and connected to the Mac. Setup is waiting for GitHub approval, with a device code and a button to open GitHub.">

**2. Sign in to Codex.** Enable [device code login](https://developers.openai.com/codex/auth/) in ChatGPT’s security settings. A managed workspace may need an administrator to enable it. Under **Sign in to Codex**, choose **Get a code**. Lasagna runs `codex login --device-auth` remotely. Open the sign-in page with the button and enter the new code.

<p align="center">
  <img src="docs/images/signin-codex-dark.png" width="618" alt="GitHub is signed in on al-dente. Codex is waiting for a separate device code to be approved at auth.openai.com.">
</p>

**3. Check the connection.** When **al-dente** shows **Ready**, check the GitHub account and the default agent. Here, Codex is signed in and ready to run. Muse is installed and still needs a sign-in.

<img src="docs/images/remote-machines-dark.png" width="100%" alt="Machines shows this Mac, a Mac mini, a sleeping Daytona machine and an AWS machine named al-dente. Codex is the default on al-dente, Claude Code is signed in and Muse has a Sign in button.">

To add another agent later, open **Machines → Agents on this machine**. Install or sign in to Muse or Claude Code there. Muse uses a device code. For Claude Code, open the sign-in link and paste the returned code into Lasagna. [Remote setup and sign-in](docs/machines.md#cloud-machines)

**4. Start work on the machine.** Press **⌘N** and describe the task. Under **Run on**, select **al-dente**, choose **Codex** and press **Start**. The agent and its commands run on EC2. You can follow the session from your Mac.

<p align="center">
  <img src="docs/images/new-work-remote-dark.png" width="520" alt="New Work with the webhook replay request, al-dente selected alongside This Mac, mini and zesty-orzo, and Codex selected as the agent">
</p>

**Sleep and cost.** By default, a cloud machine set up to run agents sleeps after 60 idle minutes. Lasagna keeps it awake while an agent is running or waiting for your input. Storage can still cost money while it sleeps. You can also keep Claude Code on your Mac and send selected build and test commands to a [build box](docs/machines.md#build-boxes). Stop EC2 build boxes separately.

#### Remote machine security

- **SSH login.** Lasagna creates a separate [Ed25519 login key pair](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-key-pairs.html) for each new EC2 instance. It sends the public key to AWS and keeps the private key in `~/.lasagna/ssh/aws` on your Mac. Lasagna uses that key for both connection methods below. Protect the private key file. Anyone with a copy and network access could use it.
- **Network access.** With [AWS Session Manager](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-getting-started-enable-ssh-connections.html), Lasagna tunnels SSH through AWS and creates a security group with no inbound rules. For direct SSH, Lasagna allows only your Mac’s current public IPv4 address on port 22 and refreshes that rule when it connects. Sharing that address doesn’t grant SSH access.
- **Server identity.** Before the first connection to a new EC2 machine, Lasagna saves the expected SSH host key against the instance ID. It refuses a mismatched key. The server’s private host key passes through EC2 user data, so restrict access to that data. [How AWS keys and host verification work](docs/aws-provider.md#what-a-machine-is)
- **Machine connections.** An invite works once and expires after 10 minutes. After joining, the two Lasagna daemons verify each other’s certificates over TLS 1.3. [Rejoin older machines](SECURITY.md#how-machines-connect-to-your-main-mac) if Machines warns that their connection is unencrypted.
- **Security updates.** New EC2 Lasagna machines using the default Debian image and login have **Apply security updates** checked by default. The **Install** stage shows progress.

### Pair with a review profile

Open **Review profiles** and build a profile from a teammate’s GitHub reviews and pull requests. In a Claude Code work on your main Mac, choose **Pair with**. Ask “Is a cap of five retries too low?” and inspect the past reviews behind the answer. Send a suggestion to Claude or ignore it.

<img src="docs/images/hero-pair-dark.png" width="100%" alt="A simulated review profile discussing retry limits beside the billing release, with a link to an earlier review and controls to send a suggestion to Claude or ignore it">

**The feedback is simulated.** Lasagna stores the profile on your Mac. Claude Code processes selected GitHub excerpts to build it. During pairing, Claude Code can receive the profile, code changes, recent messages and your question. [How pairing works](docs/workflows-and-reviews.md#pair-with-a-review-profile)

### Automate the follow-up

Suppose a billing PR fails CI. In **Workflows → New workflow**, describe what you want Claude Code to do, or choose **Build step by step**.

> When checks fail, ask the agent to read the failures and report the cause in Chat.

Lasagna watches PRs attached to Claude Code works. Check the trigger, scope and actions before saving. Turn on **Ask me first** for this rule to approve or skip each run. The workflow card records the request. Watch Chat for the agent’s findings. [Workflow examples](docs/workflows-and-reviews.md#workflows)

<img src="docs/images/workflows-dark.png" width="100%" alt="Workflow rules for reviewing billing PRs, reporting failed checks, updating tickets and asking before addressing review comments">

### Connect your phone

Enable **Allow access from other devices** in **Settings → Connections**. In a work, choose **Open on Phone** and scan the QR code. The same work opens in your phone’s browser. Check the release PRs, reply to the agent or review a diff.

<p align="center">
  <img src="docs/images/phone-sheet-dark.png" width="46%" alt="Open on Phone for Ship the billing release, using an inactive example code">
  &nbsp;
  <img src="docs/images/phone-web-dark.png" width="33%" alt="The billing release in a phone browser, with a PR status update and a follow-up question about PDF tests">
</p>

🔒 **Keep the QR code private.** It signs a browser into Lasagna once within 10 minutes. The browser can access other works too. The link uses HTTP, so use a trusted network or an encrypted VPN. [Phone setup and access](docs/user-guide.md#web-and-phone)

### Make the workspace yours

- **Appearance** — Choose a [theme](docs/user-guide.md#themes) in **Settings → Appearance** and set light or dark mode.
- **Work areas** — Group tasks by project, drag works between areas, and pin the ones you check most. By default, **⌥⌘N** opens [Quick New Work](docs/user-guide.md#quick-new-work) even from another app.
- **Context** — Press **⌘L** to attach a PR, ticket or document. Keep links to the spec and pull request beside the conversation as you [inspect changes and open a pull request](docs/user-guide.md#diffs-and-pull-requests).

<img src="docs/images/workspace-dark.png" width="100%" alt="Lasagna in the Dracula theme with Billing release and Web work areas on the left and tickets, pull requests, reviewers and documents on the right">

### Revisit completed work

Save your output and push changes before completing a work. Open **Completed** to search by summary or filter by PR or ticket. Select a card to revisit links and read a saved local conversation when available. Remote and Terminal-only works show their details without a Chat transcript. [Work lifecycle](docs/user-guide.md#works)

<img src="docs/images/completed-dark.png" width="100%" alt="Completed works with separate cards for each task and filters for pull requests, tickets and works without links">

<details>
<summary>CLI, worktrees and folder trust</summary>

The CLI and browser also run on Linux. Use `--agent` with `claude`, `codex`, `muse` or `agy` (Antigravity). After starting Lasagna, you can start one work and queue another from a terminal.

```sh
lasagna work new "Find out why invoice retries run twice" --agent codex
lasagna work new "Draft a release checklist" --agent muse --queue
lasagna work list
```

Lasagna creates Git worktrees as needed. For Claude Code, a hook intercepts built-in file edits and recognized Git writes to shared checkouts and directs Claude to retry in a worktree. Codex, Muse and Antigravity receive instructions to call `repo_add` before editing. Those instructions don’t enforce isolation.

Lasagna only grants automatic agent folder trust to its own managed work directories. An agent may still ask you to trust a repository or an output folder.

[Agent setup and recovery](docs/install-and-onboarding.md#choose-an-agent) · [Lasagna MCP tools](docs/user-guide.md#what-the-agent-can-do) · [Updates and removal](docs/user-guide.md#updating-stopping-removing)

</details>

## Build from source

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

[Mac development](macapp/README.md) · [Configuration](docs/install-and-onboarding.md#config) · [Machine security](SECURITY.md) · [Releasing](docs/releasing.md)

## Credits

- [Charlie DiGiovanna](https://github.com/chardigio) built [Pappardelle](https://github.com/chardigio/pappardelle), the inspiration for organizing Claude sessions by task with their tickets and pull requests.
- [Stephen D’Amico](https://github.com/sddamico) created [Brigade](https://github.com/sddamico/brigade), which lets Claude Code delegate tasks to other models in their own CLIs.
- [T3 Code](https://github.com/pingdotgg/t3code) inspired the Mac sidebar, chat and approval cards.
