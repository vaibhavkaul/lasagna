<h1 align="center">Lasagna</h1>

<p align="center">
  <b>Run a stack of Claude Code agents, on one Mac or several, without losing track of any of them.</b>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#the-mac-app">Mac app</a> ·
  <a href="#more-machines">More machines</a> ·
  <a href="#web-and-phone">Web and phone</a> ·
  <a href="https://github.com/vaibhavkaul/lasagna/releases/latest">Latest release</a>
</p>

<p align="center">
  <img src="docs/images/hero-pair-dark.png" alt="Lasagna for Mac: works on the left, an agent's chat in the middle, and on the right the pairing tab for Dana's review profile, a simulation with a robot badge on its avatar, noting an uncapped retry loop with Send to agent and Ignore" width="100%">
</p>

You've got five things on the go: a bug, two PRs waiting on review, a ticket nobody's started and a question for the platform team. Lasagna gives each one its own Claude, its own git worktrees and its own branch, and keeps its tickets, PRs, docs and screenshots together. One glance tells you which agent is working, which is done, and which is waiting for you to say yes.

## Highlights

| | |
| --- | --- |
| **One agent per piece of work** | Each work gets its own Claude, worktrees and branch, so agents never trip over each other. [More](#works) |
| **Agents as a chat** | The Mac app shows each agent as a live chat, with approval cards, a `/` command menu, model and mode pickers and diffs. [More](#the-mac-app) |
| **More machines, more agents** | Add your other Macs and send work to whichever has room. Settings > Machines shows each one's CPU, memory and room for more agents. [More](#more-machines) |
| **Links itself** | Tickets, PRs, docs and screenshots attach to the right work as the agent goes. [More](#works) |
| **Review profiles** | Simulations of how the people you work with review, built from GitHub. Agents plan with them in mind, and you can get a profile's take on a plan, diff or PR first. Never posted anywhere as the person. [More](#review-profiles) |
| **Workflows** | "When checks fail, tell the agent to fix them." Your own rules for what happens when a PR or ticket changes. [More](#workflows) |
| **You approve what leaves** | Tickets and PRs wait for your yes in a bar across every window, whatever mode Claude runs in. Approvals never expire, and you can auto-approve the ones you trust. [More](#approvals) |
| **Messages that arrive** | What Lasagna tells an agent goes in at its prompt and counts only once its transcript shows it. If it doesn't get there, the card says so, with Send again. [More](#messages-to-the-agent) |
| **Quick new work** | ⌥⌘N in any app opens a floating panel: say what the work is, press Return. [More](#quick-new-work) |
| **Anywhere** | A Mac app, and a web UI for your phone and other devices that does what the app does. Open on Phone shows the link as a QR code. [More](#web-and-phone) |

## Install

You need macOS or Linux with [Claude Code](https://claude.com/product/claude-code), `git`, `tmux` 3.4+ and the GitHub CLI `gh`, logged in. Setup checks all of it and helps fix what's missing.

```sh
curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
lasagna setup
```

Then open **Lasagna** from your Applications folder (or run `lasagna app`), press ⌘N, and say what you're working on. Not on a Mac? Run `lasagna` for the web UI's link. The full walk-through is in [Getting started](#getting-started).

## Contents

- [Getting started](#getting-started)
- [The Mac app](#the-mac-app): [chat](#a-live-chat-with-each-agent) · [commands and pickers](#commands-models-and-modes) · [other models](#other-models-brigade) · [diffs and PRs](#diffs-and-pull-requests) · [quick new work](#quick-new-work) · [shortcuts](#notifications-and-shortcuts)
- [Works](#works): tickets, links, hand-offs, finishing · [approvals](#approvals) · [messages to the agent](#messages-to-the-agent)
- [Workflows](#workflows)
- [Review profiles](#review-profiles): profiles, takes, [pairing](#pair-with-a-review-profile)
- [More machines](#more-machines) · [cloud machines](#cloud-machines)
- [Build boxes](#build-boxes)
- [Web and phone](#web-and-phone)
- [Themes](#themes)
- [What the agent can do](#what-the-agent-can-do)
- [Updating, stopping, removing](#updating-stopping-removing)
- [How it works](#how-it-works)
- [Releasing](#releasing)
- [Credits](#credits)

## Getting started

1. **Install.** One binary goes to `~/.local/bin/lasagna`, and on a Mac the app goes to `~/Applications`:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
   ```

2. **Check the machine.** The installer offers to run this; run it again any time to re-check:

   ```sh
   lasagna setup
   ```

   It checks Claude, `gh`, tmux and git, makes sure each repo Lasagna knows has its mise config trusted and any git-crypt repo unlocked, and works out how to reach Jira. It never touches your Claude settings.

3. **Launch.** On a Mac, open **Lasagna** from Applications or Spotlight, or run `lasagna` (or `lasagna app`). Elsewhere, `lasagna` starts the daemon and prints the web UI's link. The first time, the app asks how you use Lasagna: **Everyday work** starts right away; **Developer** asks where your code lives. Lasagna doesn't scan that folder: it learns each repo the first time a work edits in it, and clones repos a work needs there. Change it later in Settings > Your Lasagna.

4. **Start your first work.** ⌘N in the app (or **New work** in the web UI), say what the work is, press Enter. A Claude starts on it straight away.

5. **Add more machines (optional).** Got another Mac? Join it in two commands: see [More machines](#more-machines).

## The Mac app

<p align="center">
  <img src="docs/images/chat-light.png" alt="The Mac app in light mode: the works sidebar, a chat with a table of the release PRs and a changes card, and the work's ticket, repo, PRs and reviewers on the right" width="100%">
</p>

The same works, with each agent shown as a chat. Lasagna reads Claude's transcript and lays it out as messages, collapsed tool calls ("Worked for 23s") and proper tables. The agents are still real Claude Code sessions in tmux, and ⌘T flips to the agent's terminal whenever you want it.

### A live chat with each agent

<p align="center">
  <img src="docs/images/live-progress-dark.png" alt="A running command with a ticking timer, a subagent's calls nested under it, and a changes card" width="100%">
</p>

- The chat follows the agent as it goes. A long command shows as "Running Bash · 6m 32s" with a ticking timer, "Working · 9m" sits at the foot, and a subagent's calls nest under the call that started it.
- Type in the composer to talk to the agent. Return sends, Shift-Return adds a line, a pasted or dropped screenshot is attached, and Esc interrupts.
- Permission prompts and questions show up as cards: **Allow once**, **Always allow**, **Decline**, or pick an answer. The app checks the prompt is still on the agent's screen first, so an old card can never type into the chat.

### Commands, models and modes

<p align="center">
  <img src="docs/images/slash-menu-dark.png" alt="The / command menu above the composer" width="70%">
</p>

- Type `/` for Claude's commands with autocomplete: Claude Code's own, your commands and skills, the project's and your plugins'. Commands with a screen of their own (`/model`, `/mcp`, `/resume`...) switch you to the terminal.
- Chips under the composer show the model and Claude's permission mode, and switch either with a click. The model list has Claude Code's aliases (Fable, Opus, Sonnet, Haiku), the models your Claude settings name, and **Other…** for any model ID.

### Other models (brigade)

Claude leads each work, and with [brigade](https://github.com/sddamico/brigade) set up it can hand tasks to other models in their own CLIs: sol in Codex, neon in Antigravity and the rest of brigade's roster. Ask for a second opinion, a review or some research in parallel, and the reply comes back into the chat as its own card, with the model it ran on.

- **Settings > Models** shows what's set up (brigade, Codex CLI, Antigravity CLI) with the commands to install and log in to what's missing, brigade's roster with what each model is best for and whether it has room now, and which helpers works may use.
- New work has a **Helpers** switch to turn them off for one work.
- Lasagna hands brigade's tools to each agent itself, so there's no Claude plugin to install and your Claude settings stay as they are.

### Diffs and pull requests

<p align="center">
  <img src="docs/images/diff-dark.png" alt="The diff view: files on the left, coloured hunks on the right" width="100%">
</p>

- A turn that edited files ends with a card, "3 changed files +71 −2". **Open diff** shows the work's branch against main, per repo and per file.
- **Commit & PR** in the header commits, pushes and opens a pull request after your OK. The approval card names every file that goes into the commit.

### Quick new work

<p align="center">
  <img src="docs/images/quick-new-work-dark.png" alt="The Quick new work panel floating over the desktop: a summary about adding retries to the billing-service webhook client, with pills for the repo, This Mac with room for 2, Plan mode, Pair with Dana's profile, Jira ticket and 1 screenshot, and the keys to start, plan first, start and open, add a line or close" width="80%">
</p>

Press ⌥⌘N in any app and a floating panel opens over whatever is in front, on every Space and over full-screen apps, without bringing Lasagna's window forward. Change the shortcut in Settings > General > Quick new work; File > Quick New Work… and the menu bar item open it too.

- Type what the work is. The pills under it pick the repo, the machine (with its room), Plan mode, Pair with and a Jira space or ticket keys, and a pasted screenshot is attached.
- ↩ starts it, ⇧↩ starts it in plan mode, ⌘↩ starts it and opens it in the main window, and ⌥↩ adds a line. Esc or a click outside closes the panel and keeps the draft.
- After a start, a small note at the top right says what started, with **Open**. It fades after four seconds and never takes the focus.

### Notifications and shortcuts

- Notifications tell you when a work needs you, with Allow and Decline right in the notification. The menu bar and Dock badge count what's waiting.
- Right-click a work to pin it, edit it, add a link, get a review profile's take, open its folder or terminal, or complete it.
- **Work areas:** group works in the sidebar into named, coloured areas (Billing release, Infra, Personal). Drag a work to reorder it or into another area, drag an area's header to reorder areas, or right-click a work › Move to Area. The button beside New work makes an area; dropping a dragged work on **Drop here for a new area** makes one with that work in it. Collapse an area and it still says how many of its works need you. New work starts in the area of the work you have open. The web UI shows the same areas.
- **Work windows:** ⌘-click a work, right-click it › Open in New Window, or press ↗ in its header to give it a window of its own: just its chat and composer, sized and tiled like any Mac window, listed in the Window menu by repo and summary. The sidebar marks it, and clicking it brings that window forward. ↙ or ⌘W moves it back. View › Arrange Work Windows puts them side by side, and they reopen where they were at the next launch (Settings › General). In the web UI, a work's menu has Open in new tab.
- The button at the top of the sidebar (or ⌃⌘S) folds it away; it comes back from the button in the work's header, at the width you left it. The web UI does the same on wide screens.
<table>
  <tr>
    <td width="45%"><img src="docs/images/work-window-dark.png" alt="A work in a window of its own: just its chat and composer, with its header chips"></td>
    <td width="55%"><img src="docs/images/sidebar-collapsed-dark.png" alt="The main window with the sidebar folded away: the chat and the work's details panel fill the window"></td>
  </tr>
</table>

- ⌘N new work · ⌘E edit · ⌘L link · ⌘⌫ complete · ⌘K go to a work · ⌘F search · ⌘1 to ⌘9 jump · ⌥⌘↑ ⌥⌘↓ previous and next · ⌘T terminal · ⇧⌘M Settings > Machines · ⌃⌘S hide or show the sidebar · ⌥⌘L bring Lasagna forward from anywhere · ⌥⌘N quick new work from anywhere (a floating panel; ↩ start, ⇧↩ plan first, ⌘↩ start and open) · ⌘, settings.

The app is ad-hoc signed. Installed by `install.sh` it opens straight away; downloaded in a browser, macOS wants you to click **Open Anyway** once in System Settings > Privacy & Security.

## Works

A *work* is one piece of work: a summary you can edit, a folder with one Claude in it, and any number of tickets, repos, PRs and docs.

- **Its own branch.** The first time Claude edits a repo, Lasagna gives that work its own worktree and branch, and refuses edits and git commands aimed at your main checkouts.
- **Tickets.** Put a key in the summary (`WEB-142 speed up login`) to link it, or name a Jira space to have one made. Lasagna uses `acli` if it's logged in, otherwise Claude's Atlassian connector.
- **Links itself.** PRs the agent opens, pushes to or reviews, tickets it edits, and artifacts, wiki pages and Google Docs it publishes appear in the work on their own.
- **Screenshots.** Paste or drop them when you start a work, and Claude looks at them first.
- **You approve what leaves.** Creating a ticket or opening a PR waits for your yes, whatever permission mode Claude runs in. See [Approvals](#approvals).
- **Hand-offs.** Tell Claude "make a new lasagna work for the flaky test" and it spins off a new work with a hand-off note and starts it. Say "queue it" or "for later" to leave it waiting for you.
- **Finishing.** Complete a work and its agent stops, its worktrees and local branches go, and its summary, tickets, PRs and docs stay in History. If a branch holds work that isn't pushed anywhere, Lasagna says so and doesn't complete it.
- **Nothing lost.** Quit the UI and the agents keep going. After a reboot, open a work and its Claude picks up the same conversation.

### Approvals

<p align="center">
  <img src="docs/images/approval-bar-dark.png" alt="The approval bar opened to show three waiting approvals: w-324c wants to open a PR in billing-service, w-cac8 wants to create a ticket in Jira WEB, and a work on mini wants to open a draft PR, each with Approve, Decline and View" width="100%">
</p>

Opening a PR or creating a Jira ticket waits for your yes, whatever permission mode Claude runs in. A sneaky `gh pr create` gets bounced to the approved path.

- **The approval bar.** While any work has an approval waiting, a bar sits at the top of every Lasagna window, whichever work you're looking at: "w-324c wants to open a PR in billing-service: [BIL-77] Release notes…" with **Approve**, **Decline** and **View**. More than one stack behind "3 waiting". The work's row in the sidebar gets an **approve** badge, the menu bar item counts them, and each new one sends a notification naming the repo and PR title, or the Jira space and summary, unless that work is already in front of you.
- **They don't expire.** The agent's call waits three minutes for your answer. Then it returns, telling the agent the request is with you and not to retry or work around it, and the approval stays waiting, through a restart too. When you approve, Lasagna opens the PR (commit, push, `gh pr create`) or makes the ticket itself, and tells the agent how it went. Declining tells the agent too.
- **Auto-approve.** Settings > Approvals sets open PRs to **Ask me**, **Auto-approve drafts only** or **Auto-approve all**, and creating Jira tickets to **Ask me** or **Auto-approve**, optionally only in some repos and Jira spaces. A work's own setting, **Auto-approve for this work** in its ⋯ menu (As in Settings, On or Off), wins over these, and its details panel shows it. Before-PR review-profile rules still run first, and each auto-approved action leaves a card in the work's chat. Joined machines use their main's settings.

<p align="center">
  <img src="docs/images/settings-approvals-dark.png" alt="Settings > Approvals: open pull requests set to auto-approve drafts only, Jira tickets set to ask, PRs auto-approved only in billing-service and web, tickets only in the WEB space" width="70%">
</p>

### Messages to the agent

<p align="center">
  <img src="docs/images/delivery-dark.png" alt="Three Before PR cards whose findings went to the agent: one still Sending to the agent, one Sent to the agent with a quiet Send again, and one that Didn't reach the agent, with a Send again button" width="70%">
</p>

Lasagna sends agents messages of its own: a Before round's findings, the concerns on a plan, a take's findings to fix, what a pairing review profile noted, a workflow's words, the note for a new screenshot, and how an approval the agent stopped waiting on went. Each one is a delivery:

- It goes in only at the agent's prompt, once the agent has finished its turn and its input box is empty, so it never types over a draft of yours.
- It counts as delivered only when the agent's transcript shows a turn with it. Until then the card says **Sending to the agent…**, then **Sent to the agent**.
- If no such turn shows, it's tried again, three times in all. Then the card says **Didn't reach the agent** (hover for why) with **Send again**. A delivered message keeps a quiet **Send again** too.
- Deliveries still on their way pick up again after a restart.

## Workflows

<p align="center">
  <img src="docs/images/workflows-page-dark.png" alt="The Workflows page: each rule as a sentence of dropdown pills" width="100%">
</p>

A workflow is a rule of your own: "when X happens to a work, do Y". Open **Workflows** at the foot of the sidebar, type what you want ("when a PR is opened in api, have codex review it, then notify me") and press Return. Lasagna turns the sentence into a rule of dropdown pills, checks every part against what it can really do, and says what it can't ("Lasagna doesn't watch Slack. Closest: New review comments, Changes requested"). Or build it step by step from the pills.

- **When:** a plan is ready, PR opened, ready for review, new review comments, changes requested, approved, merged, closed without merging, checks failed or passed, a ticket's status changed (to any status, or a named one), or a ticket linked. Lasagna sees these between two polls of a work's PRs and tickets, so a work it has only just seen, or the first poll after a restart, fires nothing.
- **In:** any work, a repo, tickets with a prefix (`BIL-`), or a machine.
- **Do, in order:** tell the agent (with `{pr}` `{pr_url}` `{repo}` `{branch}` `{ticket}` `{ticket_status}` `{work}` `{ci_failures}`; it waits until the agent is free), have another model review the PR, request a reviewer, notify you, move the ticket, pin or unpin the work, mark it complete (never with unsaved changes), or switch its build box. **Get a review profile's take** names one or more built review profiles ("Get a take from Dana's and Priya's profiles"); their takes run side by side.
- **Ask me first** puts a "wants to run" card in the work's chat with **Run now** and **Skip**. **Once per PR** (on by default) fires a rule at most once per PR and trigger, and no rule fires more than five times an hour on one work.
- Each firing shows in the work's chat as a card saying why it ran and what it did. The web UI has the same page and cards.
- Rules live in `~/.lasagna/workflows.yaml` on your main machine, and joined machines fire them for their own works. From a terminal: `lasagna workflow list|triggers|add "<sentence>"|on <name>|off <name>|rm <name>`.

### A plan is ready

<table>
  <tr>
    <td width="40%"><img src="docs/images/new-work-plan-dark.png" alt="The New work sheet with the Plan mode switch turned on"></td>
    <td width="60%"><img src="docs/images/plan-held-card-dark.png" alt="A plan held until Start, version 2, with Start, Start in auto mode, a feedback field and Priya's new concern as a checkbox"></td>
  </tr>
</table>

Turn on **Plan mode** when you start a work (the New work sheet, the web UI's form, or `lasagna work new "…" --plan`) and its agent starts in Claude Code's plan mode: it shows you a plan before writing any code. The sheet remembers the last choice for the repo the summary names. While the agent plans, the work's header shows a **Plan mode** pill, and the sidebar says **Plan ready** once a plan waits for you.

**Nothing starts until you say so.** When the agent presents its plan, Lasagna holds it (the agent is told to wait, still in plan mode) and the plan comes as a card above the composer: **Plan ready · nothing started**.

- **Start** tells the agent to present the plan again, lets that through, and approves Claude Code's dialog the "manually approve edits" way, so it never turns on a looser mode for you. **Start in auto mode** approves it in auto mode instead.
- **Send feedback** types what you write, and any concerns you checked, into the agent. It revises the plan and presents it again, held again: the card shows it as **v2**, and so on.
- **Get takes** asks review profiles for their take on the plan, there and then.
- A held plan's card survives a Lasagna restart.
- Rather answer in the terminal? Type there instead ("go", or what to change). The agent presents the plan again and Claude Code's own plan dialog shows in the terminal for you to answer; the card's buttons answer that dialog too. Once you answer from Lasagna again, plans wait on the card as before.

The **Planning** trigger, **A plan is ready**, gets review profiles' takes on that plan. Say "when a plan is ready in billing-service, get Dana and Priya's take and show it with the plan".

- **Show them with the plan** (the default). The held plan's card fills in a **Review profiles' takes** section as they come back ("Getting takes from Dana's and Priya's profiles…" until then): each profile with its concerns, each a checked box with the profile line it comes from, or "no concerns". Send the checked ones as feedback, or Start without them.
- **Revise the plan first.** Lasagna's guard holds the plan back from you while it gets the takes, and sends them to the agent to address before it presents the plan again. One round: the revised plan comes to you, held, and its card says "Shaped by takes from Dana's and Priya's profiles", with what the profiles raised under a disclosure.
- **Never stuck.** Takes that fail or run past three minutes leave the plan as it is, with a note. Starting never waits on them. Takes that come back after the plan started show on the card with their concerns checked and **Send to agent**, which types them in as a message.

<img src="docs/images/plan-after-card-dark.png" width="60%" alt="Dana's two concerns, back after the plan was approved, with Send 2 concerns to agent and Dismiss">

- Plan rules can't ask first, tell the agent (it waits on the plan; send feedback instead) or run steps that need a PR. For now they, and holding plans for Start, work for works on this Mac, where the review profiles are. A joined machine's work shows Claude Code's own plan dialog, which its card answers with **Approve**.

### Before a PR or a commit

<p align="center">
  <img src="docs/images/workflows-before-rule-light.png" alt="A Before rule: When Before a PR is opened in api, get a take from Dana, Priya, fix, then open" width="100%">
</p>

The **Before** triggers, **Before a PR is opened** and **Before a commit**, run ahead of the moment instead of after it. Say "before I make a PR in api, have Dana and Priya review it" and Lasagna makes a rule that gets takes from their review profiles on the diff before the PR goes up.

- **The hold.** Lasagna's guard sees the agent go to open a PR (`gh pr create`, also inside `zsh -lc '…'` and the other wrappers, or Lasagna's own `pr_create`) or commit (`git commit`; rewording the last commit with `--amend` and nothing new isn't a commit). It refuses that call and tells the agent why: "Before this PR opens, Lasagna is getting takes from Dana's and Priya's review profiles (simulated). Wait for the findings." The takes run side by side on the work's current diff.
- **One round.** When they're back, the agent gets one message: what each profile suggests would come up, each labelled "From Dana Ortiz's review profile (simulated)", then "Fix these, then open the PR again." Its next try goes through. If no one would flag anything, the message says so and the next try goes through just the same. The rule holds again once the PR has opened, or once the diff has grown by 150 lines or more since the round. **Before a commit** works the same way, so a run of small commits gets one round, not one each.
- **Never stuck.** Takes that fail or run past three minutes let the PR or commit through, and the card says so.
- **The PR says it.** After a round with findings, the PR description gets a line like "Pre-reviewed against Dana's and Priya's usual asks: added a retry cap, logged the give-up path." The agent is asked to write it; if it doesn't, Lasagna adds "Pre-reviewed against Dana's and Priya's usual asks." to the PR it held as it opens it.
- **The card.** Each round shows in the work's chat: "Before PR: Dana (2 findings, sent to the agent), Priya (no concerns)", then "Fixed, PR opened". Each take also has its own card with the findings.
- A take with **report, don't hold** runs without holding anything. A **Tell the agent** step in a Before rule goes into the hold's reason, so "before each commit, tell the agent to run the linter" asks once per round. Before rules can't ask first, and they can't run steps that need a PR (another model's review, requesting a reviewer, marking the work complete).
- When the agent then opens the PR, Lasagna adds one line to its description: "Pre-reviewed against Dana's review profile (simulated)." It names the profile, never @mentions anyone, and nothing is posted as the person.
- For now, Before rules run for works on this Mac, where the review profiles are. Works on a joined machine aren't held.

<p align="center">
  <img src="docs/images/workflows-before-chat-dark.png" alt="Before PR cards in a work's chat: Dana 2 findings sent to the agent, Priya no concerns, then Fixed, PR opened" width="100%">
</p>

## Review profiles

<p align="center">
  <img src="docs/images/teammates-page-dark.png" alt="The Review profiles page: a card per profile with its top review asks, each avatar wearing a robot badge" width="100%">
</p>

Review profiles are simulations of how the people you work with review and write code, built from their GitHub history, so your agents can plan and write the way they'd want, and you can get a profile's take before you ask for a review. A profile is never the person: everywhere it appears its avatar wears a small robot badge, what it says reads as a report about the profile ("Dana usually asks for a cap on retry loops"), and nothing is posted anywhere as them. Open **Review profiles** at the foot of the sidebar and press **Add review profile**:

- Type their GitHub username. Lasagna looks them up and shows how active they've been in the repos you have in Lasagna; those repos are picked to learn from, and you can add another (`owner/name`).
- Choose what to learn from (their review comments on other people's PRs, their own PRs) and how far back (3 months, 6 months, a year or 2 years).
- **Build profile** runs in the background with `gh`: it reads up to the 400 most recent review comments and the 60 most recent PRs (and says when it capped them), then one Claude pass sums them up as what they ask for in reviews (ranked, each with links to the comments it came from), how they write code, and what they've blocked PRs for. Lasagna checks every link against what it read and drops anything else. The areas they review or touch most come from the files themselves, not the model.
- The profile page lets you edit, add or delete any line. Your edits are marked and kept apart from what was built, so they survive **Refresh…** and the automatic refresh every two weeks.
- **Refresh…** can also change a profile's range or repos, say to go back 2 years; the new settings are kept for later refreshes. Option-click it, or use **Refresh now** in the **…** menu, to build it again as it is.

**Built only from what your GitHub login can already see, and kept on this Mac. Profiles describe how someone reviews and writes code; they don't rate anyone.** (In code, the CLI and the API they are still called teammates.) Each profile is `~/.lasagna/teammates/<login>.md` (readable, with front matter) beside a JSON sidecar and their cached avatar.

**Get a review profile's take.** From a work's **Take** menu, its right-click menu in the sidebar, a profile's page, or a Workflows action, Lasagna reads the work against that profile, picking what to read from where the work is:

- **No changes yet:** the agent's latest plan (or, without one, the work's summary and tickets): the concerns and questions the profile suggests would come up.
- **Changes, no PR:** the diff.
- **A PR open:** the PR's diff, plus a short "what it likely means" for each comment the person already left on it, read with their profile.

<table>
  <tr>
    <td width="55%"><img src="docs/images/teammate-profile-dark.png" alt="Dana Ortiz's review profile, its avatar with a robot badge: what she asks for in reviews, ranked with links to her comments, how she writes code, and what she has blocked PRs for"></td>
    <td width="45%"><img src="docs/images/teammate-take-dark.png" alt="Take cards in a work's chat headed From Dana Ortiz's review profile: findings on a PR and on a plan written in the third person, each tied to a profile line with a box to check"></td>
  </tr>
</table>

Right-click an agent message to get a profile's take on exactly that message. The take is one headless Claude call, or a brigade helper if you pick one, and comes back as a card in the chat: each finding written in the third person and tied to a line of the profile, with a box to check, then **Fix the checked ones** (code) or **Send to the agent** (a plan), or **Dismiss**.

Works on a joined machine get takes too. The take runs on this Mac, where the profiles are: it reads the work's chat and diff from that machine, the card shows in the work's chat here, and **Fix the checked ones** types into the agent there. That machine needs a Lasagna with takes; an older one says to update it. A Workflows take still runs only on works on this Mac, and so do Before rules. When a take can't run, the menu says why.

**Who will review this.** Each work's details panel suggests reviewers whose areas match what the work changes, adds anyone asked to review its PR, and lets you add or remove people. Their profiles' top asks, style and blocks go into the work's `CLAUDE.md` under "Who will review this", a few short lines each and marked as simulated, so the agent plans with them in mind; it is told never to name or @mention them in code, commits, PRs, tickets or comments.

The web UI has the same page, menus and cards. From a terminal: `lasagna teammate list|show <login>|add <login> [--repo r]...|refresh <login> [--since 3m|6m|12m|24m] [--repo r]...|rm <login>` and `lasagna take <work> --as <login>` (or `lasagna prereview`).

### Pair with a review profile

<table>
  <tr>
    <td width="40%"><img src="docs/images/pair-new-work-dark.png" alt="The New work sheet with Pair with Dana's profile chosen, explaining that the profile watches the work and notes what Dana usually raises"></td>
    <td width="60%"><img src="docs/images/pair-chat-cards-dark.png" alt="An @Dana question in the chat and the answer from Dana's profile as a purple card marked simulated, written in the third person, with Send to agent and Reply to Dana's profile"></td>
  </tr>
</table>

Pick **Pair with** in the New work sheet (or `lasagna work new "…" --pair <login>`), or **Pair with ▸** in a work's menu, and that person's review profile watches the work as it goes. The details panel gets a second tab, "Dana's profile", with an unread badge. The profile adds notes at natural moments: when a plan forms, once a burst of edits settles (about a minute of quiet, or sooner after a lot of lines), before a commit or PR (only a comment: nothing is held), and when the same call fails twice. Each note is one small headless Claude call with the profile, the diff since it last looked and the last few chat messages, told to write in the third person ("Dana usually asks…", "Based on Dana's past reviews…"); at most one runs every three minutes per work, and none when nothing changed. **Quiet** shows only concerns the profile says they'd block a PR for, **Normal** concerns and questions, **Chatty** everything.

Each item has **Send to agent**, **Ask why** (answered under it, with links from the profile) and **Ignore**. Ask the profile anything in the tab's box, or type `@Dana …` in the main composer: a message that starts with a profile's name goes to it, not the agent, and the answer shows as a purple card in the chat with **Send to agent** and **Reply**. The agent can ask too, with the `ask_teammate` tool; the work's `CLAUDE.md` says so while a profile pairs. **End pairing** is in the same menu.

<p align="center">
  <img src="docs/images/pair-auto-send-dark.png" width="40%" alt="The pairing tab for Dana's profile with Auto-send on: a question already sent to the agent, and a concern about an uncapped retry loop marked Queued for the agent's next prompt">
</p>

**Send all** at the top of the tab sends every concern and question from the profile that the tab shows and you haven't ignored or sent yet, as one checklist in one message; each item then shows how that message's delivery went. Nice points never go this way.

Turn on **Auto-send** and new concerns and questions go to the agent on their own. What comes while the agent works waits, marked "Queued for the agent's next prompt", and goes as one checklist at its next prompt. Turning it on offers to send what already waits. The switch is kept with the pairing.

**Nothing leaves the machine under their name.** Whatever reaches the agent from a profile (a note, an answer, a take, a checklist) is labelled "From Dana Ortiz's review profile (simulated)", and the agent is told, there and in its `CLAUDE.md`, never to @mention the person, never to attribute the words to them, never to post anything to GitHub or Jira as them, and to keep that label on any point it puts into a PR description, commit message, ticket or comment. Pairing runs on this Mac only for now: a joined machine's works can't have a pair yet.

## More machines

Got a Mac mini under the desk, a Studio, an old laptop? Add them as Lasagna machines and drive all their agents from one place.

<table>
  <tr>
    <td width="55%"><img src="docs/images/machines-dark.png" alt="Settings > Machines: each Lasagna machine's CPU, memory, disk and room for more agents, and the build boxes"></td>
    <td width="45%"><img src="docs/images/new-work-room-dark.png" alt="New work: pick which machine runs it, with each one's room"></td>
  </tr>
</table>

Settings > Machines (⇧⌘M) lists your **Lasagna machines** (this Mac and every joined one, each running Lasagna with its own Claude and agents) and your **build boxes**. A Lasagna machine shows its CPU, memory, disk and battery, what it's running, and roughly how many more agents it has room for. New work shows that room under each **Run on** choice.

To add one, set it up while you're sitting at it, then join it to your main Mac:

```sh
# on the new Mac: install and check it, so its own Claude and gh work
curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
lasagna setup

# on your main Mac: get a one-time join command (valid for 10 minutes)
lasagna node invite

# back on the new Mac: paste the command it printed
lasagna join 192.168.1.20:7433 3f9a1c2b7d04.Xq3v9Lk2bM0yH7tR1cWnPz8sDfGj4uAeKo6iVbYx5Nw
```

The part after the dot pins your main Mac's own certificate: the new Mac checks it before sending anything, and the two talk over TLS with a certificate each. See [SECURITY.md](SECURITY.md).

- The new Mac dials out to the main one, so the main never needs its address. Its works appear on the main tagged `on mini`, live, and you drive them as if they were local: chat, terminal, approvals, diffs, completing.
- If it drops off, its works go grey and pick up again when it's back. Nothing on the main ever stops an agent there.
- Its agents use its own Claude and GitHub logins. When one expires, type `/login` in that work from the main, or run `claude auth login` on that Mac. Settings > Machines and `lasagna node ls` warn you.
- `lasagna node ls` lists machines, `lasagna node remove <name>` cuts one off (its certificate and token stop working), and `lasagna join --leave` disconnects a machine from its side.
- A machine that joined before connections were encrypted keeps working, unencrypted, with a warning in `lasagna node ls` and Settings > Machines until you join it again (`lasagna node invite --name <name>`, then the command there). Cloud machines move over on their own.
- Settings > Machines shows each machine's version. When one is behind, **Update** runs `lasagna update` on it from here (the same as running it there: it restarts that machine's daemon, and its agents keep running), and **Update all** does every machine that's behind. One update runs at a time on a machine. A machine on a release from before this was added says to update it on that machine.
- **Move a work to another machine** with **Move to mini…** in the work's menu, while its agent is idle or ended. Its branches are pushed, the work is made again there with the same summary, tickets, docs, pin and build box (when that machine has the provider), on the same branches, and a fresh agent starts with a note in its CLAUDE.md saying where the work came from. The copy it left is completed, its folder and worktrees kept. Uncommitted changes stop the move: commit them first. If the other machine already has a branch of the same name with commits that were never pushed, the move sheet shows them before anything happens, and **Replace its branch and move** keeps those commits on a local `lasagna/backup/<branch>-<date>-<time>` branch there, removes a stale worktree it's checked out in (unless that has uncommitted changes), and moves; nothing but the work's own branches is pushed. Both machines need the repos, and a Lasagna with this feature. You can also ask the work's agent ("keep this going on mini"): it checks the move as the Move sheet does, asks you on the main machine with a card saying where it goes and why, and once you approve, the work moves when the agent finishes its turn. Until then the work shows **Moving to mini after this turn** with **Cancel move**; a move that fails leaves the work where it was and says why in its chat. A work moved to the main machine this way still waits there for you to start it.

### Cloud machines

<table>
  <tr>
    <td width="50%"><img src="docs/images/cloud-machine-signin-dark.png" alt="Settings > Machines with the AWS machine al-dente selected: its setup stages, waiting on a GitHub sign-in with a device code to approve"></td>
    <td width="50%"><img src="docs/images/new-machine-where-dark.png" alt="The New machine wizard asking where the machine should come from: Daytona, AWS or a box you can SSH to"><br><img src="docs/images/new-work-cloud-dark.png" alt="New work on the sleeping machine zesty-orzo: it wakes in about 30s when you Create, and what it costs an hour while awake"></td>
  </tr>
</table>

A Lasagna machine doesn't have to be a Mac. It can be a box at Daytona, an EC2 instance in your AWS account, or any host in your `~/.ssh/config`, and this Mac sets it up for you.

In the app, **New machine…** in Settings > Machines asks where it comes from and what it's for (a build box, or a Lasagna machine that runs agents). AWS goes through a profile in `~/.aws` (SSO, keys, a role or a credential helper; **Set up SSO…** and **Paste access keys…** write one for you), checks with dry runs what that access may do, and asks for the network, size, image and tags. A box you can SSH to is picked from `~/.ssh/config`, with whether it answers. You don't pick repos: a new machine starts as a base (Lasagna, Claude Code, its GitHub sign-in and the secure connection back), and each repo is cloned there when a work first needs it. The machine's page shows each stage as it runs, with Retry when one fails, and cards for its GitHub and Claude sign-ins: a device code to copy, a link and a code to paste back, or a token. The same cards come back if a sign-in there runs out. **Make it a Lasagna machine…** on a build box's page, and **Add a sandbox you made**, start from a box you already have.

From the command line:

```sh
lasagna machine new daytona --vcpu 4 --memory 8   # a new box
lasagna machine make daytona <box-id>             # a build box, or a sandbox you made elsewhere
lasagna machine add-ssh devbox                    # a host from ~/.ssh/config, once you confirm its key
lasagna machine status <name> --wait
```

It goes through Install (tmux, git, gh, Claude Code, this Mac's Lasagna version), Connect (its daemon joins this Mac, back over ssh, so the box never needs a public address), Sign in and Check, and each step can be run again. Signing in is yours to do: `lasagna machine signin <name> github` prints GitHub's device code, and `... claude` a link whose code you send back with `lasagna machine claude-code`. A token works too (`--token-file`).

When a work moves to a machine without one of its repos, or its agent asks for one with `repo_add`, the machine clones it from its origin into its code folder (`~/work` on a cloud machine) with its own GitHub sign-in, installs the tools the repo's mise config names, and the work carries on. If this Mac's copy has `.env` files or a git-crypt key, the work then asks you whether to copy them there; nothing goes until you say yes. A machine with no GitHub sign-in is fine until it needs a repo.

A box sleeps 30 minutes after its last work goes idle (`lasagna machine sleep-after <name> <minutes>`) and stays up while any agent there is working or waiting on you. Opening or messaging one of its works, approving there, or starting a new one on it wakes it. `lasagna machine destroy <name>` signs it out of GitHub and Claude before deleting the box. The daemon API for this is in [docs/cloud-machines.md](docs/cloud-machines.md).

## Build boxes

<p align="center">
  <img src="docs/images/machines-box-dark.png" alt="Settings > Machines with the build box crispy-rigatoni selected: its size, prices, the works building on it, sync state, forwarded ports and installed tools" width="70%">
</p>

Need more room for builds? A **build box** is a machine at a cloud provider (Daytona for now) that only runs commands: no Claude, no Lasagna and no secrets on it. Claude stays on your Lasagna machine. Each box gets a pasta name, like `crispy-rigatoni`.

1. **Set up the provider.** In Settings > Machines, choose **Daytona** under Providers, paste an API key ("Get a key" opens the Daytona dashboard) and Save. Lasagna checks the key with Daytona, then keeps it in `~/.lasagna/providers`, readable only by you. A `DAYTONA_API_KEY` environment variable works too, and wins.
2. **Make a box.** Choose **+ New machine…**, where it comes from, and **A build box**:
   - which repos it's for;
   - what they need, read from their version files, `package.json`, Gradle and compose files;
   - how many vCPUs and how much memory, with a suggestion from the repos, the price per hour while it runs and per month while it's stopped (its disk);
   - its name: a pasta one is suggested, and the dice rolls another.

   Its tools install at first boot. That takes a few minutes, and the box shows each step ("installing java 21 (3/6)"). It's ready only once the install has finished and checked what it installed, which the box then lists. It stops itself after the idle time you pick.
3. **Watch it.** Select it to see its size, prices, cost so far and state. Start, Stop, Re-run setup, Resize and Destroy are there; while one is under way the box shows it with a spinner ("Deleting…") until the provider confirms.

   Providers can't resize a box, so **Resize…** replaces it: pick the new size with the same sliders and prices, and Lasagna makes a new box with the same repos, tools, Docker and auto-stop under a new pasta name, waits for its setup, moves every work building on the old box to it, then deletes the old one. If any step fails, the old box and its works stay as they were. The size the wizard suggests reads `gradle.properties` too: a repo that gives the Gradle daemon `-Xmx6g` and the Kotlin daemon `-Xmx12g` is offered 32 GiB, not 16.

4. **Build a work on it.** New work asks where **Builds run on**: This Mac (the default) or one of your boxes. The work's header has the same **Builds** chip to switch any time. Claude keeps running on this Mac; its heavy commands (Gradle, Maven, npm, pnpm, yarn, bun, tsc, jest, pytest, uv, poetry, deno, dotnet, go, cargo, make and the like) run on the box, and the chat marks each one **on crispy-rigatoni**. Settings > Machines > **Commands that run on the box** turns any of these off, adds your own (`just`, say) and resets to the defaults; the next command follows it. A repo can add programs of its own too: in `~/.lasagna/config.yaml`, give its entry under `repos:` a `build_box: {heavy: [buf]}`. A line that also needs this Mac (`npm test && git push`, or a path outside the work's worktrees) stays here, and Claude is told why so it can split it. Put `LASAGNA_LOCAL=1` in front of a command to keep it here.

   A stopped box wakes on the first command ("Waking crispy-rigatoni… (about 30s)"). The work's worktrees are kept in sync with [Mutagen](https://mutagen.io) (setup offers to install it), two ways, with this Mac's copy winning a conflict; `node_modules`, build output and `.env` files stay where they are. Servers a command starts on the box are forwarded to `localhost`, and the work's details and the box show them, with each sync's health. A box can't be stopped while a command runs on it. Lasagna keeps its own Mutagen sessions (`~/.lasagna/mutagen`) and ssh setup (`~/.lasagna/ssh`), and never touches yours.

## Web and phone

<p align="center">
  <img src="docs/images/phone-sheet-dark.png" width="40%" alt="The Open on Phone sheet for a work: a QR code of the web UI's link on the VPN address 100.101.102.103, an Address picker, Copy link and Share">
</p>

Lasagna's web UI works on the machine itself, at `http://127.0.0.1:7433`, all the time. To open it from your phone or another device, turn on **Serve the web UI to other devices** in Settings > Web, or run `lasagna web on` (`lasagna web off` turns it off again, and `lasagna web` prints the links).

It does what the Mac app does: the works, the chat with its cards, the `/` menu and pickers, diffs and Commit & PR, the approval bar and Settings > Approvals, pairing with Send all, Auto-send and `@` mentions, the plan opened full size, messages that didn't reach the agent with Send again, and **New work**. On a phone you get the works list, then a work's chat sized to sit above the keyboard, with the terminal one tap away and the keys a phone keyboard lacks (Esc, Ctrl-C, arrows, Shift-Tab, 1/2/3, y/n).

**Open on Phone.** View > Open on Phone…, the menu bar item or the phone button in a work's header shows the link as a QR code. Scan it and that work opens on your phone (from the menus with no work in front, Lasagna's works list). A VPN address comes first: one in the 100.64.0.0/10 range that overlay VPNs such as Tailscale hand out reaches this Mac from any network, where a Wi-Fi address works only on the same network. Pick another under **Address** and the sheet remembers it. **Copy link** and **Share…** are there too, and with web access off the sheet says so and offers **Turn on**.

With it on, the daemon listens on every network interface of this machine, on the daemon's port (`web.port` in `~/.lasagna/config.yaml` picks another). The link it gives for other devices uses this machine's VPN address when it has one, otherwise its main IP address; set `web.host` to use a name or a different address instead. Lasagna only gives you the link: making sure your other devices can reach this machine is up to you. Joined machines (below) connect through the same address.

The link carries your daemon's token, so opening it signs you in. Treat it like a key and keep it to your own devices.

## Themes

<table>
  <tr>
    <td><img src="docs/images/themes/lasagna-dark.png" alt="The Lasagna theme, dark"></td>
    <td><img src="docs/images/themes/lasagna-light.png" alt="The Lasagna theme, light"></td>
    <td><img src="docs/images/themes/terminal-dark.png" alt="The Terminal theme: green monospace text on black"></td>
  </tr>
  <tr>
    <td><img src="docs/images/themes/msdos-dark.png" alt="The MS-DOS theme: white and cyan on blue"></td>
    <td><img src="docs/images/themes/win95-light.png" alt="The Windows 95 theme: grey bevelled panels and a navy title bar"></td>
    <td><img src="docs/images/themes/comrade-dark.png" alt="The Comrade theme: red on black"></td>
  </tr>
</table>

Lasagna has thirteen built-in themes: Lasagna (its own look, the default), Solarized, Dracula, Gruvbox, Monokai, Terminal, MS-DOS, C64, Windows 95, Windows 3.1, Workers Unite, Comrade and High contrast. Each has a light and a dark side, and colours the terminals too. Pick one in the Mac app or web UI under Settings > Appearance, or from the command line:

```sh
lasagna theme list            # the themes, with the one in use marked
lasagna theme "Windows 95"    # use one
lasagna appearance dark       # system, light or dark
```

The choice is one per machine (`appearance.theme` and `appearance.mode` in `~/.lasagna/config.yaml`): the Mac app and the web UI on every device both use it, and switch the moment it changes. Works from a joined machine show in the main's theme.

## What the agent can do

Each work's Claude can read the folder where your code lives, including its `CLAUDE.md`, and has a few Lasagna tools:

| Tool | Does |
| --- | --- |
| `work_get` | Reads the work: summary, tickets, repos, PRs, docs, screenshots |
| `work_set_summary` | Rewrites the summary as the work becomes clearer |
| `ticket_link`, `ticket_create` | Links a ticket, or asks you to OK a new one |
| `pr_create`, `pr_link` | Opens a PR after your OK, or links an existing one |
| `link_add` | Adds a doc the automatic linking missed |
| `repo_add` | Gets a worktree of a repo by name, cloning it first on a machine that doesn't have it |
| `attachments_list` | Lists your screenshots |
| `work_create` | Spins off a new work with a hand-off note |
| `work_move` | Moves the work to another of your machines when you ask it to, after your OK on the main machine (never auto-approved); the move starts once the agent ends its turn |
| `box_read`, `box_find`, `box_grep` | Read, list and search build output that stays on the work's build box |

Scripts and other agents can drive the same thing from the command line: `lasagna work new|list|show|summary|link-ticket|attach|complete` (see `lasagna --help`).

## Updating, stopping, removing

<table>
  <tr>
    <td width="50%"><img src="docs/images/update-available-dark.png" alt="The update window: the new version's release notes, joined machines that are behind with Update it too, and Install and Relaunch"></td>
    <td width="50%"><img src="docs/images/settings-general-light.png" alt="Settings > General: login and launch options, which notifications to get, and Updates with automatic checks, automatic installs and the channel"></td>
  </tr>
</table>

| To | Do |
| --- | --- |
| Update | In the Mac app, **Lasagna > Check for Updates…**. It shows the release notes and installs with **Install and Relaunch**: download, check against the release's checksums, install, relaunch. Agents keep running; only the app and the daemon restart. Without the app, `lasagna update`. Joined machines that are behind are listed with **Update it too**, and **Update all** in Settings > Machines updates them from the main. |
| Choose how | Settings > General > Updates: check automatically (on by default), download and install automatically (then the sidebar shows **Restart to update** and nothing restarts by itself), and the channel: Stable, or Beta for pre-releases too. |
| Go back | Settings > General > Updates > **Revert to vX**, or `lasagna update --revert`. The last update keeps the version it replaced in `~/.lasagna/previous/`. |
| Stop everything | `lasagna stop`. It lists what it will end and asks first. Your works are kept, and opening one resumes it. |
| Remove everything | `lasagna uninstall`. It lists what goes, and won't run while a work holds changes that exist nowhere else. |

## How it works

One daemon per machine owns the works. Each work is a folder with git worktrees in it and a tmux session running its Claude, and the state lives in SQLite under `~/.lasagna`. The Mac app and the web UI stream each agent's pane from there.

The Mac app, the web UI and the CLI all talk to the daemon over one API (HTTP, plus WebSockets for live events and terminal streams). Claude Code hooks report each agent's status and `lasagna mcp` serves its tools. Both are handed to each agent when it starts, so your own `~/.claude/settings.json` is never edited.

More detail: [docs/install-and-onboarding.md](docs/install-and-onboarding.md) and [docs/mac-app.md](docs/mac-app.md).

## Releasing

From a clean, up-to-date `main` on a Mac:

```sh
scripts/release.sh v0.3.15
```

It tests, builds the CLI binaries and the Mac app, uploads them with `checksums.txt` to a draft release, checks the upload and publishes it. Details, `--notes`, `--dry-run` and what to do when it fails: [docs/releasing.md](docs/releasing.md).

## Credits

Lasagna started from [Pappardelle](https://github.com/chardigio/pappardelle) by [Charlie DiGiovanna](https://github.com/chardigio), the idea of running a Claude per piece of work in tmux, with its tickets and PRs beside it. Lasagna has since been rewritten from scratch in Go, but the idea is his. Thanks, Charlie.

The Mac app's look (the works sidebar, the chat and its approval cards) is inspired by [T3 Code](https://github.com/pingdotgg/t3code).
