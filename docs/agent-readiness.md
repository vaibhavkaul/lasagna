# Lasagna agent readiness for 1.0

Claude Code, Codex and Muse are the three release targets. Antigravity (agy) is experimental. A result for one agent, surface or machine does not count for another.

Run each check on a throwaway project with a local Lasagna daemon first. Compare the same turn in Terminal, Mac Chat and browser Chat, including a phone viewport. Record CLI and build versions. Capture timestamps and counts without recording accounts, credentials, private paths or message contents. Repeat on a user-provided remote machine after the local pass.

Use **live** for an observed interaction with a real CLI and provider, **fixture** for a deterministic replay or simulated dependency, **code** for inspection, **gap** for a missing behavior, **blocked** for an unavailable prerequisite and **open** for everything else. Mark a check complete only after all relevant release targets pass. A Terminal handoff keeps work accessible but does not count as Rich Text parity.

See the [0.8.5 verification report](0.8.5-readiness.md) for subsequent changes to Stop, installed skills, offline messages, artifact downloads, previews and reconnect testing. The tables below preserve the evidence from each earlier run.

## Priority Chat checks on PR #81

This follow-up covers 12 priority items. Live here means a request through the local Lasagna daemon against signed-in Codex 0.180.0 or Muse 1.5.5. Client fixture tests, simulated node requests and live provider runs are separate checks. The earlier Linux run below used rc.3 and predates the new controls.

| Check | Evidence | Limits |
| --- | --- | --- |
| B12 · Status | Live questions, approvals, active tools, background work, completion and cancellation. Mac and browser fixtures cover waiting and outdated prompts. | The terminal can be active while Chat waits for a choice. An interrupted turn is identified in history. |
| D09 · Command output | Live Codex status tabs, warnings, working folder and background list. Live Muse status and usage. Replayed full-pane redraws. | Only recognized output is shown. Commands that switch threads are rejected in Chat. |
| D10 · Pickers | Live model, effort and permissions menus, selection and cancellation. Tested switching Codex out of Plan mode. | Menu layouts depend on CLI versions. Unrecognized menus need Terminal. |
| D11 · Questions | Live two-part Codex question, typed notes on both CLIs, Muse review and submission. Replayed stale selection and question transitions. | Wrapped or changed fields that cannot be verified require a check in Terminal. |
| D12 · Approvals | Live one-time approval and denial of a harmless print command on both CLIs. HTTP fixtures verify separate navigation and confirmation, replay rejection, changed commands and pane replacement locally and via a simulated node. | Redacted or incomplete commands need review in Terminal. No blanket trust or approval changes. |
| C02 · Commands | Live command, output, zero exit and interrupted process. Browser and Swift fixtures cover late results, nonzero exits and unavailable outcomes. | Bounded excerpts. Some agents emit output only at completion. |
| C03 · Files | Live new text file and read on each agent. Replayed file changes, diff counts and rejected edits. | Excerpts cover supported text files and changed lines. File reads show the path when available. |
| C05 · MCP | Live Lasagna tool call on each agent. Muse argument, task and completion records joined into a single row. Fixtures cover filtering, resource links and failure. | Only selected fields and limited excerpts are displayed. |
| C06 · Web and artifacts | Fixtures cover search queries, external links, resource references and generated image file labels. | No live image generation in this pass. A local filename is not a download link. |
| C07 · Subagents | Live child on both agents. Muse supplied the task and final summary. Codex supplied name, model and lifecycle. Fixtures cover richer event variants. | The live Codex completion event lacked a child summary. No private child transcript is read. |
| C09 · Background work | Live Codex job list and stop-all, followed by an empty list and exit 143. Live Muse task selection, return to Chat, stop and cancellation in the task list. Replay covers a missing exit and later correction. | Muse selection and stop require a recognized single-task footer. Multiple jobs or alternate layouts may need Terminal. |
| C10 · Plans and context | Live Muse plan updates, Codex Plan mode, warnings and session status. Replayed compaction and context events. | Threshold and compaction events depend on what the CLI records. |

The Swift app built locally. Focused Swift fixtures and headless browser tests exercised prompt changes, details, background handoff and late results. The separate disconnect pass below exercised some of these controls against live remote Muse. The checkboxes track full release sign-off across targets.

### Disconnect recovery on PR #81

Live Muse 1.5.5 ran on Linux with isolated Mac and Linux daemons built from `181a761`. The Mac test listener bound to loopback. Only the test SSH tunnel was interrupted. The remote agent continued running.

| Check | Observed result |
| --- | --- |
| B10, F08 · Disconnect during a turn | The same remote session and terminal process returned. History was intact and the reply appeared once. The offline send returned HTTP 503. A simultaneous local turn stayed local. |
| D12, F05 · Changed approval | While disconnected, the selection moved from Yes to No in Terminal. After reconnect, the stale confirmation returned HTTP 409. The current selection stayed on No and the agent reported denial after confirmation. |
| F04 · Interrupted upload | The failed upload left zero attachments. One retry produced one PNG matching the original 3,147,060 bytes. |
| F05 · Queue and cancellation | Queued three messages behind the model picker, disconnected, reconnected and cancelled the first. After a remote daemon restart the old picker action failed. Closing the current picker delivered the two remaining messages once each in order. |
| F05–06 · Drafts and missed replies | The Swift store kept the selection and draft across a tunnel drop and received one missed reply. In phone-width Chrome the Mac test daemon was paused during the outage. The browser showed the offline state, recovered one reply and kept the unsent draft through reload. |

The process pause simulated a stalled client. Physical sleep and wake, a physical phone, the installed Mac UI, mixed live daemon versions and the same disconnect sequence with Codex remain unverified. Only Muse was signed in on this test host.

## Local verification on the 0.8.3 branch

Live tests used Codex CLI 0.180.0 and Muse Code 1.5.5 in separate Lasagna works on macOS. A private daemon, tmux socket, code root and test database kept these checks away from existing work. The provider sessions were real. GitHub clone and PR fetch used an offline Git fixture with the same URL form as a real PR. Claude live testing is deferred.

| Checks | Codex | Muse |
| --- | --- | --- |
| A07–08, B01–04 | **Live**. Skipped hook trust, recovered the exact CLI transcript, then compared it to Terminal. A second work used a reviewed guard. | **Live**. Session linked through MCP. Reopened the same transcript after daemon restart. |
| B05, D01–02 | **Live**. Desktop Chrome rendered one outgoing bubble in 8 ms. Reply in 3.3 s. | **Live**. Phone-width Chrome rendered one bubble in 30 ms. Reply in 3.3 s. |
| B09–10, C12 | **Live**. Swift app store and HTTP client decoded history, sent a follow-up and reconciled its echo once. | **Live**. Same Swift harness, including the child card, a failed shell call and MCP history. |
| C01–05 | **Live**. Success and failure with exit codes, a file addition, reads and MCP calls. Some events are available only at completion. | **Live**. Skill, reads, shell success, failure, cancellation and MCP calls. Batch completions omit tool names and must join to starts by ID. |
| C07–08 | **Live**. One child started and finished. The two records used different item IDs and one thread ID. | **Live**. Child spawn and result used payload versions 4 and 2. One named child card survived restart. |
| D03–05, D13 | **Live**. Accepted a follow-up during a command. An existing terminal draft kept the next message queued. Cancelled it without touching the draft. | **Live**. Queued a follow-up during a command and delivered it once on return to idle. Preserved another draft through cancellation. |
| D08–10 | **Live, partial**. `/model` opened the picker. Refused another slash command while it was open. | **Live, partial**. Same picker and busy guard. See the follow-up above for Chat selection. |
| D14 | **Live, partial**. Escape in Terminal cleared Working. A background command later reported its own completion. | **Live, partial**. Escape cancelled the command and cleared Working. |
| E01–05 | **Live with local Git**. Attached a PR by URL, read the PR-only marker in an isolated branch and created a separate standalone folder below the code root. | **Live with local Git**. Cloned the missing repo via `repo_add`, read the same marker, and created a different standalone folder below the code root. |
| E10 | **Live**. The reviewed project hook denied an invalid-option GitHub clone probe before Git ran. Without hook trust it did not run. | **Live**. The first probe reached Git. After passing work ID and socket explicitly, the hook denied the probe. |

The browser numbers are single measurements on localhost. The Mac checks ran the app's Swift client and store against the private daemon in a test harness. Full visual interaction with the installed Mac window and a physical phone is still open.

### Terminal appearance and folder trust

**Live, macOS, 0.8.3-rc.3**. Launched Codex and Muse in separate disposable works with NyC light, received replies, then resumed the same conversations with NyC dark. Verified the launch arguments, terminal environment and Chat history. Muse uses its terminal background override. Codex uses a matching Base16 Ocean syntax palette. The app supplies the terminal palette. Running processes keep their startup settings until resumed. A separate offline Muse check compared rendered colors in both modes. Claude and experimental Antigravity have launch and resume fixtures only.

**Live, AWS Linux**. New Codex and Muse sessions inherited the Mac's dark setting. Both trusted their own managed work folder without a folder prompt. Codex separately requested hook review. Skipping that review allowed Chat recovery but left the hooks inactive. No global hook, sandbox or command approval bypass is part of folder trust.

### Remote verification on the 0.8.3 branch

Four disposable works ran on one user-provided Linux machine with Codex 0.180.0, Muse 1.5.5 and GitHub CLI 2.46.0. Initial checks used rc.2. Restart and follow-up checks used rc.3. Both daemons ran the same build after the update.

| Scope | Observed on both agents |
| --- | --- |
| F02–03 | **Live**. Verified sign-in, first prompt and response, correct session, shell success and failure, Lasagna MCP, a named child, and paginated history without duplicates. The Mac Swift store loaded local and remote histories together. |
| F04 | **Live**. Uploaded a small PNG with spaces in its name to each work and verified preview bytes and remote file checksums. |
| F05–06 | **Live, partial**. Opened `/model`, queued two follow-ups, verified order after reloading, cancelled the first and observed the second once after closing the picker. The Mac and remote restarts preserved all five original pane processes. A queued Muse message survived the remote restart and received one reply. |
| F07 | **Live**. Attached an actual GitHub PR URL in separate worktrees at the expected commit. Checked the PR-only file and the shared checkout. Standalone folders used the remote code root. Completed all four works without discard. The shared checkout stayed clean on main. |

Linux Muse rotated to a gray 256-color prompt hint that Lasagna mistook for a draft. Reproduced the blocked slash command twice on rc.2. On rc.3 the same session accepted `/model` and drained the waiting message. Draft protection still applies to actual input.

### Fixtures and gaps

- **A01–06, A09–10**. Discovery and picker fixtures cover missing installs and the experimental, Terminal-only Antigravity label. Expired credentials, first-run onboarding and helper delegation still need live coverage.
- **B06–12, C01–12**. Fixtures cover replay, stale starts, partial records and transcript replacement. Tool cards use selected metadata and filtered excerpts. Longer child histories, concurrent failures and downloadable artifacts still need broader coverage.
- **D01–16**. Draft recovery, a missing receipt, queue cancellation, replay and session replacement have fixtures. Supported permissions and questions have native controls and stale-answer checks. Initial trust and unrecognized prompts still require Terminal. The slash list is curated. Browser fixtures include synthetic IME, multiline paste, queue replay and draft recovery at phone and desktop widths. Test a real IME, large attachments and offline recovery separately.
- **E01–12**. Fixtures cover origin mismatch, ambiguous PRs, folder overrides, missing roots, collisions, symlinks and completion on case-insensitive volumes. The hook recognizes direct GitHub clones and some shared-checkout writes. It cannot contain arbitrary scripts or replace a filesystem sandbox. Older sessions need a fresh launch to load new hooks. Check explicit work area changes, exports and all entry points before sign-off.
- **F01–08**. The remote runs above cover normal use on both agents and a separate Muse disconnect pass. Physical sleep and wake, live version skew, broader approval layouts, physical phone use and repeated latency and isolation measurements remain open.

## A. Agent selection and startup

- [ ] A01 Discover installed CLIs from a GUI launch and from a login shell.
- [ ] A02 Distinguish absent, checking, signed out, signed in, unknown, expired and probe failure.
- [ ] A03 Show cached checks immediately and refresh without losing the last good result.
- [ ] A04 Use the configured, available default agent and honor per-work choices.
- [ ] A05 Preserve agent, model and session when defaults change.
- [ ] A06 Mark Antigravity experimental and terminal-only everywhere it can be chosen.
- [ ] A07 Create blank, named, repo-backed and standalone work with each agent.
- [ ] A08 Guide first-use login, trust, hooks and permissions without faking readiness.
- [ ] A09 Surface missing dependencies, invalid models, startup failures and retry actions.
- [ ] A10 Ensure helper installation, discovery and delegation are distinct from lead-agent support.

## B. Transcript fidelity and responsiveness

- [ ] B01 Show the first prompt and reply, even if Chat opens mid-turn.
- [ ] B02 Bind to the correct transcript with two simultaneous works and child sessions.
- [ ] B03 Show a meaningful connection state when hooks or session IDs are delayed.
- [ ] B04 Show intermediate commentary and the final reply in order.
- [ ] B05 Measure first visible feedback, live updates and time to final reply against Terminal.
- [ ] B06 Render Markdown, tables, code fences, lists, quotes and copy actions.
- [ ] B07 Render links, safe local paths, previews and generated images.
- [ ] B08 Handle huge lines, Unicode, partial records and transcript rotation.
- [ ] B09 Load older pages, preserve scroll position and avoid replay duplicates.
- [ ] B10 Switch works, pop out, toggle Terminal and reconnect without losing messages.
- [ ] B11 Interrupt, resume and start fresh without leaking the previous thread.
- [ ] B12 Distinguish idle, thinking, tool activity, waiting for input, failed and done.

## C. Tools, parallelism and status

- [ ] C01 Show tool start, progress, duration, success and failure.
- [ ] C02 Show commands, output, exit code and a safe expanded view.
- [ ] C03 Show reads, searches, writes and file paths with inspectable changes.
- [ ] C04 Show patch/diff summaries and failed or rejected edits.
- [ ] C05 Show MCP tool identity, parameters, result and errors with secret handling.
- [ ] C06 Show web searches, citations, fetched links and generated artifacts.
- [ ] C07 Show delegated agents with name, task, model, state and final summary.
- [ ] C08 Track several concurrent tools or helpers, including failure and cancellation.
- [ ] C09 Show background commands and their completion or stop controls.
- [ ] C10 Show plan steps and updates, mode, context limits, compaction and warnings.
- [ ] C11 Keep private reasoning, internal instructions, tokens and tool noise out of Chat.
- [ ] C12 Reconcile the work row, composer and transcript after a tool or agent exits.

## D. Input and control

- [ ] D01 Enter sends, Shift-Enter adds a line, IME composition never submits early.
- [ ] D02 Show the outgoing bubble immediately, before the terminal acknowledges it.
- [ ] D03 Send during thinking, tool execution and background work.
- [ ] D04 Queue blocked messages in order with cancel and reload recovery.
- [ ] D05 Preserve drafts on errors and never auto-retry an uncertain delivery.
- [ ] D06 Send identical prompts twice, large pastes, multiline text and Unicode.
- [ ] D07 Attach screenshots and files, handle spaces and recover failed uploads.
- [ ] D08 Discover and complete slash commands, including agent-specific commands and skills.
- [ ] D09 Execute noninteractive commands and render results directly in Chat.
- [ ] D10 Offer interactive model, effort, mode and permissions choices in Chat.
- [ ] D11 Show questions with options, free text, multiple answers and cancellation.
- [ ] D12 Approve once, deny, review changes and handle prompts that expire or change.
- [ ] D13 Never paste normal text into a password, approval, trust prompt or existing draft.
- [ ] D14 Stop a turn, steer, retry, resume and clear context deliberately.
- [ ] D15 Handle keyboard shortcuts, focus, accessibility labels and compact widths.
- [ ] D16 Handle billing, rate limits, offline state, reconnect and invalid sessions clearly.

## E. Developer defaults and data safety

- [ ] E01 Honor the configured code root for discovery, registration and cloning.
- [ ] E02 Use the configured code root for new standalone output in Developer mode.
- [ ] E03 Honor explicit output overrides, tilde paths, spaces and reset.
- [ ] E04 Distinguish base clone, isolated worktree, scratch, attachment and permanent files.
- [ ] E05 Avoid collisions with existing repos, directories, files and symlinks.
- [ ] E06 Report unwritable or missing roots and never silently switch to another directory.
- [ ] E07 Keep repos and outputs consistent across CLI, app, web and MCP entry points.
- [ ] E08 Respect the chosen work area, default branch and repo selection on new work.
- [ ] E09 Keep previously saved files stable after mode, path or title changes.
- [ ] E10 Check generated instructions for paths that conflict with the user's settings.
- [ ] E11 Verify completion, reopen, discard and failed cleanup without losing saved files.
- [ ] E12 Inspect automatic exports, generated previews and attachment handling for surprise paths.

## F. Remote acceptance

- [ ] F01 Repeat A–E on the remote host with each supported agent.
- [ ] F02 Check remote CLI versions, credentials, agent choice, login and trust prompts.
- [ ] F03 Match remote IDs, tool events and status to the right local work.
- [ ] F04 Upload files to the right host and resolve remote paths and previews.
- [ ] F05 Preserve drafts, queue ordering, cancellation and approvals across disconnects.
- [ ] F06 Check sleep, wake, daemon restart and mismatched app/daemon versions.
- [ ] F07 Verify remote code roots and worktrees without referencing the Mac's home.
- [ ] F08 Measure latency and confirm that switching machines never cross-delivers input.
