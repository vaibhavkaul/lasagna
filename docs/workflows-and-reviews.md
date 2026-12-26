# Workflows and review profiles

[Lasagna](../README.md) · [Workflows](#workflows) · [Plan reviews](#a-plan-is-ready) · [Before a PR or commit](#before-a-pr-or-a-commit) · [Review profiles](#review-profiles) · [Pairing](#pair-with-a-review-profile)

Start with a notification when a pull request needs attention. Add an automated action once you know which events you want Lasagna to handle. Plan approval, pairing and sending instructions directly to an agent require a Claude Code work.

## Workflows

<p align="center">
  <img src="images/workflows-page-dark.png" alt="The Workflows page: each rule as a sentence of dropdown pills" width="100%">
</p>

A workflow is a rule of your own: "when X happens to a work, do Y". Open **Workflows** at the foot of the sidebar, type what you want ("when a PR is opened in api, have codex review it, then notify me") and press Return. Lasagna turns the sentence into a rule of dropdown pills, checks every part against what it can really do, and says what it can't ("Lasagna doesn't watch Slack. Closest: New review comments, Changes requested"). Or build it step by step from the pills.

- **When:** a plan is ready, PR opened, ready for review, new review comments, changes requested, approved, merged, closed without merging, checks failed or passed, a ticket's status changed (to any status, or a named one), or a ticket linked. Lasagna sees these between two polls of a work's PRs and tickets, so a work it has only just seen, or the first poll after a restart, fires nothing.
- **In:** any work, a repo, tickets with a prefix (`BIL-`), or a machine.
- **Do, in order:** tell a Claude agent (with `{pr}` `{pr_url}` `{repo}` `{branch}` `{ticket}` `{ticket_status}` `{work}` `{ci_failures}`; it waits until Claude is free), have another model review the PR, request a reviewer, notify you, move the ticket, pin or unpin the work, mark it complete (never with unsaved changes), or switch its build box. **Get a review profile's take** names one or more built review profiles ("Get a take from Dana's and Priya's profiles"); their takes run side by side.
- **Ask me first** puts a "wants to run" card in the work's chat with **Run now** and **Skip**. **Once per PR** (on by default) fires a rule at most once per PR and trigger, and no rule fires more than five times an hour on one work.
- Each firing shows in the work's chat as a card saying why it ran and what it did. The web UI has the same page and cards.
- Rules live in `~/.lasagna/workflows.yaml` on your main machine, and joined machines fire them for their own works. From a terminal: `lasagna workflow list|triggers|add "<sentence>"|on <name>|off <name>|rm <name>`.

### A plan is ready

<table>
  <tr>
    <td width="40%"><img src="images/new-work-plan-dark.png" alt="The New work sheet with the Plan mode switch turned on"></td>
    <td width="60%"><img src="images/plan-card-dark.png" alt="A plan waiting for approval with review profiles' takes under it, each concern a checkbox, and Approve and address, Send back with these and Approve as is"></td>
  </tr>
</table>

**Plan mode is a Claude Code feature.** Turn it on when you start a Claude work (the New work sheet, the web UI's form, or `lasagna work new "…" --plan`) and Claude shows you a plan before writing code. The sheet remembers the last choice for the repo the summary names. While Claude plans, the work's header shows a **Plan mode** pill, and the sidebar says **Plan ready** once a plan waits for you.

When the agent presents its plan, Claude Code shows its own plan dialog, and the plan comes as a card above the composer too. Answer it in the terminal, or on the card: **Approve** answers the dialog the "manually approve edits" way, so it never turns on a looser mode for you, and **Send back** keeps planning with what you write. **Get takes** asks review profiles for their take on the plan, there and then.

The **Planning** trigger, **A plan is ready**, gets review profiles' takes on that plan. Say "when a plan is ready in billing-service, get Dana and Priya's take and show it with the plan".

- **Show them with the plan** (the default). The plan's card fills in a **Review profiles' takes** section as they come back ("Getting takes from Dana's and Priya's profiles…" until then): each profile with its concerns, each a checked box with the profile line it comes from, or "no concerns". **Approve and address** approves the plan and tells the agent the checked ones, **Send back with these** keeps planning with them, and **Approve as is** leaves them out.
- **Revise the plan first.** Lasagna's guard holds the plan back from you while it gets the takes, and sends them to the agent to address before it presents the plan again. One round: the revised plan comes to you, and its card says "Shaped by takes from Dana's and Priya's profiles", with what the profiles raised under a disclosure.
- **Never stuck.** Takes that fail or run past three minutes leave the plan as it is, with a note. Approving never waits on them. Takes that come back after the plan was approved show on the card with their concerns checked and **Send to agent**, which types them in as a message.

<img src="images/plan-after-card-dark.png" width="60%" alt="Dana's two concerns, back after the plan was approved, with Send 2 concerns to agent and Dismiss">

- Plan rules can't ask first, tell the agent (it waits on the plan; send it back instead) or run steps that need a PR. For now they work for works on this Mac, where the review profiles are.

### Before a PR or a commit

<p align="center">
  <img src="images/workflows-before-rule-light.png" alt="A Before rule: When Before a PR is opened in api, get a take from Dana, Priya, fix, then open" width="100%">
</p>

The **Before** triggers, **Before a PR is opened** and **Before a commit**, run ahead of the moment instead of after it. Say "before I make a PR in api, have Dana and Priya review it" and Lasagna makes a rule that gets takes from their review profiles on the diff before the PR goes up.

- **The hold.** Lasagna's guard sees the agent go to open a PR (`gh pr create`, also inside `zsh -lc '…'` and the other wrappers) or commit (`git commit`; rewording the last commit with `--amend` and nothing new isn't a commit). It refuses that call and tells the agent why: "Before this PR opens, Lasagna is getting takes from Dana's and Priya's review profiles (simulated). Wait for the findings." The takes run side by side on the work's current diff.
- **One round.** When they're back, the agent gets one message: what each profile suggests would come up, each labelled "From Dana Ortiz's review profile (simulated)", then "Fix these, then run gh pr create again." Its next try goes through. If no one would flag anything, the message says so and the next try goes through just the same. The rule holds again once the PR has opened, or once the diff has grown by 150 lines or more since the round. **Before a commit** works the same way, so a run of small commits gets one round, not one each.
- **Never stuck.** Takes that fail or run past three minutes let the PR or commit through, and the card says so.
- **The PR says it.** After a round with findings, the PR description gets a line like "Pre-reviewed against Dana's and Priya's usual asks: added a retry cap, logged the give-up path." The agent is asked to write it; if it doesn't, Lasagna adds "Pre-reviewed against Dana's and Priya's usual asks." to the PR it held as it opens it.
- **The card.** Each round shows in the work's chat: "Before PR: Dana (2 findings, sent to the agent), Priya (no concerns)", then "Fixed, PR opened". Each take also has its own card with the findings.
- A take with **report, don't hold** runs without holding anything. A **Tell the agent** step in a Before rule goes into the hold's reason, so "before each commit, tell the agent to run the linter" asks once per round. Before rules can't ask first, and they can't run steps that need a PR (another model's review, requesting a reviewer, marking the work complete).
- When the agent then opens the PR, Lasagna adds one line to its description: "Pre-reviewed against Dana's review profile (simulated)." It names the profile, never @mentions anyone, and nothing is posted as the person.
- For now, Before rules run for works on this Mac, where the review profiles are. Works on a joined machine aren't held.

<p align="center">
  <img src="images/workflows-before-chat-dark.png" alt="Before PR cards in a work's chat: Dana 2 findings sent to the agent, Priya no concerns, then Fixed, PR opened" width="100%">
</p>

## Review profiles

<p align="center">
  <img src="images/teammates-page-dark.png" alt="The Review profiles page: a card per profile with its top review asks, each avatar wearing a robot badge" width="100%">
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
    <td width="55%"><img src="images/teammate-profile-dark.png" alt="Dana Ortiz's review profile, its avatar with a robot badge: what she asks for in reviews, ranked with links to her comments, how she writes code, and what she has blocked PRs for"></td>
    <td width="45%"><img src="images/teammate-take-dark.png" alt="Take cards in a work's chat headed From Dana Ortiz's review profile: findings on a PR and on a plan written in the third person, each tied to a profile line with a box to check"></td>
  </tr>
</table>

Right-click an agent message to get a profile's take on exactly that message. The take is one headless Claude call, or a brigade helper if you pick one, and comes back as a card in the chat: each finding written in the third person and tied to a line of the profile, with a box to check, then **Fix the checked ones** (code) or **Send to the agent** (a plan), or **Dismiss**.

Works on a joined machine get takes too. The take runs on this Mac, where the profiles are: it reads the work's chat and diff from that machine, the card shows in the work's chat here, and **Fix the checked ones** types into the agent there. That machine needs a Lasagna with takes; an older one says to update it. A Workflows take still runs only on works on this Mac, and so do Before rules. When a take can't run, the menu says why.

**Who will review this.** Each work's details panel suggests reviewers whose areas match what the work changes, adds anyone asked to review its PR, and lets you add or remove people. Their profiles' top asks, style and blocks go into the work's `CLAUDE.md` under "Who will review this", a few short lines each and marked as simulated, so the agent plans with them in mind; it is told never to name or @mention them in code, commits, PRs, tickets or comments.

The web UI has the same page, menus and cards. From a terminal: `lasagna teammate list|show <login>|add <login> [--repo r]...|refresh <login> [--since 3m|6m|12m|24m] [--repo r]...|rm <login>` and `lasagna take <work> --as <login>` (or `lasagna prereview`).

### Pair with a review profile

<img src="images/hero-pair-dark.png" alt="A Claude work with a simulated review in the pairing tab and controls to send a finding to the agent or ignore it" width="100%">

<table>
  <tr>
    <td width="40%"><img src="images/pair-new-work-dark.png" alt="The New work sheet with Pair with Dana's profile chosen, explaining that the profile watches the work and notes what Dana usually raises"></td>
    <td width="60%"><img src="images/pair-chat-cards-dark.png" alt="An @Dana question in the chat and the answer from Dana's profile as a purple card marked simulated, written in the third person, with Send to agent and Reply to Dana's profile"></td>
  </tr>
</table>

Pick **Pair with** in the New work sheet (or `lasagna work new "…" --pair <login>`), or **Pair with ▸** in a work's menu, and that person's review profile watches the work as it goes. The details panel gets a second tab, "Dana's profile", with an unread badge. The profile adds notes at natural moments: when a plan forms, once a burst of edits settles (about a minute of quiet, or sooner after a lot of lines), before a commit or PR (only a comment: nothing is held), and when the same call fails twice. Each note is one small headless Claude call with the profile, the diff since it last looked and the last few chat messages, told to write in the third person ("Dana usually asks…", "Based on Dana's past reviews…"); at most one runs every three minutes per work, and none when nothing changed. **Quiet** shows only concerns the profile says they'd block a PR for, **Normal** concerns and questions, **Chatty** everything.

Each item has **Send to agent**, **Ask why** (answered under it, with links from the profile) and **Ignore**. Ask the profile anything in the tab's box, or type `@Dana …` in the main composer: a message that starts with a profile's name goes to it, not the agent, and the answer shows as a purple card in the chat with **Send to agent** and **Reply**. The agent can ask too, with the `ask_teammate` tool; the work's `CLAUDE.md` says so while a profile pairs. **End pairing** is in the same menu.

<p align="center">
  <img src="images/pair-auto-send-dark.png" width="40%" alt="The pairing tab for Dana's profile with Auto-send on: a question already sent to the agent, and a concern about an uncapped retry loop marked Queued for the agent's next prompt">
</p>

**Send all** at the top of the tab sends every concern and question from the profile that the tab shows and you haven't ignored or sent yet, as one checklist in one message; each item then shows how that message's delivery went. Nice points never go this way.

Turn on **Auto-send** and new concerns and questions go to the agent on their own. What comes while the agent works waits, marked "Queued for the agent's next prompt", and goes as one checklist at its next prompt. Turning it on offers to send what already waits. The switch is kept with the pairing.

**Nothing leaves the machine under their name.** Whatever reaches the agent from a profile (a note, an answer, a take, a checklist) is labelled "From Dana Ortiz's review profile (simulated)", and the agent is told, there and in its `CLAUDE.md`, never to @mention the person, never to attribute the words to them, never to post anything to GitHub or Jira as them, and to keep that label on any point it puts into a PR description, commit message, ticket or comment. Pairing runs on this Mac only for now: a joined machine's works can't have a pair yet.
