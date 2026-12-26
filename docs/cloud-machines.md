# Cloud Lasagna machines: daemon API

A **cloud Lasagna machine** runs works on a remote Linux host. Lasagna installs gh, tmux, Lasagna and the selected agent CLIs, then joins that machine to this Mac. Choose Claude Code, Muse or Codex. A build-only box gets no agent. The host can be one of the following.

- a box at a provider (Daytona or AWS): a new one, a build box turned into a machine, or a sandbox made elsewhere and adopted (Lasagna adds its labels);
- a host from `~/.ssh/config` (provider `ssh`), which Lasagna can't start or stop.

This page lists the main daemon's endpoints for the Machines UI. Types are in `internal/api/lasagnamachines.go`, client methods in `internal/client/lasagnamachines.go`, and `lasagna machine help` drives the same calls from a terminal. All of them take the usual auth.

## Stages

A machine goes through four stages, in order. Each is safe to run again, and `POST .../resume` picks up at the first one that isn't done.

| Stage | What it does | Waits for the person |
| --- | --- | --- |
| `install` | apt tools (git, gh, curl, socat and optional git-crypt), tmux 3.4 or newer (from backports, or built from source on older images such as Ubuntu 22.04), the selected CLIs, optional mise and Lasagna at this Mac's version | no |
| `connect` | starts the box's daemon (a systemd unit where it can, which leaves the agents' tmux running when the daemon restarts), opens the way back to this Mac, and joins it as a node | no |
| `signin` | GitHub and the default agent on the box | yes, until both are signed in |
| `check` | runs `lasagna setup --checks-json --cloud` there, adding `--agent muse` or `--agent codex` when selected | only when a required check fails |

The `agent` in `MachineSetup` is the machine default. `installed_agents` is the last observed inventory, or null before discovery. Existing conversations keep their original agent. New machines default to 60 minutes of idle time before sleeping.

Agent discovery is per machine. A work can use a non-Claude agent only when that CLI is installed on its destination; a move checks this before transferring the work. In the Mac app or web UI, choose an agent in New Work or set that machine's default in Settings > Agents. Use **Agents on this machine** to install, sign in, change the default or refresh availability. Older Lasagna nodes that do not report agent availability cannot receive works explicitly assigned to a newer agent.

Codex, Muse and Antigravity run in their native terminal and get per-work instructions and MCP configuration. Codex and Muse also support Chat on updated machines. Antigravity remains experimental and terminal-only. Claude’s permission cards, plan mode and automatic write guard remain specific to Claude. Use `repo_add` before repository writes; the instruction to do this does not prevent edits in a shared checkout if an agent ignores it. Ordinary folders remain usable directly. Antigravity is available only through manual installation.

No repos are chosen up front. A machine's code folder is `~/work`. When a work moves there and the machine lacks one of its repos, `work.move.in` clones it from the origin the move carries (over https with the box's `gh` sign-in when it has one), runs `mise trust` and `mise install` when the repo has a mise config, and registers it; a git-crypt repo stays locked until its key comes. A work's agent asking for a repo the machine lacks (`repo_add`) gets the origin from the main with the `repo.origin` request and clones it the same way, then tells the main with `repo.cloned`. Either way the main then asks the user, on the work, whether to copy that repo's `.env` files and git-crypt key from the main's checkout (approval kind `repo_secrets`). Approved, they go in the body of `POST /works/{id}/repo-secrets` to the machine, which unlocks the checkout, decrypts the work's worktree and writes the `.env` files to both. Machines advertise this with the `clone-repos` feature; a work can't move to an older one that lacks a repo.

Stage states: `pending`, `running`, `waiting` (needs the person), `done`, `failed`. A running stage's `step` says what it's doing; a failed one has `error` and `log_tail`.

The way back to this Mac (`transport`) is `ssh-forward` (`ssh -R`) on hosts whose sshd allows it, and `relay` on Daytona, whose gateway refuses `-R`: `lasagna relay` on the box listens and carries each connection over the ssh session's stdin and stdout. Both end at this daemon's node socket (`<state>/nodes.sock`), which serves only `/nodes/join`, `/nodes/connect` and `/nodes/renew` over TLS 1.3, never the rest of the daemon. On the box they listen on `~/.lasagna/main.sock` (in a 0700 folder); a forward falls back to `127.0.0.1:7434` when the box's sshd won't forward a unix socket, which is safe because the box checks this Mac's certificate. The relay is reopened before Daytona's ssh token expires (hourly). AWS boxes use `ssh-forward`; when an old forward still holds the socket or port on the box (say, after this Mac's daemon restarted), it is cleared and the forward opened again.

Connect joins the box with an invite sent on the ssh session's stdin (never on a command line), so the box learns this Mac's certificate pin from the same ssh it trusts. A machine that joined before node connections were encrypted is moved over on its next Connect, which runs by itself when this daemon starts: the box gets this Mac's Lasagna, its daemon restarts, and it joins again. See [SECURITY.md](../SECURITY.md).

Use `POST /machines/lasagna/options` for multiple agents and developer tools. Older clients can use `POST /machines/lasagna/agent` for a single agent. An older daemon rejects this endpoint before provisioning. It would silently ignore the new field on the original endpoint and install Claude Code. Unsupported agents are rejected before the daemon allocates a box or pins an SSH key.

## Endpoints

`{p}/{id}` is the provider and box id (`ssh` and `ssh-<alias>` for an SSH host). Most calls return the machine's `MachineSetup`.

| Method and path | Body | Returns |
| --- | --- | --- |
| `GET /machines` | | the existing list; a cloud machine's `CloudBox` now has `role` (`build` or `machine`), `asleep` and `machine` (`MachineSetup`), and its node row is merged with it |
| `GET /machines/adoptable` | | `[]AdoptableBox`: Lasagna build boxes and other sandboxes in each provider's account, with `lasagna`, `role`, `ephemeral` (can't be adopted) and `price_per_hour` |
| `GET /machines/ssh-hosts` | | `[]SSHHostOption`: aliases in `~/.ssh/config` as `ssh -G` resolves them, `added` when already a machine, `reachable` from a 3-second dial of each host's port (left out for one behind a proxy) |
| `POST /machines/ssh-hosts/hostkey` | `{alias}` | `SSHHostKey`: the `key` the host shows now (fetched through the person's own ssh setup, proxies too, into a throwaway known_hosts), its `type` and SHA256 `fingerprint`, `pinned` when Lasagna already pins that key, `changed` when it pins a different one. Nothing is pinned |
| `POST /machines/lasagna/options` | `MakeMachine` with `agents` including the default `agent`, and `developer_tools` (a subset of `mise` and `git-crypt`, empty for neither) | `MachineSetup` |
| `POST .../machine/agents` | `action` of `refresh`, `install` or `default`. Supply `agent` for install and default | Updated `MachineSetup` |
| `POST /machines/lasagna` or `POST /machines/lasagna/agent` | `MakeMachine` with `agent` (`claude` by default, `muse` or `codex`), `provider` and one of `id`, `alias` or `new` (`{name, vcpu, memory_gib}`), optional `sleep_minutes`; for an SSH host, `host_key` (the confirmed key from `.../hostkey`), which may be left out only when Lasagna already pins a key for it | `MachineSetup`; the stages start in the background |
| `GET /machines/cloud/{p}/{id}/machine` | | `MachineSetup` |
| `POST .../machine/resume` | | `MachineSetup`; failed stages go back to pending and run again |
| `POST .../machine/wake` | | `MachineSetup` once the box runs, its daemon is up and it has rejoined |
| `PUT .../machine/sleep` | `{sleep_minutes}` (1 or more) | `MachineSetup` |
| `POST .../machine/sleep-now[?force=1]` | | `MachineSetup` once the box is stopped; 409 while a work there is busy unless `force=1`, 400 for an SSH host |
| `GET .../machine/signin[?probe=1]` | | `MachineSignIns` with `github` and installed agents. The `claude` field remains for older clients. With `probe=1`, the machine checks the selected login using Claude auth status and token verification, `codex login status` or `muse usage --json` |
| `POST .../machine/signin/github` | empty, or `{token}` | `SignIn`: `state` `waiting` with the device `code` and `url`, or `signed-in` |
| `POST .../machine/signin/muse` or `POST .../machine/signin/codex` | empty, for an installed CLI | A device `code` and `url` while waiting for browser approval. No token option |
| `POST .../machine/signin/claude` | empty, or `{token}` (a `CLAUDE_CODE_OAUTH_TOKEN`), or `{token, token_kind: "api_key"}` | `SignIn`: `waiting` with the `url` to open, or `signed-in`. A token also reaches tmux sessions already open on the box, and idle agents there are restarted to pick it up |
| `POST .../machine/signin/claude/code` | `{code}`: the code Claude's page showed | `SignIn` once Claude has it |
| `POST .../machine/check` | | `MachineSetup` with `checks` (`name`, `ok`, `optional`, `detail`, `fix`) |
| `POST .../machine/check/fix` | `{name}` | `MachineSetup` after the fix and a re-check |
| `DELETE /machines/cloud/{p}/{id}` | | the existing destroy: for a running box, attempts sign-out of GitHub and configured agents first. An SSH host is then forgotten |

## Host keys

Every ssh connection to a box, Mutagen's too, uses Lasagna's own known_hosts files (never `~/.ssh/known_hosts`) with `StrictHostKeyChecking yes`:

- An SSH host's key is fetched when it's added; the person checks its fingerprint and confirms it, and only then is it pinned. Hosts added before this keep the key ssh stored on their first connection.
- An AWS machine's host key is made on this Mac and pinned before it first boots (see [aws-provider.md](aws-provider.md)).
- Daytona's ssh gateway key is the gateway's, not the sandbox's, and Daytona publishes it nowhere Lasagna can read beforehand, so it's trusted on first use per gateway host and port, then required.

A box showing a different key from the one pinned fails with an error saying its identity changed; Lasagna never re-trusts a key by itself. Re-adding the host, after checking the new fingerprint, replaces the pin.

Tokens, codes, git-crypt keys and `.env` contents go to the box only. They are never logged or returned. Nothing secret is copied unless you approve it: a repo's `.env` files and git-crypt key go only after its `repo_secrets` approval.

## Sleep and wake

This Mac decides. While any work on the machine is running or waiting on the person, it keeps the box awake (Daytona's idle timer is reset, and its lifetime countdown restarted, so there is no 24-hour cap). `sleep_minutes` (60 by default) after its last work goes idle, the box is stopped (Daytona stop, EC2 stop) and `asleep` is set. Plain build boxes are left alone: they keep the provider's idle stop and lifetime. A Daytona provider idle stop of 4 hours stays on a machine as a backstop in case this Mac is away.

These wake a sleeping machine: opening, messaging or approving in a work there, making a new one on it, moving a work to or from it, and a workflow whose rule now matches a work there (this Mac re-reads the PRs the works had when the box went to sleep, so a rule on, say, a merge still fires). Waking starts the box, restarts its daemon when there's no systemd unit, reopens the transport and rejoins the node. Then the agents of works that were running when it went to sleep are resumed, before the message or approval that woke it is passed on.

A message sent to a work there in the two minutes after a wake goes through the node's delivery ledger rather than straight to the terminal: it is typed in only when the agent shows its prompt, tried again if no turn starts, and marked failed (the app shows Send again) if the agent never gets to its prompt, for example because Claude is sitting on its sign-in screen. The send answers once the message is delivered or has failed, up to two and a half minutes.

A work stuck starting because Claude isn't signed in on the machine doesn't count as busy, so a machine left signed out still sleeps.

For terminal-only agents, **Active** and **Quiet** reflect recent terminal output while the pane remains open; **Ended** means the pane exited. Quiet does not establish that the agent finished or that the machine can sleep.

`lasagna machine sleep <name> [--force]` sleeps a machine now.

The Machines view shows each machine's provider, `role`, `asleep` state and hourly price, from `GET /machines/adoptable` or the existing `CloudBox` fields.
