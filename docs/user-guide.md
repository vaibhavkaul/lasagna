# Using Lasagna

[Get started](../README.md) · [Choose an agent](install-and-onboarding.md#choose-an-agent) · [Workflows and reviews](workflows-and-reviews.md) · [Machines](machines.md)

- [Mac app](#the-mac-app) and [Voice](#voice)
- [Quick New Work](#quick-new-work) and [keyboard shortcuts](#notifications-and-shortcuts)
- [Works](#works) and [messages to Claude](#messages-to-the-agent)
- [Web and phone](#web-and-phone) and [themes](#themes)
- [MCP tools](#what-the-agent-can-do) and [maintenance](#updating-stopping-removing)

## The Mac app

<p align="center">
  <img src="images/chat-light.png" alt="The Mac app in light mode: the works sidebar, a chat with a table of the release PRs and a changes card, and the work's ticket, repo, PRs and reviewers on the right" width="100%">
</p>

**Chat and Terminal** share one agent process. Press ⌘T to switch views. Each sidebar row shows its lead agent. Group works into areas or pin the ones you check most often.

**Codex and Muse.** Chat shows formatted replies from the saved conversation. The menu under the composer shows the model and lists choices from the local CLI catalog. Switching uses the agent’s own `/model` command. Codex applies the new model’s default reasoning effort. Chat shows supported model and effort pickers. Use Terminal for sign-in, hook review, existing terminal drafts and any prompts Chat cannot display in full.

**Activity.** Active means the terminal recently produced output. Quiet means the terminal is open with no recent output. An agent can be quiet while it waits for input. Ended means the agent process exited. Antigravity is experimental and uses Terminal only.

**Sidebar pages.** Completed, Workflows, Machines, Review profiles and Settings all open beside your work list. Press ⌘F to search the current page. Use Back or Esc to return to the previous page, or pick a work directly. Completed lists finished work newest first. Filter by pull requests, tickets or no links. Clicking a linked row opens its first pull request or ticket.

**Standalone files.** In Developer mode a work first saves files outside a repository in its own directory under your code folder, for example `~/code/site-preview`. If the name is taken, Lasagna adds a number. Everyday mode and Developer mode without a code folder default to `~/Documents/Lasagna`. **Settings → Workspace → Standalone files** overrides the location. Existing output folders and Git worktrees stay in place.

**Settings.** Press ⌘, or choose Settings in the sidebar. Choose Workspace, Agents, General, Appearance, Voice or Connections on the left. Find helper models under Agents and web access and Jira under Connections. Machines has its own sidebar entry and shortcut, ⇧⌘M.

### Claude's live chat

<p align="center">
  <img src="images/live-progress-dark.png" alt="A running command with a ticking timer, a subagent's calls nested under it, and a changes card" width="100%">
</p>

- The chat follows the agent as it goes. A long command shows as "Running Bash · 6m 32s" with a ticking timer, "Working · 9m" sits at the foot, and a subagent's calls nest under the call that started it.
- Type in the composer to talk to the agent. Return sends, Shift-Return adds a line, a pasted or dropped screenshot is attached, and Esc interrupts.
- Permission prompts and questions show up as cards: **Allow once**, **Always allow**, **Decline**, or pick an answer. The app checks the prompt is still on the agent's screen first, so an old card can never type into the chat.

### Codex and Muse follow-ups

Chat sends follow-ups to a ready composer. Codex can accept a message during a turn and hold it for the next tool call. If the terminal has a draft or is waiting for setup or approval, Lasagna holds the message for that conversation. **Queued** messages can be cancelled until Lasagna hands them to the agent. If delivery is unconfirmed, check Terminal before sending again. A message Claude holds while it works shows as **Queued** where you sent it. **Send now** has Claude take it right away, as ctrl+x ctrl+s does in its terminal: Claude moves a long-running command to the background to read it.

Type `/` to see common commands for the current agent. Send a command when the agent is idle. Supported results and menus appear above the composer. Commands never wait in the message queue.

When a question or approval appears, select a row and confirm the highlighted answer. A question may have a note field or a separate review step. If the prompt changes, review the new choices before answering. For permissions, check the command and whether the selected option applies once or changes future approvals. A partially hidden request needs review in Terminal.

Expand a tool to see the available command, exit code, output excerpt, file changes or links. The session log determines which details are available. For Codex background jobs, **View background terminals** lists current jobs and **Stop all background terminals** stops every background terminal in that work. When Muse shows a single running task, **Select task** opens its stop control. A command can finish after the agent replies. **Exit status unavailable** means the log has no final result yet.

### Claude commands, models and modes

<p align="center">
  <img src="images/slash-menu-dark.png" alt="The / command menu above the composer" width="70%">
</p>

- Type `/` for Claude's commands with autocomplete: Claude Code's own, your commands and skills, the project's and your plugins'. Commands with a screen of their own (`/model`, `/mcp`, `/resume`...) switch you to the terminal.
- Chips under the composer show the model and Claude's permission mode, and switch either with a click. The model list has Claude Code's aliases (Fable, Opus, Sonnet, Haiku), the models your Claude settings name, and **Other…** for any model ID.

### Other models (brigade)

When Claude leads a work, with [brigade](https://github.com/sddamico/brigade) set up it can hand tasks to other models in their own CLIs: sol in Codex, neon in Antigravity and the rest of brigade's roster. Ask for a second opinion, a review or some research in parallel, and the reply comes back into the chat as its own card, with the model it ran on.

- **Settings → Agents → Helper Models** shows Brigade setup and each provider’s models. **Install Brigade** uses mise when available. Otherwise Lasagna verifies the GitHub release archive against its published SHA-256 digest and installs the binary in `~/.local/bin`. The selection guides Claude through its work instructions. It does not enforce a permission boundary.
- New work has a **Helpers** switch to turn them off for one work.
- Lasagna gives Claude the brigade tools directly. You can leave your existing Claude plugins in place.

### Voice

On a Mac, open **Settings → Voice**, choose a model and click **Set up**. Lasagna uses Homebrew to install whisper.cpp if needed and downloads the selected Whisper large-v3-turbo model. The compact model takes about 570 MB and the full one about 1.6 GB. Use **Try it** to check the microphone. **Remove** frees the model’s disk space.

In Claude Code, Codex or Muse Chat, hold Right Option while Lasagna is in front. You can choose a different key in Settings. You can also hold the microphone button, or use ⌥⌘V to start and stop recording. Transcription runs on the Mac. Lasagna inserts the text at the cursor so you can edit it before sending. By default, the daemon unloads the model after two hours of inactivity. Change this with `voice.idle_minutes` in the config.

### Diffs and pull requests

<p align="center">
  <img src="images/diff-dark.png" alt="The diff view: files on the left, coloured hunks on the right" width="100%">
</p>

- A turn that edited files ends with a card, "3 changed files +71 −2". **Open diff** shows the work's branch against main, per repo and per file.
- **Commit & PR** in the header commits the work's changes, pushes and opens a pull request.

### Quick new work

<p align="center">
  <img src="images/quick-new-work-dark.png" alt="The Quick new work panel floating over the desktop: a summary about adding retries to the billing-service webhook client, with pills for the repo, This Mac with room for 2, Plan mode, Pair with Dana's profile, Jira ticket and 1 screenshot, and the keys to start, plan first, start and open, add a line or close" width="80%">
</p>

Press ⌥⌘N in any app and a floating panel opens over whatever is in front, on every Space and over full-screen apps, without bringing Lasagna's window forward. Change the shortcut in Settings > General > Quick new work; File > Quick New Work… and the menu bar item open it too.

- Type what the work is. Pick a machine and an installed agent. You can also attach a screenshot or link a ticket. Claude works offer Plan mode and pairing.
- ↩ starts it, ⇧↩ starts a Claude work in plan mode, ⌘↩ starts it and opens it in the main window, and ⌥↩ adds a line. Esc or a click outside closes the panel and keeps the draft.
- After a start, a small note at the top right says what started, with **Open**. It fades after four seconds and never takes the focus.

### Notifications and shortcuts

- Notifications tell you when a work needs you, with Allow and Decline right in the notification. The menu bar and Dock badge count what's waiting.
- Right-click a work to pin it, edit it, add a link, get a review profile's take, open its folder or terminal, or complete it.
- **Work areas:** group works in the sidebar into named, coloured areas (Billing release, Infra, Personal). Drag a work to reorder it or into another area, drag an area's header to reorder areas, or right-click a work › Move to Area. The button beside New work makes an area; dropping a dragged work on **Drop here for a new area** makes one with that work in it. Collapse an area and it still says how many of its works need you. New work starts in Unsorted. The web UI shows the same areas.
- **Priorities:** right-click a work › Priority to mark it Now, Next or Later; works without one are in the Backlog. Inside an area, Now comes first, then Next, Later and the Backlog. The **By area / By priority** switch above the list groups the works by priority instead, each showing its area; new work started from that view goes to Now; drag a work onto Now, Next, Later or Backlog to change it. The web UI doesn't show priorities yet.
- **Work windows:** ⌘-click a work, right-click it › Open in New Window, or press ↗ in its header to give it a window of its own: just its chat and composer, sized and tiled like any Mac window, listed in the Window menu by repo and summary. The sidebar marks it, and clicking it brings that window forward. ↙ or ⌘W moves it back. View › Arrange Work Windows puts them side by side, and they reopen where they were at the next launch (Settings › General). In the web UI, a work's menu has Open in new tab.
- The button at the top of the sidebar (or ⌃⌘S) folds it away; it comes back from the button in the work's header, at the width you left it. The web UI does the same on wide screens.
<table>
  <tr>
    <td width="45%"><img src="images/work-window-dark.png" alt="A work in a window of its own: just its chat and composer, with its header chips"></td>
    <td width="55%"><img src="images/sidebar-collapsed-dark.png" alt="The main window with the sidebar folded away: the chat and the work's details panel fill the window"></td>
  </tr>
</table>

- ⌘N new work · ⌘E edit · ⌘L link · ⌘⌫ complete · ⌘K go to a work · ⌘F search · ⌘1 to ⌘9 jump · ⌥⌘↑ ⌥⌘↓ previous and next · ⌘T terminal · ⇧⌘M Machines · ⌃⌘S hide or show the sidebar · ⌥⌘L bring Lasagna forward from anywhere · ⌥⌘N quick new work from anywhere (a floating panel; ↩ start, ⇧↩ plan first, ⌘↩ start and open) · ⌘, settings.

The app is ad-hoc signed. Installed by `install.sh` it opens straight away; downloaded in a browser, macOS wants you to click **Open Anyway** once in System Settings > Privacy & Security.

## Works

A *work* is one piece of work: a summary you can edit, a folder with one lead agent, and any number of tickets, repos, PRs and docs.

- **Its own branch.** Claude's guard creates a worktree before edits and refuses writes aimed at a main checkout. Other agents are instructed to call `repo_add` and use its worktree before repository writes; this instruction is not an enforced guard.
- **Tickets.** Put a key in the summary (`WEB-142 speed up login`) to link it, or name a Jira space to have one made. Lasagna uses `acli` if it's logged in, otherwise Claude's Atlassian connector.
- **Links.** Claude hooks can pick up PRs, tickets and documents automatically. Agents can also use Lasagna’s MCP tools to attach links. You can add a link yourself with ⌘L.
- **Screenshots.** Paste or drop one when starting a work. Claude can read it in chat. Other agents receive its path in their first prompt.
- **Hand-offs.** Ask the agent to create a new work for a separate task. It can include a hand-off note and queue the work for later. A child work inherits its parent’s agent unless you pick another.
- **Resume.** Closing the UI leaves the agent running. Lasagna reconnects to the live terminal when possible. If the process has exited, resume the saved conversation. With no saved ID, confirm **Start fresh** to keep the work’s files and tickets and start another conversation.
- **Finish.** Save any output you want to keep and push your commits before choosing **Complete**. Completion stops the agent and cleans up the work’s temporary folder, worktrees and local branches. Open **Completed** and select a card to see its details, links, and any saved local conversation. Return opens the first search result. Back takes you to the same search and filter. Terminal-only work has no saved Chat transcript, and viewing a completed work leaves remote machines asleep. Lasagna warns you about changes that exist only in the work.

### Messages to the agent

<p align="center">
  <img src="images/delivery-dark.png" alt="Three Before PR cards whose findings went to the agent: one still Sending to the agent, one Sent to the agent with a quiet Send again, and one that Didn't reach the agent, with a Send again button" width="70%">
</p>

For Claude works, Lasagna sends messages of its own: a Before round's findings, the concerns on a plan, a take's findings to fix, what a pairing review profile noted, a workflow's words and the note for a new screenshot. Each one is a delivery:

- It goes in only at the agent's prompt, once the agent has finished its turn and its input box is empty, so it never types over a draft of yours.
- It counts as delivered only when the agent's transcript shows a turn with it. Until then the card says **Sending to the agent…**, then **Sent to the agent**.
- If no such turn shows, it's tried again, three times in all. Then the card says **Didn't reach the agent** (hover for why) with **Send again**. A delivered message keeps a quiet **Send again** too.
- Deliveries still on their way pick up again after a restart.

## Web and phone

<p align="center">
  <img src="images/phone-sheet-dark.png" width="40%" alt="Open on Phone for the billing release with a sample single-use login link and Wi-Fi selected">
</p>

While Lasagna’s daemon is running, the local web UI is available at `http://127.0.0.1:7433` by default. To open it from your phone or another device, turn on **Allow access from other devices** in Settings → Connections, or run `lasagna web on` (`lasagna web off` turns it off again, and `lasagna web` prints the links).

The web UI lets you start works, read chat, change models, open the terminal and review diffs. Claude works also have approval cards, plans and pairing. On a phone, select a work from the list to open it. The terminal adds keys such as Esc, Ctrl-C and the arrows. Dictation through Lasagna’s Voice feature is available in the Mac app.

**Open on Phone.** View > Open on Phone…, the menu bar item or the phone button in a work's header shows the link as a QR code. Scan it and that work opens on your phone (from the menus with no work in front, Lasagna's works list). Lasagna lists addresses in the 100.64.0.0/10 range first. Choose an address your phone can reach over your VPN or local network. Pick another under **Address** and the sheet remembers it. **Copy link** and **Share…** are there too, and with web access off the sheet says so and offers **Turn on**.

With it on, the daemon listens on every network interface of this machine, on the daemon's port (`web.port` in `~/.lasagna/config.yaml` picks another). The link it gives for other devices uses this machine's VPN address when it has one, otherwise its main IP address; set `web.host` to use a name or a different address instead. Lasagna only gives you the link: making sure your other devices can reach this machine is up to you. [Joined machines](machines.md) connect through the same address.

**Open on Phone** creates a single-use code that expires after 10 minutes. Reopen the sheet for another code. The expiry applies to the code itself. A signed-in browser can still access Lasagna, including other works, after those 10 minutes.

Links printed by `lasagna web` or copied from Connections can include your daemon’s reusable token. Keep both kinds of links private. The links use HTTP, so use a trusted network or an encrypted VPN.

## Themes

<table>
  <tr>
    <td><img src="images/themes/lasagna-dark.png" alt="The Lasagna theme, dark"></td>
    <td><img src="images/themes/lasagna-light.png" alt="The Lasagna theme, light"></td>
    <td><img src="images/themes/terminal-dark.png" alt="The Terminal theme: green monospace text on black"></td>
  </tr>
  <tr>
    <td><img src="images/themes/msdos-dark.png" alt="The MS-DOS theme: white and cyan on blue"></td>
    <td><img src="images/themes/win95-light.png" alt="The Windows 95 theme: grey bevelled panels and a navy title bar"></td>
    <td><img src="images/themes/comrade-dark.png" alt="The Comrade theme: red on black"></td>
  </tr>
</table>

Lasagna has fourteen built-in themes: Lasagna (its own look, the default), Solarized, Dracula, Gruvbox, Monokai, Terminal, MS-DOS, C64, Windows 95, Windows 3.1, Workers Unite, Comrade, NyC and High contrast. Each has a light and a dark side, and colours the terminals too. Pick one in the Mac app or web UI under Settings > Appearance, or from the command line:

```sh
lasagna theme list            # the themes, with the one in use marked
lasagna theme "Windows 95"    # use one
lasagna appearance dark       # system, light or dark
```

The choice is one per machine (`appearance.theme` and `appearance.mode` in `~/.lasagna/config.yaml`): the Mac app and the web UI on every device both use it, and switch the moment it changes. Works from a joined machine show in the main's theme.

## What the agent can do

Each work's agent gets instructions in `CLAUDE.md` or `AGENTS.md` and can use Lasagna's MCP tools. Tool availability differs by agent; Claude-only operations remain available only on Claude works.

| Tool | Does |
| --- | --- |
| `work_get` | Reads the work: summary, tickets, repos, PRs, docs, screenshots |
| `work_set_summary` | Rewrites the summary as the work becomes clearer |
| `ticket_link` | Links a ticket (the agent makes new ones with its own Jira tools) |
| `pr_link` | Links an existing PR (the agent opens PRs with `gh pr create`) |
| `link_add` | Adds a doc the automatic linking missed |
| `repo_add` | Gets a worktree of a repo by name, cloning it first on a machine that doesn't have it |
| `attachments_list` | Lists your screenshots |
| `work_create` | Spins off a new work with a hand-off note |
| `work_move` | Moves the work to another of your machines when you ask it to, after Claude Code asks for your OK; the move starts once the agent ends its turn |
| `box_read`, `box_find`, `box_grep` | Read, list and search build output that stays on the work's build box |

Create and manage work from the command line with `lasagna work new|list|show|summary|link-ticket|attach|complete`; `work new` accepts `--agent <id>` (see `lasagna --help`).

## Updating, stopping, removing

<table>
  <tr>
    <td width="50%"><img src="images/update-available-dark.png" alt="The update window: the new version's release notes, joined machines that are behind with Update it too, and Install and Relaunch"></td>
    <td width="50%"><img src="images/settings-general-light.png" alt="Settings > General: login and launch options, which notifications to get, and Updates with automatic checks, automatic installs and the channel"></td>
  </tr>
</table>

| To | Do |
| --- | --- |
| Update | In the Mac app, **Lasagna > Check for Updates…**. It shows the release notes and installs with **Install and Relaunch**: download, check against the release's checksums, install, relaunch. Agents keep running; only the app and the daemon restart. Without the app, `lasagna update`. Joined machines that are behind are listed with **Update it too**, and **Update all** in Machines updates them from the main. |
| Choose how | Settings > General > Updates: check automatically (on by default), download and install automatically (then the sidebar shows **Restart to update** and nothing restarts by itself), and the channel: Stable, or Beta for pre-releases too. |
| Go back | Settings > General > Updates > **Revert to vX**, or `lasagna update --revert`. The last update keeps the version it replaced in `~/.lasagna/previous/`. |
| Stop everything | `lasagna stop`. It lists what it will end and asks first. Your works are kept, and opening one resumes it. |
| Remove everything | `lasagna uninstall`. It lists what goes, and won't run while a work holds changes that exist nowhere else. |
