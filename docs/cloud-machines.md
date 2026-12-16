# Cloud Lasagna machines: daemon API

A **cloud Lasagna machine** is a box that runs agents, not only builds: Lasagna, Claude Code, gh and tmux are installed on it, its daemon joins this Mac as a node, and works run there like on any joined Mac. It is one of:

- a box at a provider (Daytona for now): a new one, a build box turned into a machine, or a sandbox made elsewhere and adopted (Lasagna adds its labels);
- a host from `~/.ssh/config` (provider `ssh`), which Lasagna can't start or stop.

This page lists the main daemon's endpoints for the Settings > Machines UI. Types are in `internal/api/lasagnamachines.go`, client methods in `internal/client/lasagnamachines.go`, and `lasagna machine help` drives the same calls from a terminal. All of them take the usual auth.

## Stages

A machine goes through six stages, in order. Each is safe to run again, and `POST .../resume` picks up at the first one that isn't done.

| Stage | What it does | Waits for the person |
| --- | --- | --- |
| `install` | apt tools (tmux, git, gh, curl, git-crypt, socat), Claude Code, Lasagna at this Mac's version, and what its repos need | no |
| `connect` | starts the box's daemon (a systemd unit where it can), opens the way back to this Mac, and joins it as a node | no |
| `signin` | GitHub and Claude on the box | yes, until both are signed in |
| `repos` | clones the chosen repos into `~/work` | yes, until `POST .../repos` |
| `claude` | copies the chosen parts of `~/.claude` | yes, until `POST .../claude-setup` |
| `check` | runs `lasagna setup --checks-json --cloud` there | only when a required check fails |

Stage states: `pending`, `running`, `waiting` (needs the person), `done`, `failed`. A running stage's `step` says what it's doing; a failed one has `error` and `log_tail`.

The way back to this Mac (`transport`) is `ssh-forward` (`ssh -R 7434:<this daemon>`) on hosts whose sshd allows it, and `relay` on Daytona, whose gateway refuses `-R`: `lasagna relay` on the box listens on `127.0.0.1:7434` and carries each connection over the ssh session's stdin and stdout. The relay is reopened before Daytona's ssh token expires (hourly).

## Endpoints

`{p}/{id}` is the provider and box id (`ssh` and `ssh-<alias>` for an SSH host). Most calls return the machine's `MachineSetup`.

| Method and path | Body | Returns |
| --- | --- | --- |
| `GET /machines` | | the existing list; a cloud machine's `CloudBox` now has `role` (`build` or `machine`), `asleep` and `machine` (`MachineSetup`), and its node row is merged with it |
| `GET /machines/adoptable` | | `[]AdoptableBox`: Lasagna build boxes and other sandboxes in each provider's account, with `lasagna`, `role`, `ephemeral` (can't be adopted) and `price_per_hour` |
| `GET /machines/ssh-hosts` | | `[]SSHHostOption`: aliases in `~/.ssh/config` as `ssh -G` resolves them, `added` when already a machine |
| `POST /machines/lasagna` | `MakeMachine`: `provider` and one of `id`, `alias` or `new` (`{name, vcpu, memory_gib}`), optional `sleep_minutes` | `MachineSetup`; the stages start in the background |
| `GET /machines/repo-options` | | `[]RepoOption`: this Mac's repos with `origin`, `git_crypt`, `unlocked`, `env_files` |
| `GET /machines/claude-setup` | | `ClaudeInventory`: `items` with `id`, `kind`, `name`, `detail`, `has_secret`, `mac_path`, `default`, `size` |
| `GET /machines/cloud/{p}/{id}/machine` | | `MachineSetup` |
| `POST .../machine/resume` | | `MachineSetup`; failed stages go back to pending and run again |
| `POST .../machine/wake` | | `MachineSetup` once the box runs, its daemon is up and it has rejoined |
| `PUT .../machine/sleep` | `{sleep_minutes}` (1 or more) | `MachineSetup` |
| `GET .../machine/signin[?probe=1]` | | `MachineSignIns` (`github`, `claude`); `probe=1` asks the box first |
| `POST .../machine/signin/github` | empty, or `{token}` | `SignIn`: `state` `waiting` with the device `code` and `url`, or `signed-in` |
| `POST .../machine/signin/claude` | empty, or `{token}` (a `CLAUDE_CODE_OAUTH_TOKEN`), or `{token, token_kind: "api_key"}` | `SignIn`: `waiting` with the `url` to open, or `signed-in` |
| `POST .../machine/signin/claude/code` | `{code}`: the code Claude's page showed | `SignIn` once Claude has it |
| `POST .../machine/repos` | `MachineRepos`: `repos: [{name, git_crypt_key, env_files}]`; empty skips the stage | `MachineSetup` |
| `POST .../machine/claude-setup` | `CopyClaude`: `items: [id...]`; empty skips the stage | `MachineSetup` |
| `POST .../machine/check` | | `MachineSetup` with `checks` (`name`, `ok`, `optional`, `detail`, `fix`) |
| `POST .../machine/check/fix` | `{name}` | `MachineSetup` after the fix and a re-check |
| `DELETE /machines/cloud/{p}/{id}` | | the existing destroy: it signs the box out of gh and claude first; an SSH host is only forgotten |

Tokens, codes, git-crypt keys and `.env` contents go to the box only. They are never logged or returned. Nothing secret is copied unless it is chosen: `.env` files one by one, a git-crypt key per repo, and Claude items with `has_secret` are never ticked by default (nor `mac_path` ones, which name paths on this Mac).

## Sleep and wake

This Mac decides. While any work on the machine is running or waiting on the person, it keeps the box awake (Daytona's idle timer is reset, and its lifetime countdown restarted, so there is no 24-hour cap). `sleep_minutes` (30 by default) after its last work goes idle, the box is stopped and `asleep` is set. Opening, messaging or approving in a work there, or making a new one on it, wakes it: the box starts, its daemon is restarted when there's no systemd unit, the transport reopens and the node rejoins. A provider idle stop of 4 hours stays on the box as a backstop in case this Mac is away.

Settings > Machines can show each machine's provider and `role`, `asleep`, and the price per hour from `GET /machines/adoptable` or the existing `CloudBox` fields.
