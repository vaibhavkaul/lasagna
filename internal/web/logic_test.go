package web

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
)

// runChecks bundles TypeScript checks against src and runs them in node,
// which must print "ok". Skipped where node isn't installed or doesn't run.
func runChecks(t *testing.T, name, checks string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node isn't installed")
	}
	if exec.Command(node, "--version").Run() != nil {
		t.Skip("node doesn't run here")
	}
	_, file, _, _ := runtime.Caller(0)
	src := filepath.Join(filepath.Dir(file), "src")
	res := api.Build(api.BuildOptions{
		Stdin:    &api.StdinOptions{Contents: checks, ResolveDir: src, Loader: api.LoaderTS, Sourcefile: name},
		Bundle:   true,
		Format:   api.FormatIIFE,
		Platform: api.PlatformNode,
		LogLevel: api.LogLevelSilent,
	})
	if len(res.Errors) > 0 {
		t.Fatalf("bundling: %v", res.Errors[0].Text)
	}
	cmd := exec.Command(node)
	cmd.Stdin = strings.NewReader(string(res.OutputFiles[0].Contents))
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("checks failed: %v\n%s", err, out)
	}
}

func TestAgentSelection(t *testing.T) {
	runChecks(t, "agent_selection_check.ts", `
import { activityLabel, agentName, agentPickerName, agentReady, agentStatus, awaitsCodexConversation, belongsToNativeChat, compactAgentName, isClaude, selectedAgent, showTerminal, type Agent } from './agent-selection';
const eq = (got: unknown, want: unknown) => {
  if (got !== want) throw new Error(String(got) + ' != ' + String(want));
};
const claude: Agent = { id: 'claude', name: 'Claude Code', installed: false, sign_in: 'unknown', chat: true };
const codex: Agent = { id: 'codex', name: 'Codex', installed: true, sign_in: 'unknown', chat: false };
const muse: Agent = { id: 'muse', name: 'Muse', installed: true, sign_in: 'signed_out', chat: false };
const agy: Agent = { id: 'agy', name: 'Antigravity', installed: true, sign_in: 'signed_in', chat: false };
const local = { default: 'codex', agents: [claude, codex, muse] };
const remote = { default: 'agy', agents: [agy] };
eq(selectedAgent(local, ''), codex);
eq(selectedAgent(local, 'muse'), muse);
eq(selectedAgent(remote, ''), agy);
eq(selectedAgent(remote, 'codex'), undefined);
eq(selectedAgent(null, 'codex'), undefined);
eq(agentReady(claude), false);
eq(agentReady(codex), true);
eq(agentReady(muse), false);
eq(agentReady(agy), true);
eq(agentStatus(claude), 'Unavailable');
eq(agentStatus(codex), 'Sign-in unknown');
eq(agentStatus(muse), 'Signed out');
eq(agentStatus(agy), 'Signed in');
eq(agentName(), 'Claude Code');
eq(agentName('agy'), 'Antigravity');
eq(agentPickerName('agy'), 'Antigravity (experimental, Terminal only)');
eq(agentPickerName('agy', 'Antigravity (Experimental)'), 'Antigravity (experimental, Terminal only)');
eq(agentPickerName('codex', 'Codex'), 'Codex');
eq(compactAgentName(), 'Claude');
eq(compactAgentName(''), 'Claude');
eq(compactAgentName('claude'), 'Claude');
eq(compactAgentName('codex'), 'Codex');
eq(compactAgentName('muse'), 'Muse');
eq(compactAgentName('agy'), 'AGY');
eq(compactAgentName('custom', 'Custom agent'), 'Custom agent');
eq(isClaude({}), true);
eq(showTerminal({}, false), false);
eq(showTerminal({ agent: 'claude' }, true), true);
eq(showTerminal({ agent: 'codex' }, false), true);
eq(showTerminal({ agent: 'codex', status: 'running', native_chat: true }, false), false);
eq(showTerminal({ agent: 'muse', status: 'running', native_chat: true }, true), true);
eq(showTerminal({ agent: 'muse', status: 'ended', native_chat: true }, false), true);
eq(showTerminal({ agent: 'agy', status: 'running', native_chat: true }, false), true);
const unboundCodex = { agent: 'codex', status: 'running', native_chat: true };
eq(awaitsCodexConversation(unboundCodex), true);
eq(awaitsCodexConversation({ ...unboundCodex, agent_session_id: 'thread-1' }), false);
eq(awaitsCodexConversation({ ...unboundCodex, status: 'ended' }), false);
eq(awaitsCodexConversation({ ...unboundCodex, native_chat: false }), false);
eq(awaitsCodexConversation({ ...unboundCodex, agent: 'muse' }), false);
eq(belongsToNativeChat('thread-1:12:0', 'thread-1'), true);
eq(belongsToNativeChat('thread-12:12:0', 'thread-1'), false);
eq(belongsToNativeChat('thread-1:12:0', 'thread-2'), false);
eq(belongsToNativeChat(':12:0', ''), false);
eq(activityLabel({ agent: 'muse', status: 'running', activity: 'active' }), 'Active');
eq(activityLabel({ agent: 'codex', status: 'running', activity: 'quiet' }), 'Quiet');
eq(activityLabel({ agent: 'codex', status: 'ended', activity: 'quiet' }), '');
eq(activityLabel({ agent: 'agy', status: 'queued', activity: 'active' }), '');
eq(activityLabel({ status: 'working', activity: 'active' }), '');
console.log('ok');
`)
}

func TestNativeChatEchoes(t *testing.T) {
	runChecks(t, "native_chat_echo_check.ts", `
import { isNativeSlashCommand, nativeEchoAfter, reconcileNativeEchoes, resolveNativeOutbox, type NativeEcho } from './logic';
const eq = (got: unknown, want: unknown) => {
  if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(JSON.stringify(got) + ' != ' + JSON.stringify(want));
};
const user = (id: string, text: string) => ({ id, kind: 'user', text });
const historic = user('session:20:0', 'repeat me');
const anchor = { id: 'session:100:1', kind: 'assistant' };
const after = nativeEchoAfter([anchor, historic]);
const first: NativeEcho = { id: 1, text: ' repeat\n me ', after, expiresAt: 120000 };
const second: NativeEcho = { ...first, id: 2 };
const repeated = user('session:100:2', 'repeat me');
eq(reconcileNativeEchoes([first], [historic, anchor]), [first]);
eq(reconcileNativeEchoes([first], [anchor, { ...repeated, kind: 'assistant' }]), [first]);
const remaining = reconcileNativeEchoes([first, second], [historic, anchor, repeated]);
eq(remaining, [{ ...second, after: { offset: 100, index: 2 } }]);
eq(reconcileNativeEchoes(remaining, [repeated]), remaining);
eq(reconcileNativeEchoes(remaining, [user('session:102:0', 'repeat me'), repeated]), []);

eq(reconcileNativeEchoes([{ ...first, after: undefined }], [repeated]), []);
eq(reconcileNativeEchoes([first], [{ ...repeated, text: 'repeat m', truncated: true }]), []);
const sending: NativeEcho = { ...first, expiresAt: undefined };
eq(reconcileNativeEchoes([sending], [repeated]), [sending]);
eq(reconcileNativeEchoes([sending], [repeated], true), []);
const queued: NativeEcho = { ...first, expiresAt: undefined, queued: 'abc123' };
eq(reconcileNativeEchoes([queued, second], [repeated]), [queued, second]);
const sent = resolveNativeOutbox(queued, 'abc123', { state: 'sent' }, 120000)!;
eq(reconcileNativeEchoes([sent, second], [repeated, user('session:102:0', 'repeat me')]), []);
eq(resolveNativeOutbox(queued, 'stale', { state: 'cancelled' }, 120000), queued);
eq(resolveNativeOutbox(queued, 'abc123', { state: 'queued' }, 120000), queued);
eq(resolveNativeOutbox(queued, 'abc123', { state: 'cancelled' }, 120000), null);
eq(resolveNativeOutbox(queued, 'abc123', { state: 'failed', error: 'Turn ended' }, 120000)?.notice, 'Turn ended');
const unknown = resolveNativeOutbox(queued, 'abc123', { state: 'unknown' }, 120000)!;
eq(unknown.notice, 'Queued message status unknown');
eq(unknown.queued, undefined);
eq(reconcileNativeEchoes([unknown, second], [repeated]), [unknown]);
eq(isNativeSlashCommand('  /model\n'), true);
eq(isNativeSlashCommand('/namespace:command-name_2 value'), true);
eq(isNativeSlashCommand('/Users/example/file'), false);
eq(isNativeSlashCommand('/tmp/screenshot.png please review'), false);
eq(isNativeSlashCommand('Please explain /model'), false);
eq(isNativeSlashCommand('/'), false);
console.log('ok');
`)
}

// TestWebLogic runs the web UI's page-free rules in node: the app's height
// while a phone's keyboard is up, where an @mention goes, how approvals and
// deliveries read, which pair items Send all takes, and the address kept
// after signing in.
func TestWebLogic(t *testing.T) {
	runChecks(t, "logic_check.ts", `
import { viewportFrame, mentionQuery, mentionCandidates, mentionRoute, approvalVerb, approvalPlace, approvalTitle, pendingApprovals,
  deliveryLine, pairSendable, pairLabel, pairPlace, pairUnread, mergePairItem, shortLink, markdown, prStacks } from './logic';
import { keepDestination } from './route';
const eq = (got: any, want: any, what: string) => {
  const g = JSON.stringify(got), w = JSON.stringify(want);
  if (g !== w) throw new Error(what + ': ' + g + ' != ' + w);
};

// No keyboard: the app is the whole screen.
eq(viewportFrame({ height: 844, pageTop: 0, scale: 1, layoutHeight: 844 }), { height: 844, shift: 0, keyboard: false }, 'no keyboard');
// iOS keyboard up, page panned 120px to show the field: the app takes the
// visible part and moves down to it.
eq(viewportFrame({ height: 508.4, pageTop: 120, scale: 1, layoutHeight: 844 }), { height: 508, shift: 120, keyboard: true }, 'iOS keyboard');
// Chrome on Android with resizes-content: the layout shrank too.
eq(viewportFrame({ height: 500, pageTop: 0, scale: 1, layoutHeight: 500 }), { height: 500, shift: 0, keyboard: false }, 'resized layout');
// Pinch-zoomed in: the app keeps the layout's height and stays put.
eq(viewportFrame({ height: 300, pageTop: 200, scale: 2.5, layoutHeight: 844 }), { height: 844, shift: 0, keyboard: false }, 'zoomed');
eq(viewportFrame({ height: 0, pageTop: 0, scale: 1, layoutHeight: 700 }).height, 700, 'no visual viewport height');

const dana = { login: 'dana-q', name: 'Dana Quill', asks: ['x'] };
const dan = { login: 'dmoss', name: 'Dan Moss', style: ['y'] };
const nobody = { login: 'ana', name: 'Ana Vale' };
const people = [dan, dana, nobody];
eq(mentionQuery('@Da'), 'Da', 'query');
eq(mentionQuery('@Dana why'), null, 'query after a space');
eq(mentionQuery('hi @Dana'), null, 'not at the start');
eq(mentionCandidates('da', 'dana-q', people).map((t) => t.login), ['dana-q', 'dmoss'], 'pair first');
eq(mentionCandidates('', undefined, people).map((t) => t.login), ['dmoss', 'dana-q'], 'only built profiles');
eq(mentionRoute('@Dana is this safe?', 'dana-q', people), { login: 'dana-q', question: 'is this safe?' }, 'route by first name');
eq(mentionRoute('@dmoss  why  ', undefined, people), { login: 'dmoss', question: 'why' }, 'route by login');
eq(mentionRoute('@Ana hi', undefined, people), null, 'no profile goes to the agent');
eq(mentionRoute('email me @Dana', undefined, people), null, 'not at the start goes to the agent');
eq(mentionRoute('@Dana', undefined, people), { login: 'dana-q', question: '' }, 'no question yet');

const pr = { id: 'ap-2', work: 'w-d4f0', kind: 'pr_create', summary: 'Open a PR', repo: 'billing-service', title: 'Retry webhooks', draft: true, created: 20 };
const tk = { id: 'ap-1', work: 'w-77aa', kind: 'ticket_create', summary: 'Create WEB ticket: Fix login', space: 'WEB', created: 10 };
const mv = { id: 'ap-3', work: 'w-d4f0', kind: 'work_move', summary: 'Move this work to mini', machine: 'mini', created: 30 };
eq(approvalVerb(pr) + approvalPlace(pr), 'open a draft PR in billing-service', 'PR approval');
eq(approvalVerb(tk) + approvalPlace(tk), 'create a ticket in Jira WEB', 'ticket approval');
eq(approvalTitle({ ...tk, title: '' }), 'Create WEB ticket: Fix login', 'title falls back to the summary');
eq(approvalVerb(mv) + approvalPlace(mv), 'move this work to mini', 'move approval');
eq(pendingApprovals([{ id: 'w-d4f0', approvals: [pr] }, { id: 'w-77aa', offline: true, approvals: [tk] }]).map((x) => [x.workId, x.offline]),
  [['w-77aa', true], ['w-d4f0', false]], 'oldest first');

eq(deliveryLine({ state: 'sending' }).text, 'Sending to the agent…', 'sending');
eq(deliveryLine({ state: 'failed', error: 'agent busy' }), { kind: 'failed', text: "Didn't reach the agent", why: 'Why: agent busy' }, 'failed');
eq(deliveryLine({ state: 'delivered' }).text, '✓ Sent to the agent', 'delivered');
eq(deliveryLine(undefined).kind, 'none', 'nothing sent');
eq(deliveryLine(undefined, '').kind, 'sent', 'an old card');

eq([{ kind: 'concern', say: 'a' }, { kind: 'nice', say: 'b' }, { kind: 'question', say: 'c', sent: true }, { kind: 'question', say: 'd', queued: true },
  { kind: 'concern', say: '' }, { kind: 'question', say: 'e' }].filter(pairSendable).map((x) => x.say), ['a', 'e'], 'send all takes');
eq(pairLabel({ kind: 'answer', via: 'agent' }) + ' ' + pairLabel({ kind: 'concern' }), 'ANSWERED THE AGENT CONCERN', 'labels');
eq(pairPlace({ kind: 'concern', file: 'internal/billing/sender.go', line: 88 }), 'sender.go:88', 'place');
eq(pairUnread([{ at: 5 }, { at: 9, via: 'tab' }, { at: 9, state: 'thinking' }, { at: 9 }], 5), 1, 'unread');
const p = { login: 'dana-q', items: [{ id: 'pi-1', login: 'dana-q' }] };
eq(mergePairItem(p, { id: 'pi-2', login: 'dana-q' })!.items!.map((x: any) => x.id), ['pi-1', 'pi-2'], 'merge adds');
eq(mergePairItem(p, { id: 'pi-1', login: 'dana-q', ignored: true })!.items!.length, 0, 'merge drops ignored');
eq(mergePairItem(p, { id: 'pi-3', login: 'dmoss' }), p, "another teammate's answer stays out");
eq(shortLink('https://github.com/acme/billing-service/pull/640'), 'billing-service #640', 'short link');

// Stacked PRs: children go under their parent, a PR on its own stays flat,
// and duplicate heads or a cycle leave the list as it was.
const spr = (number: number, base: string, head: string) => ({ number, base, head });
const stacked = (prs: any[]) => prStacks(prs).map((s) => s.pr.number + ':' + s.depth).join(' ');
eq(stacked([spr(3, 'b', 'c'), spr(9, 'main', 'x'), spr(1, 'main', 'a'), spr(2, 'a', 'b'), spr(4, 'a', 'd')]), '9:0 1:0 2:1 3:2 4:1', 'stacks');
eq(stacked([spr(1, 'main', 'a'), spr(2, 'a', 'b'), spr(3, 'b', 'c')]), '1:0 2:1 3:2', 'chain');
eq(stacked([spr(1, 'main', 'a'), spr(2, 'main', 'a'), spr(3, 'a', 'c')]), '1:0 2:0 3:0', 'duplicate heads');
eq(stacked([spr(1, 'b', 'a'), spr(2, 'a', 'b'), spr(3, 'main', 'c')]), '1:0 2:0 3:0', 'cycle');

// Markdown: emphasis stays out of links and code, and text that looks like
// the renderer's own placeholders is only text.
eq(markdown('See [a_b_c](https://x.dev/a**b**c) and *\x60x*y\x60*'),
  '<p>See <a href="https://x.dev/a**b**c" target="_blank" rel="noopener">a_b_c</a> and <em><code>x*y</code></em></p>', 'markdown nesting');
eq(markdown('**[_why_](https://x.dev)** <b>'), '<p><strong><a href="https://x.dev" target="_blank" rel="noopener"><em>why</em></a></strong> &lt;b&gt;</p>', 'markdown link text');
eq(markdown('a \u00007\u0000 b'), '<p>a 7 b</p>', 'markdown NUL');

eq(keepDestination('?work=mini%3Aw-92fa&login=bad', ''), '/?work=mini%3Aw-92fa', 'keeps the work');
eq(keepDestination('?login=bad', ''), '/', 'nothing to keep');
console.log('ok');
`)
}

func TestNativeChatToolLifecycle(t *testing.T) {
	runChecks(t, "native_chat_tool_lifecycle_check.ts", `
import { mergeChatItems } from './logic';
const eq = (got: unknown, want: unknown) => {
  if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(JSON.stringify(got) + ' != ' + JSON.stringify(want));
};
const session = 'current';
const first = { id: 'current:1:0', kind: 'user' };
const reply = { id: 'current:3:0', kind: 'assistant' };
const start = { id: 'current:2:0', kind: 'tools', calls: [{ running: true, ok: false }] };
// The API omits running when it is false.
const done = { ...start, calls: [{ ok: false }], took_ms: 2500 };
const wrong = { ...done, id: 'previous:2:0' };
const live = mergeChatItems([first, start, reply], [done], session);
eq(live, [first, done, reply]);
if (mergeChatItems(live, [start, wrong], session) !== live) throw new Error('stale event changed a completed row');
eq(mergeChatItems([], [first, start, reply, done, start], session), live);
eq(mergeChatItems([], [done, start], session), [done]);
// An older result may complete a visible tool without moving it to the top.
eq(mergeChatItems([start, reply], [first, done], session, true), live);
eq(mergeChatItems([done, reply], [first, start], session, true), live);
eq(mergeChatItems([reply], [first, start, done, start], session, true), live);
// Either source can have the result when the initial page meets live events.
eq(mergeChatItems(mergeChatItems([], [first, start, reply], session), [done], session), live);
eq(mergeChatItems(mergeChatItems([], [first, done, reply], session), [start], session), live);
const returned = { ...done, calls: [{ id: 'exec:1', tool: 'Bash', ok: true, exit_code: 0 }] };
const background = { ...returned, calls: [{ id: 'exec:1', tool: 'Bash', running: true, background: true, ok: false }] };
const otherJob = { ...background, calls: [{ ...background.calls[0], id: 'exec:2' }] };
const settled = { ...background, calls: [{ ...background.calls[0], running: false, summary: 'Exit status unavailable' }] };
eq(mergeChatItems([returned], [background], session), [background]);
eq(mergeChatItems([returned], [background], session, true), [returned]);
eq(mergeChatItems([returned], [otherJob], session), [returned]);
eq(mergeChatItems([background], [returned], session), [background]);
eq(mergeChatItems([background], [settled], session), [settled]);
eq(mergeChatItems([settled], [background], session), [settled]);
// Ordinary tool groups and non-tool rows still take live replacements.
const claude = { ...start, id: 'group' };
const growing = { ...claude, calls: [{ ok: true, running: false }, { ok: false, running: true }] };
eq(mergeChatItems([claude], [growing]), [growing]);
console.log('ok');
`)
}
