# Lasagna for Mac: build plan

This is the plan for a native macOS app for Lasagna, written in SwiftUI. Its layout follows T3 Code (pingdotgg/t3code):

- works in a sidebar on the left,
- the agent's conversation as a chat in the middle,
- the work's details on the right.

The app is another client of the daemon, alongside the web UI. (When this plan was written Lasagna also had a terminal UI on tmux; it has since been removed, and the notes about it below are history.)

The plan is meant to be detailed enough to build from directly: by a Lasagna work on any machine, without access to the conversation that produced it.

There is also a visual version, with mock-ups of each iteration: https://claude.ai/artifact/LKqZGsdWqJjkHqPyEbB8zZ

## Decisions (made; don't reopen)

- **Native SwiftUI, macOS 14+.** No web view in a shell. The web UI stays as it is and can adopt the chat view later, through the same API.
- **Agents stay real Claude Code sessions in tmux.**
  - The chat is built from Claude's transcript JSONL.
  - The composer sends text through the daemon's existing `send` API.
  - Plugins, hooks, MCP and the agent's tmux pane are untouched.
  - There is no headless mode and no Agent SDK.
- **No new blocking hook.**
  - To answer one of Claude's permission or question dialogs, a client asks the daemon. The daemon checks that this dialog is on the agent's screen, then presses its keys.
  - A `PermissionRequest` hook that waits for a decision is the fallback only if pressing keys proves unreliable. It would be opt-in, because a wait inside every prompt would also slow down every other client.
- **Unsigned.**
  - The app is ad-hoc signed and shipped as `Lasagna.app.zip` on GitHub Releases.
  - `install.sh` and `lasagna update` fetch it with curl. curl doesn't set the quarantine flag, so Gatekeeper doesn't prompt.
  - A browser download needs System Settings → Privacy & Security → "Open Anyway" once.
  - Signing and notarization come later, if other people start using it.
- **Two PRs.**
  - **PR A:** everything needed to work in the app.
  - **PR B:** Mac extras and polish.
  - Each one is released and tried by hand before the next.

## Rules for every PR (no regressions)

- **Daemon changes only add.**
  - New endpoints, new event types, new fields.
  - Existing routes, payloads, hooks, the tmux layout and the status logic keep their behaviour.
  - The whole Go suite passes. New logic gets table tests built from real transcript samples, trimmed and anonymised, under `internal/chat/testdata/`.
- **Old clients ignore new event types.**
  - Check that the web UI skips unknown `type` values. Add a test if one doesn't.
  - Nodes on an older version answer new requests with an error that the app shows. They never crash.
- **The app's terminal view uses the screen stream's existing fit and unfit, with its viewer counting.** It must not leave a tmux window at the wrong size. That bug was fixed in v0.1.11 (#33); don't reintroduce it.
- **A broken app build can't block a CLI release.**
  - The app builds in its own release job, after the CLI assets have been uploaded. (Releases now come from `scripts/release.sh`, which builds everything before it publishes; see [releasing.md](releasing.md).)
  - `install.sh` and `update` treat the app as optional. If it is missing or fails, they warn and carry on.
- **CI.**
  - Swift build and tests run on `macos-latest`, only when `macapp/**` or the release workflow changes.
  - The Go job is unchanged and stays fast.
- **Before handing over a PR:**
  - Run the app against a throwaway daemon: `HOME=$(mktemp -d)`, `LASAGNA_SOCKET`, `LASAGNA_ADDR` on another port.
  - Never touch the user's running install or `~/.claude/settings.json`.
  - Fill in the PR's by-hand checklist.
- **Commits.** Plain commit messages, with no AI attribution and no em dashes.

## What exists today (build on it)

**Daemon address and auth.**
- The address is `~/.lasagna/addr`, normally `127.0.0.1:7433`.
- The token is in `~/.lasagna/token`.
- Requests send it as `Authorization: Bearer <token>`.

**Routes the app uses as they are:**

| Need | Route |
|---|---|
| List works | `GET /works` (includes joined machines' works as `<node>:<id>`, with `node`, `offline`) |
| One work | `GET /works/{id}` |
| Live updates | `GET /events` (WebSocket): first `snapshot` with all works (and the areas), then `created`, `updated`, `removed`, `status`, plus `nodes`, `web` and `areas` |
| Create | `POST /works` (summary, Jira space, images, `node` to run elsewhere) |
| Edit summary | `PATCH /works/{id}` |
| Links | `POST /works/{id}/links`, `DELETE /works/{id}/links/{n}`, `POST`/`DELETE /works/{id}/linked-prs`, `POST /works/{id}/tickets` |
| Attachments | `POST /works/{id}/attachments`, `GET /works/{id}/attachments/{n}` |
| Complete | `GET /works/{id}/unsaved`, then `POST /works/{id}/complete` (`{"discard": true}` to throw away unsaved work) |
| History | completed works: `GET /works?status=completed` |
| Lasagna approvals (copying a repo's secrets) | `GET /works/{id}/approvals`, `POST /approvals/{id}` |
| Type into the agent | `POST /works/{id}/send` (text plus Enter), `POST /works/{id}/keys` (allow-listed keys such as Escape, Enter, Tab, BTab, C-c, digits) |
| Terminal | `GET /works/{id}/screen` (WebSocket): screen frames down, keys up, `{"type":"resize","cols","rows"}`. The window is fitted while a viewer is open and handed back on close |
| Resume an ended agent | `POST /works/{id}/resume` |
| Nodes | `GET /nodes` |

All of these already go through to a joined machine's works.

**Hooks the daemon already receives:** SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, Notification, Stop and SessionEnd.
- Their payloads include `transcript_path`.
- Status already detects:
  - a permission prompt (`asks permission: X`),
  - AskUserQuestion and elicitation dialogs (`has a question for you`),
  - a question at the end of a reply (`asked you something`),
  - and done.

## PR A: the app you work in

### A1. Daemon: chat API (new package `internal/chat`)

**Keeping the transcript path.**
- On every hook, record its `transcript_path` against the work.
- Store it in a new nullable column `transcript` on works, added by a migration that only adds the column.
- If `/clear` or a resume changes the path, keep the latest one.

**Parsing.** `chat.Parse(r io.Reader) []Item` turns transcript JSONL into items:

```json
{"id":"<uuid of first line>","kind":"user","at":"2026-12-01T10:00:00Z","text":"…","images":1}
{"id":"…","kind":"assistant","at":"…","markdown":"…"}
{"id":"…","kind":"tools","at":"…","took_ms":23000,"calls":[{"tool":"Bash","summary":"gh pr view 815","ok":true}]}
{"id":"…","kind":"question","at":"…","prompt":"Which repo?","options":["web","api"],"multi":false,"answered":false}
{"id":"…","kind":"approval","at":"…","source":"claude","tool":"Bash","input":"gh pr merge 815 --squash","pending":true}
{"id":"…","kind":"note","at":"…","text":"Context compacted"}
```

**Parsing rules:**
- Consecutive `tool_use` and `tool_result` lines fold into one `tools` item. Its `took_ms` runs from the first call to the last result.
- `isSidechain` lines (subagents) fold into the `tools` group of the Task call that started them, as one call per subagent.
- Meta and system lines, and hook output, are skipped.
- A compact boundary becomes a `note`.
- Each `summary` is the tool's main input, cut to 120 characters. Bash shows the command, Edit and Write show the path, and Read and Grep show the pattern or path.
- `AskUserQuestion` becomes a `question` item. It is marked answered once its result has arrived.
- `pending` approvals don't come from the transcript; see A2.

**Endpoint and events.**
- `GET /works/{id}/chat?after=<id>&limit=200` returns `{"items":[…],"cursor":"<last id>"}`.
- It goes through to nodes like the other `/works/{id}` routes. Add it to the node allow-list, which is read-only.
- On Stop, PostToolUse, UserPromptSubmit and Notification hooks, the daemon reads the new lines and broadcasts `{"type":"chat","id":"<work>","items":[…]}` on `/events`.
- Old clients ignore it. Nodes forward it to the main, tagged.
- Cap any single item at 64 KB. Anything longer is cut, with `"truncated": true`.

**Tests:**
- `testdata/*.jsonl` taken from real sessions, trimmed and anonymised, with golden JSON outputs.
- The chat event fires on a hook.
- A work on a node gets its chat through the main.

### A2. Daemon: answering Claude's dialogs from any client

`GET /works/{id}/prompt` returns what the agent's screen is asking right now, or `{}`.

```json
{"kind":"permission","tool":"Bash","input":"gh pr merge 815","options":[{"key":"1","label":"Yes"},{"key":"2","label":"Yes, and don't ask again for gh pr merge"},{"key":"3","label":"No, and tell Claude what to do differently"}],"seen":"<hash of the dialog text>"}
{"kind":"question","prompt":"Which repo?","options":[{"key":"1","label":"web"},{"key":"2","label":"api"}],"multi":false,"seen":"…"}
```

**How the daemon reads the dialog:**
- It captures the agent pane, using the same capture as the screen stream, and recognises Claude Code's dialogs from their text.
- That covers the permission dialog's numbered options and the AskUserQuestion selector.
- The parsing lives in one file, `internal/chat/dialog.go`, so a Claude Code UI change is a one-file fix.
- Tests use captured screen text fixtures for each dialog.

**Answering:** `POST /works/{id}/prompt` with `{"seen":"…","choose":"1"}`, or `{"seen":"…","text":"…"}` to type a reply to option 3 or "Other".
- The daemon re-captures the screen first. If the dialog's hash no longer matches `seen`, it answers 409 and presses nothing. A stale card can never type into the chat.
- If it matches, the daemon presses the option's key, plus Enter where the dialog needs one, using the existing send-keys path.

**Events:**
- When the work's status becomes "asks permission" or "has a question", broadcast `{"type":"prompt","id":"<work>","prompt":{…}}`.
- Broadcast `{"type":"prompt","id":"<work>"}` with no prompt when it clears.

**Lasagna's own approvals** (copying a repo's `.env` files and git-crypt key to another machine) keep their existing API. The app shows them as cards too.

The prompt routes go through to nodes and join the node allow-list.

### A3. The app (`macapp/`)

**Layout:**
- `macapp/Package.swift`, a SwiftPM executable target `Lasagna`.
- Dependencies: SwiftTerm, plus swift-markdown or MarkdownUI for rendering. Pin exact versions.
- `macapp/Sources/Lasagna/`:
  - `App.swift`: the `@main` App and one window.
  - `Daemon/`:
    - `DaemonClient.swift`: reads the address and token from `~/.lasagna`, async/await HTTP.
    - `Events.swift`: `URLSessionWebSocketTask` with reconnect and backoff.
    - `Models.swift`: Codable mirrors of `api.Work`, `Event`, chat `Item`, `Prompt`.
  - `Store/AppStore.swift`: an `@Observable` store holding works, the selected work, each work's chat (kept per work and paged), and prompts.
  - `Views/`:
    - `Sidebar.swift`, `WorkRow.swift`
    - `ChatView.swift`, `ChatItemViews.swift`
    - `Composer.swift`
    - `PromptCard.swift`, `ApprovalCard.swift`
    - `TerminalView.swift` (SwiftTerm on `/works/{id}/screen`)
    - `DetailsPanel.swift`
    - `NewWorkSheet.swift`, `CompleteSheet.swift`, `HistoryView.swift`
- `macapp/Tests/LasagnaTests/`: decoding tests against the same JSON fixtures as the Go tests (copied at build time, or a shared `testdata` path), plus tests for the store's reducer.
- `macapp/scripts/bundle.sh`:
  - `swift build -c release --arch arm64 --arch x86_64`
  - assembles `Lasagna.app` (Info.plist with `LSMinimumSystemVersion` 14.0, `CFBundleShortVersionString` from the tag, and an icon placeholder)
  - `codesign --force --deep -s -` (ad-hoc), then `ditto -c -k --keepParent` to make the zip.

**Sidebar (left, 280pt):**
- **Each row shows:**
  - the repo badges (two-letter initials of each repo name),
  - the summary on one line, truncated,
  - a second line with the branch or ticket, or `⇢ <node>`,
  - the age of the last activity.
- **Status pill:**
  - Approval or Asked: amber.
  - Working: a small spinner.
  - Done: green.
  - Error: red.
  - Offline: grey.
- **Order:** works waiting on you first, then working, then the rest. Within each group, the daemon's order.
- **Top:** a search field (filters by summary, ticket and PR) and a new-work button.
- **Bottom:** "Completed N ›" opens History. The node status (`nodes 1/1`) turns amber when a node has a login warning.

**Chat (centre):**
- **User messages:** bubbles on the right, with image thumbnails.
- **Assistant messages:** markdown with tables, code blocks and links.
- **Tool groups:** a collapsed row, "Worked for 2m 14s ›", that expands to one line per call.
- **Notes:** dimmed.
- **Loading:** the newest 200 items load first, and scrolling up pages back with `after`. The view stays pinned to the bottom unless you've scrolled up, in which case a "New messages ↓" chip appears.
- **Prompt card:** pinned above the composer while a prompt is pending.
  - A permission card has a button for each option. The first is marked as the default, and number keys 1 to 3 choose.
  - A question card shows the options as buttons, with checkboxes for multi-select, and an "Other…" field.
  - Lasagna approvals show as Approve and Decline.
  - A 409 response reloads the prompt.
- **Composer:**
  - Return sends, Shift-Return makes a new line.
  - ⌘V with an image, or dropping a file, uploads it as an attachment and puts its path in the message, as `a` does today.
  - The composer is disabled, with "Waiting for your answer above", while a dialog is pending, because typing would go into the dialog.
  - Esc sends Escape (interrupt) after a confirmation the first time.
- **Header:**
  - The summary, editable in place.
  - The node badge.
  - ⌘T switches between chat and terminal.
  - A ⋯ menu with Resume, Open folder in Finder (local works only) and Complete.

**Terminal (⌘T):**
- SwiftTerm connected to the screen stream.
- It sends a resize when the view's size changes, and closes the stream when it is hidden.
- Copy works, and so does scrollback within the frame.

**Details (right, 260pt, ⌘⌥0 to toggle):**
- **Tickets:** with their status.
- **Repos:** each with its branch.
- **PRs grouped by repo:** with the same glyphs everywhere. Merged is a purple ◆, closed a grey ✕, draft ◌, and anything else shows its CI glyph.
- **Docs and attachments:** clicking opens them.
- **Actions:** "+ Link" (URL, optional title) and right-click → Remove.
- **Run on:** read-only.

**Sheets:**
- **New work (⌘N):**
  - A summary field with ticket keys detected.
  - An optional Jira space, defaulting to `~/.lasagna/last-jira-space`.
  - A Run on picker: this Mac by default, connected nodes enabled, offline ones disabled.
  - Paste or drop screenshots.
  - Create switches to the new work.
- **Complete (⌘⌫):**
  - Shows what will be removed, from `unsaved`.
  - With unsaved work it says "Not completed: …" and offers "Discard and complete", with a warning.
- **History:** completed works, newest first. A row opens its first PR or ticket in the browser.

**Keyboard:**
- ⌘1 to ⌘9 jump to works.
- ⌥⌘↑ and ⌥⌘↓ (or ⌘[ and ⌘]) go to the previous and next work.
- ⌘K opens Go to Work: search every open work by summary, ticket, repo or PR, Return to open it. ⌘F focuses the sidebar search.
- ⌘N new, ⌘T terminal, ⌘⌫ complete, ⌘E edit summary, ⌘L add link.

**Errors and offline:**
- If the daemon isn't running, a full-window state shows "Lasagna isn't running", a "Start" button (runs `lasagna daemon` detached) and a retry with backoff.
- An offline node greys its works and disables their actions, with a tooltip.

### A4. Packaging, release, install

**release.yml** (since replaced by `scripts/release.sh`; see [releasing.md](releasing.md)):
- New job `macapp` on `macos-latest`, after the CLI job.
- It runs `macapp/scripts/bundle.sh` with the tag, uploads `Lasagna.app.zip`, and appends its sha256 to `checksums.txt` by re-uploading that file.
- If this job fails, the CLI release still stands.

**ci.yml:** new job `macapp`, path-filtered to `macapp/**` and `.github/workflows/**`, running `swift build` and `swift test`.

**install.sh:**
- After installing the binary, on macOS, if the release has `Lasagna.app.zip`: download it, verify the checksum and unzip it to `~/Applications/Lasagna.app`.
- Skip it with `LASAGNA_NO_APP=1`.
- Any failure only prints a warning.

**`lasagna update`:** the same, replacing the app in place. If the app is running, show "Quit Lasagna.app to finish updating" and swap it on its next start instead of killing it.

**`lasagna app`:** opens the app with `open -a`. This is a command the user runs, never something run in the background.

### PR A by-hand checklist

The user runs these on the real machines after release:

1. `lasagna update` on both Macs. `~/Applications/Lasagna.app` exists and opens with no Gatekeeper prompt.
2. **Sidebar:** shows every work, the second Mac's with `⇢`, with status changing live as an agent works.
3. **Chat:** a busy work's chat grows live, tool groups collapse, and the PR table renders.
4. **Composer:** send a message, and it appears in the terminal (⌘T) too.
5. **Permission prompt:** trigger one (a Bash command outside the allow list). The card appears, Allow works, and the terminal shows the dialog gone.
6. **Question:** an AskUserQuestion appears as buttons, and choosing one answers it.
7. **Screenshot:** paste one into the composer. The agent receives the path and reads the image.
8. **Terminal:** ⌘T shows the terminal. Type in it, resize the window, switch back.
9. **New work:** ⌘N with Run on: mini creates the work there and opens it.
10. **Links and complete:** add a link, remove it, then complete a work. It disappears from the app and the web UI, and doesn't come back.
11. **History:** lists the completed work.
12. **Daemon down and back:** quit the daemon (`lasagna stop`). The app shows its offline state, and Start brings it back.

## PR B: Mac extras and polish

**Notifications:**
- Posted with `UNUserNotificationCenter`, with permission asked on first launch, for:
  - permission and question prompts,
  - Lasagna approvals,
  - done (only when the work isn't the one in front),
  - errors,
  - a node going offline or logged out.
- **Categories with actions:**
  - Permission: Allow / Decline, using `POST /works/{id}/prompt` with `seen`.
  - Lasagna approval: Approve / Decline.
  - Others: Open.
- Clicking a notification opens the work.
- **No duplicates:** at most one notification per work per prompt `seen`, replaced on change and removed when the prompt clears.
- **Settings:** a switch per kind.

**Menu bar item** (`MenuBarExtra`): the count of works waiting on you. The menu lists them with their pill, followed by Open Lasagna, New work…, and Quit.

**Dock badge:** the same count.

**Global hotkey:** default ⌥⌘L, configurable. It brings the window to the front, using a Carbon `RegisterEventHotKey` wrapper with no extra permissions.

**Quick new work:** a second hotkey, default ⌥⌘N, configurable. It opens a floating glass panel over whatever app is in front (on every Space and over full-screen apps) without bringing Lasagna's window forward. ↩ starts the work, ⇧↩ starts it in Plan mode, ⌘↩ starts it and shows it in the main window, ⌥↩ is a new line, esc or a click outside closes it and keeps the draft. After a start a small toast at the top right says so, with Open. It makes works through the same draft and request as the ⌘N sheet.

**Login item:**
- `SMAppService.mainApp` keeps the app running at login. Off by default, with a switch in Settings.
- The app starts the daemon if it isn't running. Recheck how `lasagna daemon` is started today, and keep the pid file and `lasagna stop` working.

**Settings (⌘,):**
- **General:** login item, hotkey, notifications.
- **Web:** on/off and the URL, through `GET`/`POST /web`, with a Copy button.
- **Machines:** list nodes, invite (shows the join command), remove.
- **Jira:** shows `jira.via`.

**Icon:** a simple layered-lasagna glyph, as `.icns` built from one SVG in the repo.

**Update prompt:** (replaced since by the update window: see Software update below.)

### PR B by-hand checklist

1. With the app hidden, a permission prompt shows a notification. Allow from the notification works, and the notification goes away.
2. The menu bar count and dock badge match the number of works waiting on you.
3. ⌥⌘L brings the app forward from any app.
4. Turn on the login item and log out and back in. The app and the daemon are running.
5. Settings → Web shows the URL. Machines lists mini, and invite prints a join command.
6. The update prompt appears when a newer release exists (test by faking `latest-release.json` in a throwaway HOME).

## v0.3.0: live progress, diffs and actions

Built on PR A and PR B, with the same no-regression rules.

**Daemon (additive):**
- The chat is also read on PreToolUse, and about every second while a work's status is working. The poll starts and stops with the status.
- A tool call has `at` (when it was made); a file edit has `path`, `added` and `removed` (from the patch Claude Code keeps in `toolUseResult`). A Task or Agent call has `agent`: the subagent's type, task, latest 50 calls, how long it ran and whether it still runs, read from `<session>/subagents/agent-*.jsonl` and its `.meta.json`.
- `GET /works/{id}/mode`: `{"model":"claude-opus-5-5","mode":"plan"}`. The model is the transcript's latest assistant message's; the mode is read from the footer under Claude's input box (`internal/chat/dialog.go`), and is empty while a dialog covers it.
- `GET /works/{id}/diff`: each worktree against origin's default branch (then origin/main, origin/master, main, master), from the merge base, committed or not, with untracked files, per file and hunk, capped. It also counts uncommitted files and unpushed commits. Read-only, on the node allow-list.
- `works.pinned` (a migration that only adds the column), set with `PATCH /works/{id}` `{"pinned":true}`. The sidebar puts pinned works first.
- `POST /works/{id}/prs` takes an optional `commit` message: after the user's OK, the worktree's changes are committed with it before the push.

**App:**
- A running call shows as "Running Bash: … · 6m 32s", ticking; "Working · 9m 28s" sits at the foot of the chat while the agent works, timed from the user's last message.
- Each turn that edited files ends with "N changed files +a −r", opening to the files, and "Open diff" opens the diff sheet.
- Model and mode chips in the composer. A model switch sends `/model <alias>`. A mode switch presses BTab one at a time, reading the mode after each press, and stops at the mode asked for, or says the mode isn't offered.
- "Commit & PR" in the header opens a sheet (repo, title, commit message when something is uncommitted, description, draft), then commits, pushes and opens it. Local works only: a joined machine's PRs are opened there.
- Pin and the right-click menu in the sidebar.

## Work areas

The sidebar groups works into named, coloured areas, the same in the Mac app and the web UI.

**Daemon:**
- Tables `areas` (id, name, colour, position, collapsed) and `work_places` (work id, area, position), made by the migration if missing. The main machine keeps both, its joined machines' works included (by `<node>:<id>`). A completed work keeps its place, so reopening it puts it back.
- `GET /areas` returns `{"areas":[…],"places":{"<work id>":{"area":"ar-…","position":2}}}`. A work with no place, or in an area that's gone, is in Unsorted.
- `POST /areas` `{"name","color","work"}` (work is optional: it moves in), `PATCH /areas/{id}` `{"name","color","collapsed"}`, `DELETE /areas/{id}` (its works go to Unsorted), `PUT /areas/order` `{"ids":[…]}`, and `PUT /works/{id}/area` `{"area","before"}` (area "" is Unsorted; before is the work it goes in front of, else last). Each answers with the whole `GET /areas`.
- Colours are one of `#f0883e`, `#4c8dff`, `#3fb950`, `#b083f0`, `#f778ba`, `#e3b341`, `#39c5cf`, `#8b8b90`.
- An `areas` event carries the same body after any change; the `snapshot` carries it too.
- `POST /works` takes `area`: the new work goes last in it.

**App and web:**
- Pinned works stay on top. Unsorted comes next, only when it has works; then each area as a tinted box with its name, count, chevron and ••• (rename, recolour, delete). A collapsed area says how many of its works need you.
- Drag a work to reorder it or move it to another area; drag an area by its header to reorder areas; while dragging a work, a target at the end makes a new area for it. Right-click a work for Move to Area.
- The New area button beside New work opens the editor at the end of the list. New tasks start in Unsorted, or in Now when the list is by priority.

## Not now

- The App Store, signing and notarization.
- Windows and Linux apps.
- Headless agents.
- Adopting the chat view in the web UI. That is a natural follow-up, since the API is shared.

## Risks

- **Claude Code changes its dialog layout.** The dialog parser lives in one file and has screen fixtures. If it fails, the card shows "Answer in the terminal", with a ⌘T button. Nothing is pressed blind.
- **Transcript format changes.** The parser skips unknown lines, and tests pin the formats we know. A work whose transcript can't be read shows the terminal view by default.
- **The app can't be checked by eye from automation.** No GUI apps run in the background on Vaibhav's machine. Each PR ends with the checklist above, run by hand.

## Software update

- **Lasagna > Check for Updates…** and **About Lasagna** sit in the app menu. The About window shows the version and build, Check for Updates and a link to the releases.
- The update window follows Sparkle's layout, built natively: the icon, "A new version of Lasagna is available!", "**vX** is available; you have vY", the release notes rendered from the GitHub release's Markdown, Skip This Version, Remind Me Later and Install and Relaunch, and "Automatically download and install updates in the future".
- It opens on a manual check, and by itself once per new version (GET /updates says when). Remind Me Later waits a day; Skip This Version waits for a newer version. A manual check with nothing newer says "You're up to date: Lasagna vX".
- Install and Relaunch runs `lasagna update --json` and shows its stages in the same window: Downloading (MB of MB), Verifying, Installing, Relaunching. On a failure it shows the error and Try Again; nothing was replaced. The new app waits beside the running one as `.Lasagna-next.app`, and a small helper swaps it in once the app quits, then opens it. If local sessions are active or Lasagna cannot check them, the app asks before quitting, unless Lasagna is allowed to run in the background (its login item is on). Right after the daemon restarts, the app asks it for sessions directly, for up to 5 seconds, before saying it couldn't check. **Keep Lasagna Open** leaves the update staged. On startup the app defers a staged relaunch until it can verify that there are no active local sessions.
- Closing the main window leaves the app running in the menu bar. Quitting or restarting the app can stop local agents and servers if macOS disallows background activity. The Mac setting is under **System Settings → General → Login Items & Extensions**. Older app versions lack the confirmation, so finish active local sessions before upgrading from those versions.
- With automatic installs on, the daemon downloads and checks new versions in the background; the sidebar foot shows **Restart to update** and the app menu **Restart to Update**. Nothing restarts by itself.
- Joined machines older than the version being installed are listed with **Update it too** (or "update it on that machine" for ones too old to ask). After this Mac updates, the window offers to update the ones still behind.
- Settings > General > Updates: check automatically, download and install automatically, the channel (Stable or Beta), Last checked with Check Now, and Revert to the previous version. They live in the daemon's config, so the web UI agrees.
