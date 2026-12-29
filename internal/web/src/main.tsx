// The Lasagna web UI, laid out like the Mac app: works on the left, the
// agent as a chat in the middle (or its terminal), the work's details on the
// right; on a phone, a works list and then a work's chat. Served by the
// daemon, bundled by cmd/webbuild into internal/web/dist.
import { h, render, Fragment } from 'preact';
import { useState, useEffect, useLayoutEffect, useRef, useMemo, useCallback } from 'preact/hooks';
import { Terminal } from '@xterm/xterm';
import {
  ls, setSignedOut, HttpError, api, enc, safeHref, wpath, wsURL, isPhone, usePhone, isWide, when, ago, took, since, useNow, plural, useAction,
  showToast, Toast, fail, Mark, Badge, Sheet, WorkspacePage, Switch, copyText, tapFocus, Boundary, composing, memo, usePopover,
} from './common';
import { Machines, Settings, Welcome, onVoiceEvent } from './settings';
import { WorkflowsSheet, WorkflowCard } from './workflows';
import { TeammatesSheet, TakeCard, TakeMenu, MessageTake, WhoReviews, useTeammates, startTake, takeBlocker, Avatar, possessive, profileOf, profilesOf } from './teammates';
import * as Look from './theme';
import { AreaList, areaMenuItems, newWorkArea, noteOpened, openAreaEditor, setAreas } from './areas';
import * as Use from './use';
import { workFromHash, workFromLocation, workHash, keepDestination, settingsFromLocation } from './route';
import { ApprovalBar, ApprovalCard, ApproveBadge, MovingCard } from './approvals';
import {
  PairTabs, PairTab, PairChatCard, MentionList, PairPicker, PairFace, mentionsFor, pairBlocker, pairPeople, startPair, endPair,
  askPair, unreadFor, type Pairing,
} from './pairing';
import { viewportFrame, mentionQuery, mentionRoute, mergePairItem, mergeChatItems, markdown, firstName, hasProfile, prStacks, isNativeSlashCommand, nativeEchoAfter, reconcileNativeEchoes, resolveNativeOutbox, isLoopbackURL, remoteLoopbackHint, type NativeEcho, type NativeOutboxStatus } from './logic';
import { AgentPicker, useAgents } from './agents';
import { activityLabel, agentName, agentReady, belongsToNativeChat, compactAgentName, hasNativeChat, isClaude, selectedAgent, showTerminal } from './agent-selection';
import { NativeInteractionPanel, useNativeInteraction } from './interaction';
import {
  ChatArtifacts, ChatAttachmentMessage, ChatAttachments, LocalLinks, isAttachmentPath, messageWithAttachments,
  splitMessageAttachments, type AttachmentWork, type ChatArtifact, type WorkAttachment,
} from './chat-content';

type Work = any;
type Item = any;
type ChatCall = {
  id?: string;
  tool: string; summary: string; ok: boolean;
  running?: boolean; background?: boolean; exit_code?: number;
  at?: string; path?: string; added?: number; removed?: number;
  detail?: string; links?: string[]; box?: string; local?: string;
  artifacts?: ChatArtifact[];
  agent?: {
    name?: string; type?: string; description?: string; model?: string;
    calls?: ChatCall[]; more?: number; took_ms?: number; running?: boolean;
  };
  helper?: {
    name: string; harness?: string; status?: string; task?: string;
    reply?: string; took_ms?: number; running?: boolean;
  };
};

function allPRs(w: Work): any[] {
  const out: any[] = [];
  for (const r of w.repos || []) for (const p of r.prs || []) out.push({ ...p, repo: p.repo || r.name });
  for (const p of w.linked_prs || []) if (!out.some((x) => x.url === p.url)) out.push(p);
  return out;
}

const waits = (w: Work) => w.status === 'needs_input' || (w.approvals || []).length > 0;
const working = (w: Work) => w.status === 'working' || w.status === 'starting';
const hasAgent = (w: Work) => !['queued', 'ended', 'completed'].includes(w.status);

// The sidebar's order, as the Mac app's: pinned works first, then the rest
// in the daemon's order. A work's status never moves it, so
// the list stays put while agents work.
function sidebarOrder(works: Work[]): Work[] {
  return [...works.filter((w) => w.pinned), ...works.filter((w) => !w.pinned)];
}

// Works whose summary, id, tickets, repos or PRs match the search: the
// sidebar's search and the quick switcher.
function matchWorks(works: Work[], q: string): Work[] {
  const s = q.trim().toLowerCase();
  if (!s) return works;
  return works.filter((w) => {
    const hay: string[] = [w.summary, w.id, ...repoNames(w)];
    for (const t of w.tickets || []) hay.push(t.key, t.title || '', t.url || '');
    for (const p of allPRs(w)) hay.push('#' + p.number, p.repo || '', p.title || '', p.url);
    return hay.some((x) => (x || '').toLowerCase().includes(s));
  });
}

// A PR's repo: the last part of its repo field, else from its URL.
function prRepo(p: any): string {
  if (p.repo) return String(p.repo).split('/').pop() || '';
  const m = /^https?:\/\/[^/]+\/[^/]+\/([^/]+)/.exec(p.url || '');
  return m ? m[1] : '';
}
// The repos to name a work by: its own, or for a work that never edited
// code, its linked PRs' repos, each once.
function repoNames(w: Work): string[] {
  if ((w.repos || []).length) return w.repos.map((r: any) => r.name);
  const out: string[] = [];
  for (const p of w.linked_prs || []) { const n = prRepo(p); if (n && !out.includes(n)) out.push(n); }
  return out;
}
function repoLine(w: Work) {
  const r = repoNames(w);
  return r.length ? r[0] + (r.length > 1 ? ` +${r.length - 1}` : '') : '';
}
function secondLine(w: Work, branches = true) {
  if (w.node) return 'on ' + w.node;
  const t = (w.tickets || [])[0];
  if (t) return t.key + (t.title ? ' · ' + t.title : '');
  const b = (w.repos || [])[0]?.branch;
  if (b && branches) return b;
  if ((w.linked_prs || []).length) return w.linked_prs.slice(0, 3).map((p: any) => '#' + p.number).join(' · ');
  return w.status_detail || '';
}
function secondIcon(w: Work) {
  if (w.node) return '▣';
  if ((w.tickets || []).length) return '▭';
  if (!(w.repos || []).length && (w.linked_prs || []).length) return '⇡';
  return '⑂';
}

// Claude's model id as a name: "claude-opus-5-5" is "Opus 5.5".
function modelName(m?: string) {
  if (!m) return 'Model';
  let parts = m.replace(/\[.*$/, '').split('-');
  if (parts[0] === 'claude') parts = parts.slice(1);
  if (/^\d{8}$/.test(parts[parts.length - 1] || '')) parts.pop();
  const fam = parts[0] || m;
  const ver = parts.slice(1).filter((p) => /^\d+$/.test(p)).join('.');
  return fam[0].toUpperCase() + fam.slice(1) + (ver ? ' ' + ver : '');
}
const ALIASES: [string, string][] = [['fable', 'Fable'], ['opus', 'Opus'], ['sonnet', 'Sonnet'], ['haiku', 'Haiku'], ['default', 'Default']];
// What the model chip offers: Claude Code's aliases, then the models the
// user's Claude settings name, then the model the agent is on now, each once.
function modelChoices(current: string | undefined, settings: { model?: string; available?: string[] } | null): [string, string][] {
  const out = ALIASES.slice();
  const add = (id?: string) => {
    const t = (id || '').trim();
    if (!t || out.some(([a]) => a === t)) return;
    out.push([t, modelName(t)]);
  };
  add(settings?.model);
  for (const m of settings?.available || []) add(m);
  add(current);
  return out;
}
function isCurrentModel(id: string, current?: string) {
  if (!current) return false;
  if (id === current) return true;
  return ALIASES.some(([a]) => a === id) && modelName(current).toLowerCase().startsWith(id);
}
const MODES: [string, string, string][] = [['default', 'Default', '✋'], ['accept-edits', 'Accept edits', '»'], ['plan', 'Plan', 'Ⅱ'], ['auto', 'Auto', 'ϟ']];
const modeLabel = (m?: string) => (MODES.find(([k]) => k === m)?.[1] || (m === 'bypass' ? 'Bypass' : 'Mode'));
const modeSymbol = (m?: string) => (MODES.find(([k]) => k === m)?.[2] || (m === 'bypass' ? 'ϟ' : '✋'));

// ---- build boxes and tool calls --------------------------------------------

// A command Lasagna sent to a work's build box reads
// `lasagna box exec --work <id> -- '<command>'`: the command inside it, or
// undefined for one that ran here.
const BOX_PREFIX = 'lasagna box exec ';
function boxInner(command: string): string | undefined {
  if (!command.startsWith(BOX_PREFIX)) return undefined;
  const i = command.indexOf(' -- ');
  if (i < 0) return undefined;
  return unquote(command.slice(i + 4).trim());
}
// Undoes the guard's single quoting: 'a'\''b' is a'b.
function unquote(s: string) {
  if (s.length < 2 || s[0] !== "'" || s[s.length - 1] !== "'") return s;
  const parts = s.slice(1, -1).split("'\\''");
  if (parts.some((p) => p.includes("'"))) return s;
  return parts.join("'");
}
// The build box a call ran on: the daemon's mark, or a command that still
// reads `lasagna box exec` (an older daemon).
function ranOn(c: ChatCall, workBox?: string): string | undefined {
  if (c.box) return c.box;
  if (c.tool === 'Bash' && boxInner(c.summary || '') !== undefined) return workBox || 'build box';
  return undefined;
}
// "mcp__brigade__run" reads "brigade run".
function prettyTool(t: string) {
  if (!t || !t.startsWith('mcp__')) return t;
  return t.slice(5).split('__').join(' ').replace(/_/g, ' ');
}
// The CLI a helper's harness names.
function harnessName(n?: string) {
  if (!n) return undefined;
  return ({ codex: 'Codex', agy: 'Antigravity', claude: 'Claude Code' } as Record<string, string>)[n] || n;
}
const boxTitle = (b: any) => (b ? b.name || b.id : '');

// ---- sign in -------------------------------------------------------------

function Login({ onDone }: { onDone: () => void }) {
  const [token, setToken] = useState('');
  const [err, setErr] = useState(({
    expired: 'That sign-in link was used or has expired. Run `lasagna web` for the current link, or paste the token.',
    bad: "That link's token isn't this daemon's. Run `lasagna web` for the current link.",
  } as Record<string, string>)[new URLSearchParams(location.search).get('login') || ''] || '');
  const submit = async (e: Event) => {
    e.preventDefault();
    setErr('');
    try {
      const r = await fetch('/session', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ token: token.trim() }) });
      // Keep the work a link named, so it opens once signed in.
      if (r.ok) { history.replaceState(null, '', keepDestination(location.search, location.hash)); onDone(); }
      else setErr(r.status === 401 ? 'That token is not right.' : `Couldn't sign in (${r.status}).`);
    } catch {
      setErr("Couldn't reach Lasagna. Check this device can reach the machine, then try again.");
    }
  };
  return (
    <div class="login">
      <form onSubmit={submit} class="surface" style="padding:24px">
        <h1 style="margin:0;font-size:20px;display:flex;align-items:center;gap:8px"><Mark /> Lasagna</h1>
        <p class="muted" style="margin:0">Open the link from <code>lasagna web</code>, or paste the token from <code>~/.lasagna/token</code>.</p>
        <label for="token" class="sr">Token</label>
        <input id="token" class="field" type="password" autocomplete="current-password" placeholder="Token" value={token} onInput={(e: any) => setToken(e.target.value)} autoFocus />
        {err && <div class="c-danger small" role="alert">{err}</div>}
        <button class="btn primary" type="submit" disabled={!token.trim()}>Sign in</button>
      </form>
    </div>
  );
}

// ---- live state ----------------------------------------------------------

type NativeTurn = { session: string; working: boolean };
type QueueReceipt = { id: string; session: string; text: string };
type Thread = { outbox?: QueueReceipt[]; items: Item[]; cursor: string; loaded: boolean; error?: string; session?: string; nativeTurn?: NativeTurn };

// The works, each work's chat and dialog, kept live from /events?chat=1.
function useLive(enabled: boolean) {
  const [works, setWorks] = useState<Work[]>([]);
  const [live, setLive] = useState(false);
  const [chats, setChats] = useState<Record<string, Thread>>({});
  const [prompts, setPrompts] = useState<Record<string, any>>({});
  const [activity, setActivity] = useState<Record<string, number>>({});
  // What each work's build box is doing for it now, from "box" events.
  const [boxes, setBoxes] = useState<Record<string, any>>({});
  // Bumped on a "nodes" event: the machines changed.
  const [nodesTick, setNodesTick] = useState(0);
  // Bumped on an "update" event: what GET /updates says changed.
  const [updateTick, setUpdateTick] = useState(0);
  // The workflows' list, from "workflows" events (null until one comes).
  const [wfList, setWfList] = useState<any>(null);
  // The teammates' list as the last "teammates" event gave it.
  const [tmEvent, setTmEvent] = useState<any>(null);
  // Each work's pairing, from "pair" events and GET /works/{id}/pair.
  const [pairs, setPairs] = useState<Record<string, Pairing>>({});
  // Set once the stream has been live; reconnects counts the times it came
  // back after that, so what was missed loads again.
  const [everLive, setEverLive] = useState(false);
  const [reconnects, setReconnects] = useState(0);
  const chatGeneration = useRef(0);
  // A replacement can reuse every item ID and cursor in the old file.
  // Invalidate only requests for the affected work and session.
  const chatResets = useRef(new Map<string, number>());
  const retryNow = useRef<() => void>(() => {});
  useEffect(() => {
    if (!enabled) return;
    let ws: WebSocket | null = null; let stop = false; let delay = 500; let timer: any; let opened = false;
    const touch = (id: string) => setActivity((a) => ({ ...a, [id]: Date.now() / 1000 }));
    const connect = () => {
      ws = new WebSocket(wsURL('/events?chat=1'));
      ws.onopen = () => {
        setLive(true); setEverLive(true); delay = 500; Look.load(); Use.load();
        if (opened) {
          // Chats and pairings missed events while away: each loads again
          // when opened.
          chatGeneration.current++;
          chatResets.current.clear();
          setChats({});
          setPairs({});
          setReconnects((n) => n + 1);
        }
        opened = true;
      };
      ws.onmessage = (m) => {
        let ev: any;
        try { ev = JSON.parse(m.data); } catch { return; }
        if (ev.type === 'appearance') { Look.onEvent(ev.appearance); return; }
        if (ev.type === 'use') { Use.onEvent(ev.use); return; }
        if (ev.type === 'voice') { onVoiceEvent(ev.voice); return; }
        if (ev.type === 'chat') {
          if (ev.items?.length) touch(ev.id);
          if (ev.native_reset?.session) {
            const key = JSON.stringify([ev.id, ev.native_reset.session]);
            chatResets.current.set(key, (chatResets.current.get(key) ?? 0) + 1);
          }
          setChats((c) => {
            const t = c[ev.id];
            if (!t) return c;
            if (ev.native_reset) {
              if (!t.session || ev.native_reset.session !== t.session) return c;
              const cursor = belongsToNativeChat(ev.native_reset.cursor, t.session) ? ev.native_reset.cursor : '';
              const nativeTurn = ev.native_turn?.session === t.session ? ev.native_turn : undefined;
              const items = mergeChatItems([], ev.items || [], t.session);
              return { ...c, [ev.id]: { ...t, items, cursor, nativeTurn, loaded: true, error: undefined } };
            }
            const nativeTurn = t.session && ev.native_turn?.session === t.session ? ev.native_turn : t.nativeTurn;
            const items = mergeChatItems(t.items, ev.items || [], t.session);
            if (items === t.items && nativeTurn === t.nativeTurn) return c;
            return { ...c, [ev.id]: { ...t, items, nativeTurn } };
          });
          return;
        }
        if (ev.type === 'prompt') {
          touch(ev.id);
          setPrompts((p) => ({ ...p, [ev.id]: ev.prompt && ev.prompt.kind ? ev.prompt : null }));
          return;
        }
        if (ev.type === 'box') {
          const a = ev.box_activity;
          setBoxes((b) => {
            const next = { ...b };
            if (a && (a.running > 0 || a.waking)) next[ev.id] = a; else delete next[ev.id];
            return next;
          });
          return;
        }
        if (ev.type === 'nodes') { setNodesTick((n) => n + 1); return; }
        if (ev.type === 'update') { setUpdateTick((n) => n + 1); return; }
        if (ev.type === 'workflows') { setWfList(ev.workflows); return; }
        if (ev.type === 'teammates') { setTmEvent(ev.teammates); return; }
        if (ev.type === 'areas' || ev.type === 'snapshot') setAreas(ev.areas);
        if (ev.type === 'areas') return;
        if (ev.type === 'pair') { if (ev.id && ev.pair) setPairs((p) => ({ ...p, [ev.id]: ev.pair })); return; }
        // A delivery's cards come again as chat items; the delivery itself
        // needs nothing more here.
        if (ev.type === 'delivery') return;
        if (ev.type === 'notify') { const n = ev.notice || {}; showToast((n.title || 'Workflow') + (n.body ? ': ' + n.body : '')); return; }
        if (ev.type === 'workflow') return;
        if (ev.type === 'status') touch(ev.id);
        if (ev.type === 'updated' && ev.work) touch(ev.work.id);
        if (ev.type === 'removed') setBoxes((b) => { const next = { ...b }; delete next[ev.id]; return next; });
        setWorks((cur) => {
          switch (ev.type) {
            // A completed work's record is never listed, nor added back.
            case 'snapshot': return (ev.works || []).filter((w: any) => w.status !== 'completed');
            case 'created': case 'updated': {
              if (ev.work.status === 'completed') return cur.filter((w) => w.id !== ev.work.id);
              const i = cur.findIndex((w) => w.id === ev.work.id);
              if (i < 0) return [...cur, ev.work];
              const next = cur.slice(); next[i] = ev.work; return next;
            }
            case 'removed': return cur.filter((w) => w.id !== ev.id);
            case 'status': return cur.map((w) => (w.id === ev.id ? { ...w, status: ev.status, status_detail: ev.detail } : w));
          }
          return cur;
        });
      };
      ws.onclose = () => {
        setLive(false);
        if (stop) return;
        api('/web/me').catch(() => {});
        timer = setTimeout(connect, delay);
        delay = Math.min(delay * 2, 10000);
      };
    };
    retryNow.current = () => {
      if (ws && ws.readyState <= 1) return;
      clearTimeout(timer); delay = 500; connect();
    };
    connect();
    return () => { stop = true; clearTimeout(timer); ws?.close(); };
  }, [enabled]);

  const loadChat = useCallback(async (id: string, session?: string) => {
    const generation = chatGeneration.current;
    const key = JSON.stringify([id, session]);
    const reset = chatResets.current.get(key);
    if (session !== undefined) {
      // Start collecting live items before requesting the initial page.
      setChats((c) => {
        // Only items heard while it loads are kept: the ones held before
        // (older pages, or from before a reconnect) would land after the
        // newest ones once the page is merged under them.
        const current = c[id];
        const thread = current?.session === session ? { ...current, items: [], cursor: '' } : { items: [], cursor: '', session };
        return { ...c, [id]: { ...thread, loaded: !session, error: undefined } };
      });
      if (!session) return;
    }
    try {
      const page = await api(wpath(id) + '/chat?limit=200');
      setChats((c) => {
        if (chatGeneration.current !== generation || (session !== undefined && c[id]?.session !== session)) return c;
        if (chatResets.current.get(key) !== reset) return { ...c, [id]: { ...c[id], outbox: page.outbox } };
        let items: Item[] = page.items || [];
        let cursor = page.cursor || '';
        if (session !== undefined) {
          items = mergeChatItems(mergeChatItems([], items, session), c[id].items, session);
          if (!belongsToNativeChat(cursor, session)) cursor = '';
        }
        const nativeTurn = session ? c[id].nativeTurn || (page.native_turn?.session === session ? page.native_turn : undefined) : undefined;
        return { ...c, [id]: { items, cursor, loaded: true, session, nativeTurn, outbox: page.outbox } };
      });
    } catch (e: any) {
      setChats((c) => {
        if (chatGeneration.current !== generation || (session !== undefined && c[id]?.session !== session)) return c;
        if (chatResets.current.get(key) !== reset) return c;
        const thread = session === undefined ? { items: [], cursor: '', session } : c[id];
        return { ...c, [id]: { ...thread, loaded: true, error: e.message } };
      });
    }
  }, []);
  const loadOlder = useCallback(async (id: string, cursor: string, session?: string) => {
    const generation = chatGeneration.current;
    const key = JSON.stringify([id, session]);
    const reset = chatResets.current.get(key);
    try {
      const page = await api(wpath(id) + '/chat?limit=200&after=' + enc(cursor));
      setChats((c) => {
        const t = c[id];
        if (chatGeneration.current !== generation || chatResets.current.get(key) !== reset || !t || t.session !== session || t.cursor !== cursor) return c;
        const items = mergeChatItems(t.items, page.items || [], session, true);
        const next = session === undefined || belongsToNativeChat(page.cursor, session) ? page.cursor || '' : '';
        return { ...c, [id]: { ...t, items, cursor: next } };
      });
    } catch (e) { fail(e); }
  }, []);
  const loadPrompt = useCallback(async (id: string) => {
    try { const p = await api(wpath(id) + '/prompt'); setPrompts((x) => ({ ...x, [id]: p && p.kind ? p : null })); } catch { /* an older daemon */ }
  }, []);
  const loadPair = useCallback(async (id: string) => {
    try { const p = await api(wpath(id) + '/pair'); setPairs((x) => ({ ...x, [id]: p })); } catch { /* an older daemon, or a joined machine's work */ }
  }, []);
  const setPair = useCallback((id: string, p: Pairing | null | undefined) => { if (p) setPairs((x) => ({ ...x, [id]: p })); }, []);
  // Puts items the daemon answered with into a loaded chat, as events do.
  const mergeChat = useCallback((id: string, add: Item[]) => {
    setChats((c) => {
      const t = c[id]; if (!t) return c;
      const items = mergeChatItems(t.items, add);
      return { ...c, [id]: { ...t, items } };
    });
  }, []);
  const retry = useCallback(() => retryNow.current(), []);
  // The upload response and the work update can arrive in either order.
  const noteAttachment = useCallback((id: string, attachment: WorkAttachment) => {
    setWorks(current => current.map(work => work.id === id && !work.attachments?.some((item: WorkAttachment) => item.n === attachment.n)
      ? { ...work, attachments: [...(work.attachments || []), attachment] } : work));
  }, []);
  return { works, live, everLive, reconnects, retry, chats, prompts, activity, boxes, nodesTick, updateTick, wfList, setWfList, tmEvent, loadChat, loadOlder, loadPrompt, pairs, loadPair, setPair, mergeChat, noteAttachment };
}

// "Lasagna vX is out", while the daemon knows of a newer version that
// wasn't skipped. The update itself runs from the Mac app or the CLI;
// dismissing hides it in this browser until the next version.
function UpdateNotice({ live, tick }: { live: boolean; tick: number }) {
  const [v, setV] = useState('');
  const [gone, setGone] = useState(() => ls.get('updateDismissed'));
  useEffect(() => {
    if (!live) return;
    api('/updates').then((st: any) => setV(st && st.notice ? st.latest : '')).catch(() => setV(''));
  }, [live, tick]);
  if (!v || v === gone) return null;
  const dismiss = () => { setGone(v); ls.set('updateDismissed', v); };
  return (
    <div class="update-note" role="status">
      <span class="grow">Lasagna {v} is out: update from the Mac app or run <code>lasagna update</code></span>
      <button class="x" aria-label="Dismiss" title="Dismiss" onClick={dismiss}>×</button>
    </div>
  );
}

// ---- the sidebar ---------------------------------------------------------

function Status({ w, age }: { w: Work; age: string }) {
  if (w.offline) return <span class="st c-faint">○ Offline</span>;
  const activity = activityLabel(w);
  if (activity) return <span class={'st' + (activity === 'Quiet' ? ' faint' : '')}>{activity}</span>;
  if (w.status === 'needs_input' && w.status_detail === 'plan ready' && !(w.approvals || []).length) return <span class="st c-warning">☰ Plan ready</span>;
  if (waits(w) && (w.approvals || []).length) return <ApproveBadge n={w.approvals.length} />;
  if (waits(w)) {
    const perm = (w.approvals || []).length > 0 || (w.status_detail || '').startsWith('asks permission');
    return <span class="st c-warning">{perm ? '⛉ Approval' : '? Asked'}</span>;
  }
  if (working(w)) return <span class="st"><span class="spin" aria-label="working" /> <span class="faint">{age}</span></span>;
  if (w.error || w.status === 'ended') return <span class="st c-danger" title={w.error || 'The agent ended'}>! {w.status === 'ended' ? 'Ended' : 'Error'}</span>;
  if (w.status === 'idle') return <span class="st"><span class="faint">{age}</span> <span class="dot" aria-label="done" /></span>;
  const s = w.status || '';
  return <span class="st faint">{s ? s[0].toUpperCase() + s.slice(1).replace(/_/g, ' ') : ''}</span>;
}

function WorkRow({ w, sel, age, onPick, onMenu, dnd, cls }: any) {
  const first = repoNames(w)[0];
  const use = Use.useUse();
  const metadata = secondLine(w, use.show.branches);
  const agent = agentName(w.agent);
  return (
    <button class={'row-w' + (sel ? ' sel' : '') + (w.offline ? ' off' : '') + (cls || '')} onClick={onPick} aria-current={sel ? 'true' : undefined} {...dnd}
      title={w.offline ? `${w.node || 'That machine'} is offline` : undefined}
      onContextMenu={(e: any) => { e.preventDefault(); onMenu(e.clientX, e.clientY); }}>
      <div class="l1">
        {first ? <Fragment><Badge name={first} /><span class="repo">{repoLine(w)}</span></Fragment>
          : w.output ? <span class="faint">{'▭ ' + w.output.split('/').pop()}</span>
          : w.plain ? null
          : <span class="faint">{w.node || 'No repo yet'}</span>}
        <span class="grow" />
        {w.pair && <span class="pair-dot" title={'Pairing with ' + (w.pair.name || w.pair.login)} aria-label={'Pairing with ' + (w.pair.name || w.pair.login)}><PairFace p={w.pair} size={16} /></span>}
        {w.pinned && <span class="pin" title="Pinned" aria-label="Pinned"><PinIcon /></span>}
        <Status w={w} age={age} />
      </div>
      <div class="l2">{w.summary || w.id}</div>
      <div class={'l3' + (w.node ? ' node' : '')}>
        {metadata && <Fragment><span aria-hidden="true">{secondIcon(w)}</span><span class="row-meta">{metadata}</span></Fragment>}
        <span class="row-agent" title={agent}><span aria-hidden="true">{compactAgentName(w.agent)}</span><span class="sr">{agent}</span></span>
      </div>
    </button>
  );
}

function PinIcon() {
  return <svg width="10" height="10" viewBox="0 0 16 16" aria-hidden="true" style="transform:rotate(45deg)"><path fill="currentColor" d="M5 1h6l-1 5 3 3v1H9v5l-1 1-1-1v-5H3V9l3-3z" /></svg>;
}

// The room a machine has, as the Mac app's hint: "room for 3", colour by
// how close it is to full.
function roomHint(stats: any): { text: string; color: string; full: boolean } {
  if (!stats) return { text: '', color: 'var(--faint)', full: false };
  const r = stats.room;
  return {
    text: r <= 0 ? 'no room' : `room for ${r}`,
    color: r <= 0 ? 'var(--danger)' : r <= 2 ? 'var(--warning)' : 'var(--success)',
    full: r <= 0,
  };
}

const pageKinds = ['settings', 'machines', 'history', 'workflows', 'teammates'];
const macKeyboard = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

const navigationIcons = {
  history: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0 M8 12l3 4 5-8',
  workflows: 'M7 6a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0 M22 6a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0 M14.5 18a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0 M10 6h.1 M14 6h.1 M7 10h.1 M9 13h.1 M17 10h.1 M15 13h.1',
  machines: 'M3 3h18q1 0 1 1v12q0 1-1 1H3q-1 0-1-1V4q0-1 1-1 M12 17v4 M8 21h8',
  teammates: 'M12 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0 M1 20c0-8 14-8 14 0H1 M16 4a3.5 3.5 0 0 1 0 7 M17 14q6 1 6 6h-5',
  settings: 'M10 2h4l.6 2.6 2 .9 2.4-1.3 2.8 2.9-1.4 2.4.7 2 2 .6v3l-2.6.6-.9 1.8 1.1 2-2.8 2.3-2.4-1.5-1.6.5-.6 2.2H10l-.6-2.6-2-.9L5 20.8 2.2 18l1.4-2.5-.7-2-2-.6v-3l2.6-.6.9-1.8-1.1-2L6 3.2l2.4 1.5L10 4z M16 12a4 4 0 1 1-8 0 4 4 0 1 1 8 0',
};

function NavRow({ icon, label, active, onClick, title, children }: any) {
  return <button class="btn quiet" aria-current={active ? 'page' : undefined} onClick={onClick} title={title || label}>
    <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d={navigationIcons[icon as keyof typeof navigationIcons]} />
    </svg>
    <span>{label}</span>
    <span class="side-foot-count">{children}</span>
  </button>;
}

// The machines at the sidebar's foot: how many, with a dot coloured by the
// one with the least room, amber when a machine's login ran out.
function MachinesButton({ machines, nodes, onOpen, active }: any) {
  const count = Math.max(machines.length, nodes.length + 1);
  const stats = machines.map((m: any) => m.stats).filter(Boolean);
  const lowest = stats.length ? stats.reduce((a: any, b: any) => (b.room < a.room ? b : a)) : null;
  const warn = nodes.some((n: any) => n.connected && (n.logins || []).length > 0);
  const room = roomHint(lowest);
  const status = warn ? "a machine's login ran out" : room.text;
  return (
    <NavRow icon="machines" label="Machines" active={active} onClick={onOpen} title={status ? `Machines: ${status}` : 'Machines'}>
      <span class="dot" style={`background:${warn ? 'var(--warning)' : room.color}`} />
      {count}{status && <span class="sr">{status}</span>}
    </NavRow>
  );
}

function Sidebar({ page, works, sel, live, activity, nodes, machines, completed, wfOn, tmCount, onTeammates, onPick, onMenu, onNew, onHistory, onWorkflows, onMachines, onSettings, onCollapse, top }: any) {
  const [q, setQ] = useState('');
  // Ages read in minutes: every half minute is often enough.
  const now = useNow(true, 30000);
  const shown = useMemo(() => matchWorks(sidebarOrder(works), q), [works, q]);
  const row = (w: Work, dnd?: any, cls?: string) => (
    <WorkRow key={w.id} w={w} sel={w.id === sel} age={ago(activity[w.id] || w.created, { now })} dnd={dnd} cls={cls}
      onPick={() => onPick(w.id)} onMenu={(x: number, y: number) => onMenu(w, x, y)} />
  );
  return (
    <nav class="side" aria-label="Tasks">
      <div class="brand">
        <Mark /> Lasagna <span class={'conn' + (live ? ' on' : '')} title={live ? 'live' : 'reconnecting'} />
        <span class="grow" />
        {onCollapse && <button class="icon side-toggle" onClick={onCollapse} title="Hide sidebar" aria-label="Hide sidebar">◧</button>}
      </div>
      {top}
      <div class="search">
        <label><span aria-hidden="true">⌕</span><span class="sr">Search</span>
          <input value={q} placeholder="Search" onInput={(e: any) => setQ(e.target.value)} /></label>
        <button class="icon" onClick={() => openAreaEditor({})} title="New area" aria-label="New area">
          <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><rect x="2" y="6" width="12" height="8" rx="2" /><path d="M4 3.5h8M8 8v4M6 10h4" /></svg>
        </button>
        <button class="btn primary new-btn" onClick={onNew} title="New task"><span>＋ New</span><span class="long">＋ New task</span></button>
      </div>
      <div class="rows">
        {works.length === 0 && (live ? <div class="empty"><b>No tasks yet</b>Start one with ＋ New.</div>
          : <div class="empty"><span class="spin" /></div>)}
        {works.length > 0 && shown.length === 0 && <div class="empty"><b>No matches</b>Nothing matches “{q}”.</div>}
        {q.trim() ? shown.map((w: Work) => row(w)) : (
          // Pinned works on top, then Unsorted and the areas.
          <Fragment>
            {shown.filter((w: Work) => w.pinned).map((w: Work) => row(w))}
            <AreaList works={shown.filter((w: Work) => !w.pinned)} waiting={(w: Work) => waits(w) && !w.offline} row={row} />
          </Fragment>
        )}
      </div>
      <div class="side-foot">
        <NavRow icon="history" label="Completed" active={page === 'history'} onClick={onHistory}>{completed}</NavRow>
        <NavRow icon="workflows" label="Workflows" active={page === 'workflows'} onClick={onWorkflows}>{wfOn ? wfOn + ' on' : null}</NavRow>
        <MachinesButton active={page === 'machines'} machines={machines} nodes={nodes} onOpen={onMachines} />
        <NavRow icon="teammates" label="Review profiles" active={page === 'teammates'} onClick={onTeammates}>{tmCount || null}</NavRow>
        <NavRow icon="settings" label="Settings" active={page === 'settings'} onClick={onSettings}>
          <span class="shortcut" aria-hidden="true">{macKeyboard ? '⌘,' : 'Ctrl+,'}</span>
        </NavRow>
      </div>
    </nav>
  );
}

// A context menu at a point, kept on screen: measured once drawn and moved
// in from the edges, scrolling when it is taller than the screen. An item
// with heading is a section's title.
function Menu({ x, y, items, onClose }: { x: number; y: number; items: any[]; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ left: x, top: y });
  usePopover(ref, true, onClose);
  useEffect(() => {
    const el = ref.current;
    if (el) {
      const r = el.getBoundingClientRect();
      const vw = document.documentElement.clientWidth, vh = window.visualViewport?.height || window.innerHeight;
      setPos({ left: Math.max(8, Math.min(x, vw - r.width - 8)), top: Math.max(8, Math.min(y, vh - r.height - 8)) });
    }
  }, []);
  return (
    <div class="menu" ref={ref} style={`left:${pos.left}px;top:${pos.top}px`} role="menu">
      {items.map((it, i) => it === '-' ? <hr key={i} /> : it.heading ? <div key={i} class="pop-h">{it.label}</div> : (
        <button key={i} role="menuitem" class={it.danger ? 'danger' : ''} disabled={it.disabled} title={it.title} onClick={() => { onClose(); it.run(); }}>{it.label}</button>
      ))}
    </div>
  );
}

// ---- the chat ------------------------------------------------------------

// Under a chat item the daemon cut short.
const CUT_SHORT = 'Cut short here; the terminal has the rest.';

// The files each turn edited, by the id of the turn's last item: where its
// changes card goes. A turn runs from one thing the user said to the next.
function turnChanges(items: Item[]): Record<string, { path: string; added: number; removed: number }[]> {
  const out: Record<string, any[]> = {};
  let files: any[] = []; let last = '';
  const close = () => { if (last && files.length) out[last] = files; files = []; };
  const add = (c: ChatCall) => {
    if (c.path && c.ok) {
      const f = files.find((x) => x.path === c.path);
      if (f) { f.added += c.added || 0; f.removed += c.removed || 0; } else files.push({ path: c.path, added: c.added || 0, removed: c.removed || 0 });
    }
    for (const s of c.agent?.calls || []) add(s);
  };
  for (const it of items) {
    if (it.kind === 'user') close();
    for (const c of it.calls || []) add(c);
    last = it.id;
  }
  close();
  return out;
}

// The box a command ran on: a server icon and its name in a teal pill, so
// a command that ran on a build box can't be mistaken for one that ran here.
function OnBoxBadge({ name }: { name?: string }) {
  return <span class="pill-box" title={'Ran on build box ' + (name || '')}><span aria-hidden="true">▤</span>{name || 'build box'}</span>;
}
// A heavy command that ran on this Mac although the work builds on a box.
function OnThisMacBadge({ reason }: { reason: string }) {
  return <span class="pill-here" title={'Ran on this Mac, not the build box: ' + reason}><span aria-hidden="true">▭</span>on this Mac</span>;
}
function LineCounts({ added, removed }: { added: number; removed: number }) {
  return <span class="counts"><span class="plus">+{added}</span> <span class="minus">−{removed}</span></span>;
}

// What the shown work's build box is: its name, and what it does now.
type BoxCtx = { name?: string; act?: any; work?: string; loopback?: boolean };

// One tool call on a line: its mark, tool and main input, where it ran,
// and an edit's line counts.
function CallLine({ c, now, bx }: { c: ChatCall; now: number; bx: BoxCtx }) {
  const unknown = exitStatusUnavailable(c);
  const mk = c.running ? '◌' : c.ok ? '✓' : unknown ? '–' : '✕';
  const box = ranOn(c, bx.name);
  const inner = c.tool === 'Bash' ? boxInner(c.summary || '') : undefined;
  return (
    <div>
      <div class="call">
        <span class={'mk ' + (c.running || unknown ? 'faint' : c.ok ? 'c-success' : 'c-danger')} role="img"
          aria-label={c.running ? 'Running' : c.ok ? 'Succeeded' : unknown ? 'Outcome unknown' : 'Failed'}>{mk}</span>
        <span class="tool">{prettyTool(c.tool)}</span>
        {c.background && <span class="faint nowrap">Background</span>}
        <span class="sum" title={inner ?? c.summary}>{inner ?? c.summary}</span>
        {box ? <OnBoxBadge name={box} /> : c.local ? <OnThisMacBadge reason={c.local} /> : null}
        {(c.added || 0) + (c.removed || 0) > 0 && <LineCounts added={c.added || 0} removed={c.removed || 0} />}
        {c.running && c.at && <span class="faint">{took(since(c.at, now))}</span>}
        {(inner ?? c.summary) && <CopyButton text={inner ?? c.summary} label={c.tool === 'Bash' ? 'Copy command' : 'Copy input'} />}
      </div>
      {(c.detail || c.path || c.links?.length || c.artifacts?.length || c.background || c.exit_code != null) && <details class="call-details">
        <summary aria-label={prettyTool(c.tool) + ' details'}>Details</summary>
        <CallDetails c={c} bx={bx} />
      </details>}
    </div>
  );
}

const exitStatusUnavailable = (c: ChatCall) =>
  c.background === true && !c.running && !c.ok && c.exit_code == null && c.summary === 'Exit status unavailable';

function CallDetails({ c, bx }: { c: ChatCall; bx: BoxCtx }) {
  const links = [...new Set<string>(c.links || [])].filter(url => /^https?:\/\//i.test(url) && safeHref(url));
  return <Fragment>
    {(c.background || c.exit_code != null) && <div class="row small muted">
      {c.background && <span>Background task</span>}
      {c.exit_code != null ? <span>Exit code {c.exit_code}</span> :
        exitStatusUnavailable(c) && <span>Exit status unavailable</span>}
    </div>}
    {c.path && <div class="call-path mono">{c.path}</div>}
    {c.detail && <pre class="call-detail-text"><LocalLinks text={c.detail} loopback={bx.loopback} /></pre>}
    {links.length > 0 && <ul class="call-links">{links.map(url =>
      <li key={url}>{bx.loopback === false && isLoopbackURL(url) ? <span title={remoteLoopbackHint}>{url}</span> :
        <a href={url} target="_blank" rel="noopener noreferrer">{url}</a>}</li>)}</ul>}
    <ChatArtifacts work={bx.work} artifacts={c.artifacts} />
  </Fragment>;
}

// A small copy button that says "Copied" for a moment after a click.
function CopyButton({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false);
  return (
    <button type="button" class={'copy' + (done ? ' done' : '')} title={label} aria-label={done ? 'Copied' : label}
      onClick={async (e: any) => { e.stopPropagation(); if (await copyText(text, true)) setDone(true); setTimeout(() => setDone(false), 1400); }}>
      {done ? '✓ Copied' : 'Copy'}
    </button>
  );
}

// What a group's calls did, in a few words: "Ran 3 shell commands, edited
// 2 files", kinds in the order first used. The Mac app's ToolGroup.summary.
function toolSummary(calls: ChatCall[]): string {
  const order: string[] = []; const counts: Record<string, number> = {}; const files: Record<string, Set<string>> = {};
  for (const c of calls) {
    let k: string;
    if (c.helper) k = 'helper';
    else if (c.agent) k = 'agent';
    else {
      const t = c.tool;
      if (t === 'TodoWrite') continue;
      k = t === 'Bash' || t === 'BashOutput' ? 'shell' : ['Edit', 'MultiEdit', 'Write', 'NotebookEdit'].includes(t) ? 'edit'
        : t === 'Read' ? 'read' : t === 'Grep' || t === 'Glob' ? 'search' : t === 'WebFetch' || t === 'WebSearch' ? 'web' : 'other';
    }
    if (!(k in counts)) order.push(k);
    counts[k] = (counts[k] || 0) + 1;
    if (c.path) (files[k] = files[k] || new Set()).add(c.path);
  }
  const parts = order.map((k) => {
    const x = counts[k]; const f = files[k]?.size || x;
    switch (k) {
      case 'shell': return 'ran ' + plural(x, 'shell command', 'shell commands');
      case 'edit': return 'edited ' + plural(f, 'file', 'files');
      case 'read': return 'read ' + plural(f, 'file', 'files');
      case 'search': return plural(x, 'search', 'searches');
      case 'web': return plural(x, 'web lookup', 'web lookups');
      case 'agent': return 'ran ' + plural(x, 'subagent', 'subagents');
      case 'helper': return 'asked ' + plural(x, 'helper', 'helpers');
    }
    return 'used ' + plural(x, 'other tool', 'other tools');
  });
  const line = parts.join(', ');
  return line.charAt(0).toUpperCase() + line.slice(1);
}

// A call still running: "Running Bash: gh pr checks · 6m 32s". On a build
// box it says so first ("Running on <box> · Bash: ./gradlew test"), or
// "Waking <box>…" while the box starts for it.
function RunningCallRow({ c, now, bx }: { c: ChatCall; now: number; bx: BoxCtx }) {
  const box = ranOn(c, bx.name);
  const command = (c.tool === 'Bash' ? boxInner(c.summary || '') : undefined) ?? c.summary;
  let body;
  if (c.helper) {
    const cli = harnessName(c.helper.harness);
    body = <Fragment><span class="lead">Asking {c.helper.name}</span>{cli && <span class="muted">in {cli}</span>}</Fragment>;
  } else if (c.agent) {
    body = <Fragment><span class="lead">Running subagent</span><span class="sum">{c.agent.name || c.agent.type || c.summary}</span></Fragment>;
  } else if (box && bx.act?.waking) {
    body = <Fragment><span class="lead c-box" style="font-weight:500">▤ Waking {box}…</span><span class="sum">{command}</span></Fragment>;
  } else if (box) {
    body = <Fragment><span class="lead">Running on</span><OnBoxBadge name={box} /><span class="faint">·</span>
      <span class="lead">{prettyTool(c.tool)}:</span><span class="sum">{command}</span></Fragment>;
  } else {
    body = <Fragment><span class="lead">Running {prettyTool(c.tool)}{c.summary ? ':' : ''}</span><span class="sum">{c.summary}</span>
      {c.background && <span class="faint nowrap">· Background</span>}
      {c.local && <OnThisMacBadge reason={c.local} />}</Fragment>;
  }
  return (
    <span class="running">
      <span class="spin" />{body}
      {c.at && <Fragment><span class="faint">·</span><span class="muted" style="flex:none">{took(since(c.at, now))}</span></Fragment>}
    </span>
  );
}

const agentRunning = (c: ChatCall) => (c.agent?.running ?? !!c.running);
const subagentOutcome = (c: ChatCall) => c.agent?.description === 'Interrupted' ? 'Interrupted' : c.ok ? 'Done' : 'Failed';

// A subagent's run under the call that started it: its type and task, how
// long it ran, and its own calls on a hairline. A running one is open.
function SubagentGroup({ c, now, bx, startOpen }: { c: ChatCall; now: number; bx: BoxCtx; startOpen?: boolean }) {
  const a = c.agent!;
  const running = agentRunning(c);
  const [open, setOpen] = useState(startOpen ?? running);
  const n = (a.calls || []).length + (a.more || 0);
  const duration = a.took_ms || 0;
  return (
    <div class="agent">
      <button class="ah" onClick={() => setOpen(!open)} aria-expanded={open}>
        {running ? <span class="spin" /> : <span class="c-node" aria-hidden="true">⚇</span>}
        <b class="ell">{a.name || a.type || prettyTool(c.tool)}</b>
        <span class="muted grow ell">{a.description || c.summary}</span>
        <span class={(!running && !c.ok ? 'c-danger' : 'muted') + ' nowrap'}>{running ? 'Running' : subagentOutcome(c)}</span>
        <span class={'chev' + (open ? ' open' : '')}>›</span>
      </button>
      {open && <div class="calls sub">
        {(c.summary || a.description) && <div class="call-path small">{c.summary || a.description}</div>}
        {(a.model || duration > 0 || n > 0 || (running && c.at)) && <div class="row small muted">
          {a.model && <span>{a.model}</span>}
          {running && c.at ? <span>{took(since(c.at, now))}</span> : duration > 0 && <span>{took(duration)}</span>}
          {n > 0 && <span>{plural(n, 'call', 'calls')}</span>}
        </div>}
        <CallDetails c={c} bx={bx} />
        {!!a.more && <div class="faint small">{a.more} earlier {a.more === 1 ? 'call' : 'calls'}</div>}
        {(a.calls || []).map((s, i) => <CallLine key={s.id || i} c={s} now={now} bx={bx} />)}
        {(a.calls || []).length === 0 && <div class="faint small">{running ? 'Starting…' : 'No tool calls'}</div>}
      </div>}
    </div>
  );
}

// A brigade run: the helper, the CLI it ran in, its task and time, and
// once it ended, its reply.
function HelperRunGroup({ c, now }: { c: ChatCall; now: number }) {
  const hp = c.helper!;
  const [open, setOpen] = useState(!!hp.running || !!hp.reply);
  const cli = harnessName(hp.harness);
  return (
    <div class="agent helper">
      <button class="ah" onClick={() => setOpen(!open)} aria-expanded={open}>
        {hp.running ? <span class="spin" /> : <span class={hp.status === 'done' ? 'c-primary' : 'c-warning'} aria-hidden="true">{hp.status === 'done' ? '✦' : '⚠'}</span>}
        <b>{hp.name}</b>
        {cli && <span class="pill-cli">{cli}</span>}
        <span class="muted grow ell">{hp.task || c.summary}</span>
        <span class="faint nowrap">· {hp.running ? (c.at ? took(since(c.at, now)) : '') : hp.status && hp.status !== 'done' ? hp.status : took(hp.took_ms || 0)}</span>
        <span class={'chev' + (open ? ' open' : '')}>›</span>
      </button>
      {open && <div class="calls sub helper-reply">
        {hp.reply ? <div style="white-space:pre-wrap;font-size:13px;color:var(--text2)">{hp.reply}</div>
          : <div class="faint small">{hp.running ? `Working on it in ${cli || 'its CLI'}…` : 'No reply'}</div>}
      </div>}
    </div>
  );
}

// A group of tool calls. A finished one is closed to "Worked for 12s · Ran
// 3 shell commands", with where its commands ran, and opens to a line per
// call. While a call runs the group stays open, its line naming the call
// with a ticking timer; running subagents and helper runs show their own
// work even when closed.
function ToolGroup({ it, now, bx, native }: { it: Item; now: number; bx: BoxCtx; native: boolean }) {
  // null until the user opens or closes it: open while a call runs.
  const [picked, setOpen] = useState<boolean | null>(null);
  const calls: ChatCall[] = it.calls || [];
  const live = [...calls].reverse().find((c) => c.running);
  const open = picked ?? !!live;
  const what = live ? '' : toolSummary(calls);
  const hasDuration = !native || it.took_ms > 0;
  const duration = native && it.took_ms < 1000 ? '<1s' : took(it.took_ms);
  const interrupted = native && calls.some(c => c.agent && subagentOutcome(c) === 'Interrupted');
  const failed = native && calls.some((c) => !c.ok && !exitStatusUnavailable(c) && (!c.agent || subagentOutcome(c) !== 'Interrupted'));
  const unknown = native && calls.some(exitStatusUnavailable);
  const local = calls.find((c) => c.local)?.local;
  const liveAgents = calls.filter((c) => c.agent && agentRunning(c));
  const helpers = calls.filter((c) => c.helper);
  const boxes = calls.map((c) => ranOn(c, bx.name)).filter(Boolean) as string[];
  return (
    <div class="tools">
      <button class="th" onClick={() => setOpen(!open)} aria-expanded={open}>
        {live ? (
          <Fragment><RunningCallRow c={live} now={now} bx={bx} />{calls.length > 1 && <span class="faint nowrap">· {calls.length} steps</span>}</Fragment>
        ) : (
          <Fragment>
            {failed && <span class="c-danger nowrap">Failed</span>}
            {interrupted && <Fragment>{failed && <span class="faint">·</span>}<span class="c-warning nowrap">Interrupted</span></Fragment>}
            {unknown && <Fragment>{(failed || interrupted) && <span class="faint">·</span>}<span>Exit status unavailable</span></Fragment>}
            {hasDuration && <Fragment>{(failed || interrupted || unknown) && <span class="faint">·</span>}<span class="nowrap">Worked for {duration}</span></Fragment>}
            {what && <Fragment>{(hasDuration || failed || interrupted || unknown) && <span class="faint">·</span>}<span class="ell">{what}</span></Fragment>}
            {!what && !hasDuration && !failed && !interrupted && !unknown && <span>Tool completed</span>}
            {boxes.length > 0 && <OnBoxBadge name={(boxes.length > 1 ? boxes.length + ' on ' : '') + boxes[0]} />}
            {local && <OnThisMacBadge reason={local} />}</Fragment>
        )}
        <span class={'chev' + (open ? ' open' : '')}>›</span>
      </button>
      {open ? (
        <div class="calls">
          {calls.map((c, i) => c.agent ? <SubagentGroup key={c.id || i} c={c} now={now} bx={bx} />
            : c.helper ? <HelperRunGroup key={c.id || i} c={c} now={now} /> : <CallLine key={c.id || i} c={c} now={now} bx={bx} />)}
          {it.truncated && <div class="faint small">{CUT_SHORT}</div>}
        </div>
      ) : (liveAgents.length > 0 || helpers.length > 0) && (
        <div class="calls">
          {liveAgents.map((c, i) => <SubagentGroup key={'a' + i} c={c} now={now} bx={bx} startOpen />)}
          {helpers.map((c, i) => <HelperRunGroup key={'h' + i} c={c} now={now} />)}
        </div>
      )}
    </div>
  );
}

// A path as the work sees it: inside its folder, relative to it.
function shortPath(p: string, folder?: string) {
  const f = (folder || '').replace(/\/$/, '');
  return f && p.startsWith(f + '/') ? p.slice(f.length + 1) : p;
}

function ChangesCard({ files, folder, onDiff, ro }: { files: any[]; folder?: string; onDiff: () => void; ro?: boolean }) {
  const [open, setOpen] = useState(false);
  const a = files.reduce((s, f) => s + f.added, 0), r = files.reduce((s, f) => s + f.removed, 0);
  return (
    <div class="surface">
      <div class="changes">
        <span aria-hidden="true">▤</span>
        <b>{files.length} changed file{files.length === 1 ? '' : 's'}</b>
        <span class="plus">+{a}</span><span class="minus">−{r}</span>
        <button class="icon" style="width:22px;height:22px" onClick={() => setOpen(!open)} aria-label="Show files" aria-expanded={open}><span class={'chev' + (open ? ' open' : '')}>›</span></button>
        <span class="grow" />
        <button class="btn quiet" onClick={onDiff} disabled={ro}>Open diff</button>
      </div>
      {open && <div class="files">{files.map((f) => {
        const p = shortPath(f.path, folder); const k = p.lastIndexOf('/');
        return <div key={f.path} title={p}><span style="font-weight:500;color:var(--text2);flex:none">{p.slice(k + 1)}</span>
          <span class="faint grow ell" style="direction:rtl;text-align:left">{k > 0 ? p.slice(0, k) : ''}</span><LineCounts added={f.added} removed={f.removed} /></div>;
      })}</div>}
    </div>
  );
}

// A click on a code block's Copy button copies the block.
async function copyCode(e: any) {
  const b = (e.target as HTMLElement).closest?.('button[data-copy]') as HTMLButtonElement | null;
  if (!b) return;
  const code = b.parentElement?.querySelector('code')?.textContent || '';
  if (!(await copyText(code, true))) return;
  b.textContent = '✓ Copied'; b.classList.add('done');
  setTimeout(() => { b.textContent = 'Copy'; b.classList.remove('done'); }, 1400);
}

// Whether an item has a call still running, so its timers tick.
const ticking = (it: Item) => (it.calls || []).some((c: ChatCall) => c.running || c.agent?.running || c.helper?.running);

// An agent's reply: its markdown made into HTML once per change, not on
// every redraw of the chat.
function AssistantItem({ it, w, tms, loopback }: { it: Item; w?: Work; tms?: any[] | null; loopback?: boolean }) {
  const html = useMemo(() => markdown(it.markdown || '', loopback) + (it.truncated ? '<p class="faint small">' + CUT_SHORT + '</p>' : ''), [it.markdown, it.truncated, loopback]);
  return (
    <div class="md-wrap">
      <div class="md" onClick={copyCode} dangerouslySetInnerHTML={{ __html: html }} />
      {w && isClaude(w) && <MessageTake w={w} it={it} tms={tms || null} />}
    </div>
  );
}

// One item of the chat. Drawn again only when its props change: the chat
// passes now (the ticking clock) only to an item with a call running.
const ChatItem = memo(function ChatItem({ it, now, bx, w, nativeTools = w?.agent === 'codex' || w?.agent === 'muse', tms, onReply, delivered }: {
  it: Item; now: number; bx: BoxCtx; w?: Work; nativeTools?: boolean; tms?: any[] | null; onReply?: (t: string) => void; delivered?: boolean;
}) {
  switch (it.kind) {
    case 'pair': return w && it.pair ? <PairChatCard it={it} w={w} tms={tms || null} onReply={onReply || (() => {})} /> : null;
    case 'workflow': return <WorkflowCard it={it} workId={w?.id || ''} ro={!!w?.offline} />;
    case 'prereview': return <TakeCard it={it} w={w} />;
    case 'user':
      return (
        <div class="bubble-row"><div>
          {it.images > 0 && <div class="imgs" role="img" aria-label={plural(it.images, 'attached image', 'attached images')}>
            {Array.from({ length: it.images }).map((_, i) => <span key={i} aria-hidden="true">▧</span>)}
          </div>}
          <div style={it.queue === 'queued' ? 'opacity:.6' : undefined}><ChatAttachmentMessage work={w} message={it.text || ''} /></div>
          {it.truncated && <div class="faint small" style="text-align:right">{CUT_SHORT}</div>}
          {delivered && <div class="native-echo-status small muted" role="status">Delivered</div>}
          {it.queue === 'queued' && w && <div class="native-echo-status small muted" role="status">
            Queued{' '}
            {/* As Claude's terminal offers it: take it now, not after the current step. */}
            <button class="btn" disabled={!!w.offline} title="Claude takes it now instead of after its current step"
              onClick={() => api(wpath(w.id) + '/send-now', { method: 'POST', body: {} }).catch(fail)}>Send now</button>
          </div>}
        </div></div>
      );
    case 'assistant': return <AssistantItem it={it} w={w} tms={tms} loopback={bx.loopback} />;
    case 'tools': return <ToolGroup it={it} now={now} bx={bx} native={nativeTools} />;
    case 'question':
      return (
        <div class="surface question-i">
          <div style="font-weight:500">? {it.prompt}</div>
          <div class="small muted" style="margin:4px 0">{(it.options || []).join('  ·  ')}</div>
          <div class={'small ' + (it.answered ? 'faint' : 'c-warning')}>{it.answered ? 'Answered' : 'Waiting for your answer'}</div>
        </div>
      );
    case 'note': return <div class="note"><span aria-hidden="true">✱</span><span class="note-text">{it.text}</span></div>;
    case 'approved': {
      const a = it.approved;
      if (!a) return null;
      const head = a.state === 'declined' ? 'You declined' : a.state === 'failed' ? 'You approved, but it failed' : 'You approved';
      return (
        <div class={'small ' + (a.state === 'failed' ? 'c-danger' : 'muted')}>✓ {head}: {a.state === 'declined' ? a.summary : a.outcome || a.summary}
          {a.url && <> · <a href={safeHref(a.url)} target="_blank" rel="noopener">Open</a></>}</div>
      );
    }
  }
  return null;
});

async function nativeOutbox(work: string, id: string, method?: 'DELETE'): Promise<NativeOutboxStatus> {
  try {
    return await api(wpath(work) + '/outbox/' + enc(id), { method });
  } catch (e) {
    if (e instanceof HttpError && e.status === 404) return { state: 'unknown' };
    throw e;
  }
}

const heldOffline = (receipt: string) => receipt.startsWith('held-');

function NativeOutboxPoll({ work, id, onStatus }: {
  work: string; id: string; onStatus: (status: NativeOutboxStatus) => void;
}) {
  const update = useRef(onStatus);
  update.current = onStatus;
  useEffect(() => {
    let stopped = false;
    let timer = setTimeout(poll, 2000);
    async function poll() {
      try {
        if (!document.hidden) {
          const status = await nativeOutbox(work, id);
          if (stopped) return;
          if (status.state !== 'queued') {
            update.current(status);
            return;
          }
        }
      } catch {
        // A temporary connection failure leaves the daemon's queue intact.
      }
      if (!stopped) timer = setTimeout(poll, 2000);
    }
    return () => { stopped = true; clearTimeout(timer); };
  }, [work, id]);
  return null;
}

function NativePendingBubble({ w, echo, onCancel, onRestore }: {
  w: Work; echo: NativeEcho; onCancel?: () => Promise<void>; onRestore?: () => void;
}) {
  const [busy, run] = useAction();
  return <div class="bubble-row"><div>
    <ChatAttachmentMessage work={w} message={echo.text} />
    <div class="native-echo-status">
      <span class={echo.notice ? 'small c-danger' : 'small muted'} role="status">
        {echo.notice || (echo.queued ? 'Queued' : echo.expiresAt ? 'Sent' : 'Sending…')}
      </span>
      {echo.queued && <button class="btn quiet" aria-label="Cancel queued message" disabled={!onCancel || busy}
        onClick={() => onCancel && run(onCancel)}>Cancel</button>}
      {echo.notice && onRestore && <button class="btn quiet" onClick={onRestore}>Restore draft</button>}
    </div>
  </div></div>;
}

function ChatView({ w, thread, boxAct, since: lastActive, onOlder, onRetry, onDiff, onTerminal, tms, onReply, pending = [], onCancelPending, interaction, queueError, onRestorePending }: {
  w: Work; thread?: Thread; boxAct: any; since?: number; onOlder: (cursor: string) => void;
  onRetry?: () => void; onDiff: () => void; onTerminal: () => void; tms: any[] | null; onReply: (text: string) => void; pending?: NativeEcho[];
  onCancelPending?: (echo: NativeEcho) => Promise<void>;
  onRestorePending?: (echo: NativeEcho) => void; queueError?: string;
  interaction?: ReturnType<typeof useNativeInteraction>['data'];
}) {
  const box = useRef<HTMLDivElement>(null);
  const bottom = useRef(true);
  const [unseen, setUnseen] = useState(false);
  const awaitingConversation = hasNativeChat(w) && !w.agent_session_id;
  const isWorking = !w.offline && (interaction ? interaction.state === 'working'
    : !awaitingConversation && (thread?.nativeTurn?.working ?? (working(w) || (hasNativeChat(w) && w.activity === 'active'))));
  const runningCall = (thread?.items || []).some(ticking);
  const use = Use.useUse();
  const boxName = w.build_box ? boxTitle(w.build_box) : undefined;
  const act = w.build_box ? boxAct : undefined;
  const artifactWork = w.offline ? undefined : w.id;
  const loopback = !w.node;
  const bx: BoxCtx = useMemo(() => ({ name: boxName, act, work: artifactWork, loopback }), [boxName, act, artifactWork, loopback]);
  const now = useNow(isWorking || runningCall);
  // The same function every render, so the chat's items needn't redraw.
  const replyTo = useRef(onReply);
  replyTo.current = onReply;
  const reply = useCallback((t: string) => replyTo.current?.(t), []);
  const changes = useMemo(() => turnChanges(thread?.items || []), [thread?.items]);
  const items: Item[] = thread?.items || [];
  const lastUser = [...items].reverse().find((x) => x.kind === 'user');
  const lastId = items.length ? items[items.length - 1].id : '';
  const undelivered = pending.filter(echo => !echo.deliveredItem);
  const delivered = new Set(pending.flatMap(echo => echo.deliveredItem ? [echo.deliveredItem] : []));
  const latestEcho = undelivered[undelivered.length - 1]?.id || 0;
  const shownEcho = useRef(0);

  // Earlier messages load above what's shown: the scroll height before,
  // so what the user is reading stays put instead of jumping.
  const anchor = useRef<{ h: number; cursor: string; at: number } | null>(null);
  const older = () => {
    const el = box.current;
    // One load per page; a failed one may be tried again after a moment.
    const last = anchor.current;
    if (!el || w.offline || !thread?.cursor || (last && last.cursor === thread.cursor && Date.now() - last.at < 5000)) return;
    anchor.current = { h: el.scrollHeight, cursor: thread.cursor, at: Date.now() };
    onOlder(thread.cursor);
  };
  useEffect(() => {
    const el = box.current; if (!el) return;
    if (latestEcho > shownEcho.current) {
      shownEcho.current = latestEcho;
      anchor.current = null;
      bottom.current = true;
      setUnseen(false);
      el.scrollTop = el.scrollHeight;
      return;
    }
    if (anchor.current && anchor.current.cursor !== thread?.cursor) {
      el.scrollTop += el.scrollHeight - anchor.current.h;
      anchor.current = null;
      return;
    }
    if (bottom.current) el.scrollTop = el.scrollHeight; else setUnseen(true);
  }, [lastId, items.length, thread?.loaded, thread?.cursor, latestEcho, pending.length]);
  useEffect(() => { bottom.current = true; setUnseen(false); const el = box.current; if (el) el.scrollTop = el.scrollHeight; }, [w.id]);
  useEffect(() => {
    const el = box.current;
    if (bottom.current && el) el.scrollTop = el.scrollHeight;
  }, [isWorking]);
  // When the chat gets shorter (a phone's keyboard comes up, a card shows
  // over the composer), the newest message stays in view if it was.
  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => { if (bottom.current) el.scrollTop = el.scrollHeight; });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const onScroll = () => {
    const el = box.current; if (!el) return;
    bottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 60;
    if (bottom.current) setUnseen(false);
    if (el.scrollTop < 40 && thread?.cursor) older();
  };

  return (
    <div class="chat" role="region" aria-label="Conversation" ref={box} onScroll={onScroll} style="position:relative">
      <div class="col">
        {thread?.cursor && !w.offline && <button class="btn quiet" style="align-self:center" onClick={older}>Load earlier</button>}
        {w.offline ? (
          <div class="empty" role="status">
            <b>{w.node} is offline</b>Messages are queued until this machine reconnects.
            {queueError && <div class="small c-danger">{queueError} {onRetry && <button class="btn" onClick={onRetry}>Retry</button>}</div>}
          </div>
        ) : thread?.error ? (
          <div class="empty">
            <b>Can't read this chat</b>{thread.error}
            {onRetry && <button class="btn" onClick={onRetry}>Retry</button>}
            <button class="btn" onClick={onTerminal}>Show the terminal</button>
          </div>
        ) : awaitingConversation ? (
          <div class="empty" style="padding-top:80px">
            <b role="status">Connecting Chat to {agentName(w.agent)}…</b>
            {interaction?.seen && (interaction.actions?.length || interaction.input)
              ? <span>Respond below to continue setup.</span>
              : <Fragment>
                <span>If Chat stays here, open Terminal to check for {w.agent === 'codex' ? 'a hook review or ' : ''}a sign-in or setup prompt.</span>
                <button class="btn" onClick={onTerminal}>Open Terminal</button>
              </Fragment>}
          </div>
        ) : !thread?.loaded && !items.length ? (
          <div class="empty" style="padding-top:80px"><span class="spin" />Loading the conversation…</div>
        ) : !items.length && !pending.length && !isWorking ? (
          <div class="empty" style="padding-top:120px"><b>Nothing said yet</b>The agent's conversation shows here as it goes.</div>
        ) : null}
        {items.map((it) => (
          <Fragment key={it.id}>
            <Boundary fallback={<div class="small faint">This part of the conversation couldn't be shown. The terminal has it.</div>}>
              <ChatItem it={it} now={ticking(it) ? now : 0} bx={bx} w={w} tms={tms} onReply={reply} delivered={delivered.has(it.id)} />
              <ChatArtifacts work={bx.work} artifacts={it.artifacts} />
            </Boundary>
            {changes[it.id] && Use.showsChanges(use, w) && <ChangesCard files={changes[it.id]} folder={w.folder} onDiff={onDiff} ro={!!w.offline} />}
          </Fragment>
        ))}
        {undelivered.map((echo) => <NativePendingBubble key={echo.id} w={w} echo={echo}
          onCancel={onCancelPending && echo.queued && (!w.offline || heldOffline(echo.queued)) ? () => onCancelPending(echo) : undefined}
          onRestore={onRestorePending ? () => onRestorePending(echo) : undefined} />)}
        {isWorking && !interaction && thread?.loaded && !w.offline && <WorkingLine at={lastUser?.at ? Date.parse(lastUser.at) : lastActive ? lastActive * 1000 : 0} now={now} act={bx.act} />}
      </div>
      {unseen && <button class="btn" style="position:sticky;bottom:10px;left:50%;transform:translateX(-50%);box-shadow:var(--shadow)"
        onClick={() => { const el = box.current; if (el) el.scrollTop = el.scrollHeight; setUnseen(false); }}>↓ New messages</button>}
    </div>
  );
}

// The line at the foot of the chat while the agent works: "Working · 9m
// 28s", and what the work's build box is doing for it.
function WorkingLine({ at, now, act }: { at: number; now: number; act?: any }) {
  return (
    <div class="working" role="status"><span class="spin" /> Working
      {at > 0 && <Fragment><span class="faint">·</span>{took(now - at)}</Fragment>}
      {act && (act.running > 0 || act.waking) && <Fragment><span class="faint">·</span><span class="c-box">▤ {act.waking ? 'waking ' + act.box : 'building on ' + act.box}</span></Fragment>}
    </div>
  );
}

// ---- cards over the composer ---------------------------------------------

// Answers the dialog on screen as it was read (p.seen), then loads it
// again. The daemon refuses an answer to a dialog that changed since (409):
// changed says so, and it loads again too. Other errors are thrown.
async function answerPrompt(id: string, p: any, body: any, onReload: () => void, changed: () => void) {
  try { await api(wpath(id) + '/prompt', { method: 'POST', body: { seen: p.seen, ...body } }); }
  catch (e: any) { if (e?.status !== 409) throw e; changed(); }
  onReload();
}

function PromptCard({ w, p, onTerminal, onReload }: any) {
  const [reply, setReply] = useState('');
  const [ticked, setTicked] = useState<string[]>([]);
  // One answer at a time: a second press while the first is on its way
  // would answer a dialog that's gone (409).
  const [busy, run] = useAction();
  useEffect(() => { setTicked((p.options || []).filter((o: any) => o.checked).map((o: any) => o.key)); }, [p.seen]);
  const answer = (body: any) => run(() => answerPrompt(w.id, p, body, onReload, () => showToast('The dialog changed; showing it again.')));
  // A number key picks that option, unless it's typed somewhere, held with
  // a modifier, mid-composition, already taken, or a sheet is open.
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.isComposing || e.defaultPrevented) return;
      const t = e.target as HTMLElement;
      if (t && (t.tagName === 'TEXTAREA' || t.tagName === 'INPUT' || t.tagName === 'SELECT' || t.isContentEditable)) return;
      if (document.querySelector('.backdrop, .workspace-page')) return;
      if ((p.kind === 'permission' || !p.multi) && (p.options || []).some((o: any) => o.key === e.key)) { e.preventDefault(); answer({ choose: e.key }); }
    };
    window.addEventListener('keydown', k);
    return () => window.removeEventListener('keydown', k);
  }, [p.seen]);
  const short = (l: string) => {
    const lo = l.toLowerCase();
    if (lo.startsWith('no,') || lo.startsWith('no ')) return 'Decline';
    if (l === 'Yes') return 'Allow once';
    if (lo.startsWith("yes, and don't ask again")) return 'Always allow' + l.slice("Yes, and don't ask again".length);
    return l;
  };
  const opts = p.options || [];
  return (
    <div class="surface pcard" role="group" aria-label="Claude is asking">
      <div class="row" style="flex-wrap:nowrap">
        <span class="lab">{p.kind === 'permission' ? 'APPROVAL NEEDED' : 'QUESTION'}</span>
        {p.subagent && <span class="small muted">from the {p.subagent} agent</span>}
        <span class="grow" />
        <button class="btn quiet card-term" onClick={onTerminal}>Answer in terminal</button>
      </div>
      {p.kind === 'permission' ? (
        <Fragment>
          <div class="ttl">{p.tool || 'Permission'}</div>
          {p.input && <div class="cmd">{p.input}</div>}
          {p.prompt && <div class="small muted">{p.prompt}</div>}
          <div class="row">
            {opts.map((o: any, i: number) => (
              <button key={o.key} title={o.label + ' (press ' + o.key + ')'}
                class={'btn ' + (i === 0 ? 'primary' : o.label.toLowerCase().startsWith('no') ? 'danger' : '')} disabled={busy}
                onClick={() => answer({ choose: o.key })}>{short(o.label)} <span class="k">{o.key}</span></button>
            ))}
          </div>
          <form class="row" style="flex-wrap:nowrap" onSubmit={(e: any) => { e.preventDefault(); if (reply.trim()) { answer({ text: reply.trim() }); setReply(''); } }}>
            <input class="field card-in" placeholder="Or tell Claude what to do instead…" value={reply} onInput={(e: any) => setReply(e.target.value)} />
            <button class="btn" type="submit" disabled={busy || !reply.trim()}>Send</button>
          </form>
        </Fragment>
      ) : (
        <Fragment>
          <div class="ttl">{p.prompt}</div>
          <div style="display:flex;flex-direction:column;gap:4px">
            {opts.map((o: any) => (
              <button key={o.key} class="opt" disabled={busy && !p.multi} onClick={() => p.multi ? setTicked(ticked.includes(o.key) ? ticked.filter((k) => k !== o.key) : [...ticked, o.key]) : answer({ choose: o.key })}>
                <span class="key">{p.multi ? (ticked.includes(o.key) ? '✓' : '') : o.key}</span>
                <span><div style="font-weight:500;font-size:13px">{o.label}</div>{o.description && <div class="d">{o.description}</div>}</span>
              </button>
            ))}
          </div>
          {p.multi && <button class="btn primary" style="align-self:flex-start" disabled={busy || !ticked.length} onClick={() => answer({ choose: opts.map((o: any) => o.key).filter((k: string) => ticked.includes(k)).join(',') })}>Submit</button>}
          {p.other && <form class="row" style="flex-wrap:nowrap" onSubmit={(e: any) => { e.preventDefault(); if (reply.trim()) { answer({ text: reply.replace(/\n/g, ' ').trim() }); setReply(''); } }}>
            <input class="field card-in" placeholder="Something else…" value={reply} onInput={(e: any) => setReply(e.target.value)} />
            <button class="btn" type="submit" disabled={busy || !reply.trim()}>Send</button>
          </form>}
        </Fragment>
      )}
    </div>
  );
}

// The work's plan round still open: the latest workflow item with takes on
// a plan that wasn't approved or ended.
function openPlanRound(items?: Item[]): any {
  for (let i = (items || []).length - 1; i >= 0; i--) {
    const r = (items as any[])[i].workflow;
    if (r?.planning) return ['approved', 'ended'].includes(r.planning.phase) ? null : r;
  }
  return null;
}

// The round whose card shows with no plan dialog on screen: one being
// revised, or takes back after approval.
function cardRound(items?: Item[]): any {
  const r = openPlanRound(items);
  const pl = r?.planning;
  return pl && ['sent', 'after'].includes(pl.phase) ? r : null;
}


// The plan card. Claude Code's plan dialog on screen: the plan,
// teammates' takes and buttons that answer it. Takes back after the plan was approved:
// Send to agent. Errors show on the card.
function PlanCard({ w, p, round, tms, onTerminal, onReload, onBig, expanded }: any) {
  const pl = round?.planning;
  const takes: any[] = pl?.takes || [];
  const remote = (w.id || '').includes(':');
  const phase = pl?.phase || '';
  const after = phase === 'after';
  const all = takes.flatMap((t) => (t.concerns || []).filter((c: any) => !(t.sent || []).includes(c.id)).map((c: any) => t.login + '/' + c.id));
  const [off, setOff] = useState<string[]>([]);
  const [reply, setReply] = useState('');
  const [menu, setMenu] = useState(false);
  const menuRef = useRef<HTMLSpanElement>(null);
  usePopover(menuRef, menu, setMenu);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  useEffect(() => { setOff([]); setErr(''); }, [round?.id, pl?.version]);
  const checked = all.filter((k) => !off.includes(k));
  const n = checked.length;
  const done = (e: any) => {
    if (e?.status === 409 && p) { setErr('The plan changed; showing it again.'); onReload(); } else setErr(e?.message || String(e));
  };
  const generic = (body: any) => {
    setErr('');
    answerPrompt(w.id, p, body, onReload, () => setErr('The plan changed; showing it again.')).catch(done);
  };
  const act = async (action: string, extra?: any) => {
    if (remote && p) {
      const o = (p.options || []).find((x: any) => /manually/i.test(x.label)) || (p.options || [])[0];
      if (o) generic({ choose: o.key });
      return;
    }
    setBusy(true); setErr('');
    try { await api(wpath(w.id) + '/plan', { method: 'POST', body: { seen: p?.seen || '', action, run: round?.id, ...extra } }); onReload(); }
    catch (e) { done(e); } finally { setBusy(false); }
  };
  const another = async (login: string) => {
    setMenu(false); setErr('');
    try { await api(wpath(w.id) + '/plan/takes', { method: 'POST', body: { login } }); } catch (e) { done(e); }
  };
  const feedback = () => {
    const text = reply.replace(/\n/g, ' ').trim();
    if (!text && !n) return;
    setReply('');
    generic({ text });
  };
  const text = pl ? pl.revised || pl.plan : p?.input;
  const sentNames = takes.filter((t) => (t.sent || []).length).map(firstName);
  const canAddress = !after && p && n > 0 && pl && ['ready', 'timed_out', 'taking'].includes(phase);
  const people = (tms || []).filter(hasProfile);
  const status = phase === 'sent' && !p ? 'Revising with your feedback…'
    : after ? 'Takes came back after the plan was approved' : 'Waiting for your approval';
  const showTakes = pl && phase !== 'revised' && takes.length > 0;
  return (
    <div class="surface pcard plan-card" role="group" aria-label="Plan waiting for approval">
      <div class="row" style="flex-wrap:nowrap">
        <span class="lab plan-lab">PLAN</span>
        {(pl?.version || 0) > 1 && <span class="small plan-ver">v{pl.version}</span>}
        <span class="grow" />
        <span class="small muted">{status}</span>
        <button class="btn quiet card-term" onClick={onTerminal}>{p ? 'Answer in terminal' : 'Terminal'}</button>
        {!expanded && onBig && !after && <button class="icon" title="Open the plan big" aria-label="Open the plan big" onClick={onBig}>⤢</button>}
      </div>
      {!after && <div class={'md plan-md' + (expanded ? ' big' : '')} onClick={copyCode} dangerouslySetInnerHTML={{ __html: markdown(text || '') }} />}
      {pl && phase === 'revised' && (
        <div class="plan-shaped small">
          {sentNames.length ? 'Shaped by takes from ' + profilesOf(sentNames) : takes.length ? profilesOf(takes.map(firstName)) + ' had no concerns' : 'Revised with your feedback'}
          {sentNames.length > 0 && <details><summary class="muted">What they raised</summary>
            <ul>{takes.flatMap((t) => (t.concerns || []).filter((c: any) => (t.sent || []).includes(c.id)).map((c: any) =>
              <li key={t.login + c.id}><b>{firstName(t)}:</b> {c.say} {c.from_text && <span class="faint">({c.from_text})</span>}</li>))}</ul>
          </details>}
        </div>
      )}
      {showTakes && (
        <div class="plan-takes">
          <div class="row small"><b>Review profiles' takes</b>{round.rule_name && <span class="muted">from your rule "{round.rule_name}"</span>}</div>
          {takes.some((t) => t.state === 'running') && <div class="small muted"><span class="spin" /> Getting takes from {profilesOf(takes.filter((t) => t.state === 'running').map(firstName))}…</div>}
          {takes.filter((t) => t.state !== 'running').map((t) => {
            const cs = (t.concerns || []).filter((c: any) => !after || !(t.sent || []).includes(c.id));
            if (t.state === 'failed') return <div key={t.login} class="plan-take small muted"><Avatar t={t} size={24} /> {profileOf(t.name || t.login)}: the take didn't finish{t.error ? ' (' + t.error + ')' : ''}</div>;
            if (!cs.length) return <div key={t.login} class="plan-take small muted"><Avatar t={t} size={24} /> {profileOf(t.name || t.login)}: no {(t.concerns || []).length ? 'new ' : ''}concerns</div>;
            return (
              <div key={t.login} class="plan-take">
                <Avatar t={t} size={24} />
                <div class="grow" style="display:flex;flex-direction:column;gap:6px">
                  <div class="small" style="font-weight:600">From {possessive(t.name || t.login)} review profile <span class="c-warning" style="font-weight:400">· {cs.length} {cs.length === 1 ? 'concern' : 'concerns'}</span></div>
                  {cs.map((c: any) => {
                    const k = t.login + '/' + c.id;
                    return (
                      <label key={k} class="check-row plan-concern">
                        <input type="checkbox" checked={!off.includes(k)} disabled={phase === 'sent'} onChange={() => setOff(off.includes(k) ? off.filter((x) => x !== k) : [...off, k])} />
                        <span>{c.say}{c.from_text && <span class="faint small"> ({c.from_text})</span>}</span>
                      </label>
                    );
                  })}
                </div>
              </div>
            );
          })}
          {pl.note && <div class="small muted">{pl.note}</div>}
        </div>
      )}
      {(err || round?.error) && <div class="small c-danger plan-err" role="alert">{err || round.error}</div>}
      {after ? (
        <div class="row">
          <button class="btn primary" disabled={busy || !n} title="Type the checked concerns into the agent as a message"
            onClick={() => act('send', { concerns: checked })}>{n === 1 ? 'Send 1 concern to agent' : `Send ${n} concerns to agent`}</button>
          <button class="btn quiet" disabled={busy} onClick={() => act('dismiss')}>Dismiss</button>
        </div>
      ) : p ? (
        <div class="row">
          {canAddress && <button class="btn primary" disabled={busy} onClick={() => act('address', { concerns: checked })}>Approve and address {n}</button>}
          {canAddress && <button class="btn" disabled={busy} onClick={() => act('send_back', { concerns: checked })}>Send back with these</button>}
          <button class={'btn' + (canAddress ? '' : ' primary')} disabled={busy} onClick={() => act('approve')}>{pl ? 'Approve as is' : 'Approve'}</button>
          <span class="grow" />
          {!remote && people.length > 0 && <span class="wf-tm-wrap" ref={menuRef}>
            <button class="btn quiet" aria-haspopup="menu" aria-expanded={menu} onClick={() => setMenu(!menu)}>{takes.length ? 'Get another take' : 'Get takes'} ▾</button>
            {menu && <div class="menu plan-menu" role="menu">{people.map((t: any) => <button key={t.login} role="menuitem" onClick={() => another(t.login)}>{t.name || t.login}</button>)}</div>}
          </span>}
        </div>
      ) : null}
      {p && (!pl || phase === 'revised') && p.other && (
        <form class="row" style="flex-wrap:nowrap" onSubmit={(e: any) => { e.preventDefault(); feedback(); }}>
          <input class="field card-in" placeholder="Tell Claude what to change…" value={reply} enterkeyhint="send" onInput={(e: any) => setReply(e.target.value)} />
          <button class="btn" type="submit" disabled={busy || !reply.trim()}>Send back</button>
        </form>
      )}
    </div>
  );
}

// A work's plan, big: the same card with the plan taking the height. It
// closes itself once the plan is no longer waiting (started, or answered).
function PlanSheet({ onClose, children }: any) {
  const showing = !!children;
  useEffect(() => { if (!showing) { const t = setTimeout(onClose, 1200); return () => clearTimeout(t); } }, [showing]);
  return (
    <Sheet title="Plan" onClose={onClose} wide cls="plan-sheet">
      <div class="diff-head"><h2>Plan</h2><span class="grow" /><button class="btn" onClick={onClose}>Done</button></div>
      <div class="plan-sheet-body">{children || <div class="empty"><b>No plan waiting</b>It was started or answered.</div>}</div>
    </Sheet>
  );
}

// A queued work's way in: it has no agent yet, only what it is and Start.
function QueuedCard({ w, onStart }: { w: Work; onStart: () => void }) {
  return (
    <div class="surface queued">
      <span aria-hidden="true" class="muted">⧗</span>
      <span class="grow"><b>Queued · not started</b><div class="small muted">Its agent starts when you press Start.</div></span>
      <button class="btn primary" disabled={!!w.offline} onClick={onStart}>Start</button>
    </div>
  );
}

// ---- the composer --------------------------------------------------------

// Claude Code's own commands, for a daemon too old to list them (the
// daemon's list, internal/commands/builtins.go, is the one kept current).
type SlashCommand = { name: string; description?: string; source?: string; interactive?: boolean; insert_text?: string };
const commandText = (command: SlashCommand) => command.insert_text || '/' + command.name;
const BUILTINS: SlashCommand[] = ([
  ['add-dir', 'Add a working directory', false], ['agents', 'Manage subagents', true],
  ['clear', 'Clear the conversation and start fresh', false], ['compact', 'Summarise the conversation to free up context', false],
  ['config', 'Open settings', true], ['context', "Show what's using the context window", true],
  ['cost', "Show this session's cost and duration", true], ['doctor', "Check Claude Code's installation", true],
  ['export', 'Export the conversation', true], ['help', 'Show help and commands', true],
  ['hooks', 'Manage hooks', true], ['ide', 'Connect to an IDE', true],
  ['init', 'Write a CLAUDE.md for this project', false], ['login', 'Sign in to your Anthropic account', true],
  ['mcp', 'Manage MCP servers', true], ['memory', "Edit Claude's memory files", true],
  ['model', 'Choose the model', true], ['permissions', 'View and edit permission rules', true],
  ['plugin', 'Manage plugins', true], ['pr-comments', "Get a pull request's comments", false],
  ['resume', 'Resume an earlier conversation', true], ['review', 'Review a pull request', false],
  ['rewind', 'Rewind the conversation or code', true], ['security-review', "Review the branch's changes for security issues", false],
  ['status', 'Show version, model and account', true], ['theme', 'Change the colour theme', true],
  ['todos', 'Show the to-do list', true], ['usage', 'Show plan usage and limits', true],
] as [string, string, boolean][]).map(([name, description, interactive]) => ({ name, description, source: 'built-in', interactive }));

function slashMatches(q: string, cmds: SlashCommand[]) {
  const s = q.toLowerCase();
  if (!s) return cmds.slice().sort((a, b) => a.name.localeCompare(b.name));
  const tier = (c: SlashCommand) => {
    const n = c.name.toLowerCase();
    if (n.startsWith(s)) return 0;
    if (n.includes(':') && (n.split(':').pop() || '').startsWith(s)) return 1;
    if (n.includes(s)) return 2;
    if (s.length >= 3 && (c.description || '').toLowerCase().includes(s)) return 3;
    return -1;
  };
  return cmds.map((c) => [c, tier(c)] as const).filter(([, t]) => t >= 0)
    .sort((a, b) => a[1] - b[1] || a[0].name.length - b[0].name.length || a[0].name.localeCompare(b[0].name)).map(([c]) => c);
}

function useSlashMenu(q: string | undefined, cmds: SlashCommand[], choose: (command: SlashCommand) => void, close: () => void, native = false, label = 'Commands') {
  const [pick, setPick] = useState(0);
  const active = useRef<HTMLButtonElement>(null);
  const found = q === undefined ? [] : slashMatches(q, cmds).slice(0, 40);
  const matches = label === 'Commands' && found.length === 1 && found[0].name === q ? [] : found;
  const selected = Math.min(pick, matches.length - 1);
  const shown = selected >= 0;
  const menuId = native ? 'native-commands' : 'claude-commands';
  const optionId = (index: number) => menuId + '-' + index;
  useEffect(() => setPick(0), [q]);
  useEffect(() => active.current?.scrollIntoView({ block: 'nearest' }), [selected, q]);
  const onKeyDown = (e: KeyboardEvent) => {
    if (!matches.length) return false;
    switch (e.key) {
      case 'ArrowDown': e.preventDefault(); setPick((selected + 1) % matches.length); return true;
      case 'ArrowUp': e.preventDefault(); setPick((selected - 1 + matches.length) % matches.length); return true;
      case 'Tab':
      case 'Enter':
        if (e.key === 'Enter' && e.shiftKey) return false;
        e.preventDefault(); choose(matches[selected]); return true;
      case 'Escape': e.preventDefault(); close(); return true;
      default: return false;
    }
  };
  const menu = shown && (
    <div id={menuId} class="pop slash" role="listbox" aria-label={label}>
      {matches.map((c, i) => (
        <button key={c.name} id={optionId(i)} type="button" ref={i === selected ? active : undefined} tabIndex={-1}
          class={i === selected ? 'on' : ''} role="option" aria-selected={i === selected}
          onMouseDown={(e: MouseEvent) => e.preventDefault()} onClick={() => choose(c)}>
          <span class="name">{commandText(c)}</span><span class="desc">{c.description}</span>
          {!native && c.interactive && <span class="term" title="Opens its own screen: the terminal shows after sending it">▣ terminal</span>}<span class="src">{c.source}</span>
        </button>
      ))}
    </div>
  );
  return { menu, onKeyDown, shown, menuId, activeId: shown ? optionId(selected) : undefined };
}

// A chip under the composer that opens a menu (the model or the mode).
function ChipMenu({ label, title, disabled, open, onToggle, onClose, children }: any) {
  const ref = useRef<HTMLSpanElement>(null);
  usePopover(ref, open, onClose);
  return (
    <span ref={ref} class="chip-menu">
      <button class="chip" disabled={disabled} onClick={onToggle} aria-haspopup="menu" aria-expanded={open} title={title}>{label} <span class="faint" style="font-size:9px">▾</span></button>
      {open && <div class="pop" role="menu">{children}</div>}
    </span>
  );
}

type NativeModels = {
  agent_session_id: string;
  current?: string;
  choices: { id: string; label: string }[];
  terminal?: boolean;
};

// The composer is keyed by work and session. Invalidate outstanding reads
// when switching models or leaving this conversation.
function NativeModelMenu({ id, session, live, last, busy, run, onTerminal, onInteraction }: {
  id: string; session: string; live: boolean; last?: string; busy: boolean;
  run: (action: () => Promise<void>) => void; onTerminal: () => void; onInteraction: () => void;
}) {
  const [models, setModels] = useState<NativeModels | null>(null);
  const [open, setOpen] = useState(false);
  const version = useRef(0);
  const path = wpath(id) + '/models';
  const refresh = async () => {
    const seq = ++version.current;
    try {
      const data = await api(path);
      if (seq === version.current && data?.agent_session_id === session) {
        // A temporary dialog can obscure the footer during a turn.
        setModels(previous => data.current || !previous ? data : previous);
      }
    } catch { /* Older daemons still have Terminal. */ }
  };
  useEffect(() => {
    if (!live || busy) return;
    const timer = setTimeout(refresh, 250);
    return () => clearTimeout(timer);
  }, [live, last, busy]);
  useEffect(() => () => { version.current++; }, []);
  const current = models?.current;
  const choices = models?.choices || [];
  const label = choices.find(m => m.id === current)?.label || current || 'Model';
  const choose = (model: string) => {
    setOpen(false);
    if (current === model) return;
    run(async () => {
      const seq = ++version.current;
      const data: NativeModels = await api(path, { method: 'POST', body: { agent_session_id: session, model } });
      if (seq !== version.current || data.agent_session_id !== session) return;
      setModels(data);
      onInteraction();
    });
  };
  return (
    <div class="native-model">
      <ChipMenu label={<span class="model-label">{label}</span>} title={current ? 'Model: ' + current : 'Choose a model'}
        disabled={!live || busy} open={open} onToggle={() => { if (!open) refresh(); setOpen(!open); }} onClose={() => setOpen(false)}>
        {choices.map(m => <button key={m.id} role="menuitemradio" aria-checked={m.id === current} onClick={() => choose(m.id)}>
          <span class="check">{m.id === current ? '✓' : ''}</span>{m.label}</button>)}
        {choices.length > 0 && <hr />}
        <button role="menuitem" onClick={onTerminal}>Choose in Terminal…</button>
      </ChipMenu>
    </div>
  );
}

const attachmentTypes = ['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'application/pdf'];
const attachmentAccept = attachmentTypes.join(',');

function attachable(files: File[]) {
  const images = files.filter((file) => attachmentTypes.includes(file.type) ||
    (!file.type && /\.(png|jpe?g|gif|webp|pdf)$/i.test(file.name)));
  if (images.length < files.length) showToast('Attach a PNG, JPEG, GIF, WebP or PDF file.');
  return images;
}

type ComposeDraft = { text: string; paths: string[] };
type NoteAttachment = (id: string, attachment: WorkAttachment) => void;

function readComposeDraft(w: AttachmentWork, key: string): ComposeDraft {
  const saved = ls.get(key + '.with-attachments');
  if (saved) {
    try {
      const draft = JSON.parse(saved);
      if (typeof draft.text === 'string' && Array.isArray(draft.paths)) {
        return { text: draft.text, paths: draft.paths.filter((path: unknown) => typeof path === 'string' && isAttachmentPath(path)) };
      }
    } catch { /* fall back to the original text draft */ }
  }
  const { text, attachments } = splitMessageAttachments(w, ls.get(key));
  return { text, paths: attachments.map(attachment => attachment.path) };
}

function useComposeDraft(w: AttachmentWork, key: string) {
  const [value, setValue] = useState(() => readComposeDraft(w, key));
  const current = useRef(value);
  const mounted = useRef(false);
  useLayoutEffect(() => {
    const sync = (event: Event) => {
      const detail = (event as CustomEvent).detail;
      if (detail.key !== key) return;
      current.current = detail.value;
      setValue(detail.value);
    };
    mounted.current = true;
    window.addEventListener('lasagna:draftchange', sync);
    return () => {
      mounted.current = false;
      window.removeEventListener('lasagna:draftchange', sync);
    };
  }, [key]);
  const update = (edit: (draft: ComposeDraft) => ComposeDraft) => {
    // An upload or send may complete while another work is open.
    const before = mounted.current ? current.current : readComposeDraft(w, key);
    const after = edit(before);
    if (after === before) return;
    current.current = after;
    if (after.text || after.paths.length) ls.set(key + '.with-attachments', JSON.stringify(after));
    else ls.del(key + '.with-attachments');
    ls.del(key);
    if (mounted.current) setValue(after);
    else window.dispatchEvent(new CustomEvent('lasagna:draftchange', { detail: { key, value: after } }));
  };
  const setText = (text: string) => update(draft => ({ ...draft, text }));
  const add = (path: string) => update(draft => ({ ...draft, paths: [...draft.paths, path] }));
  const remove = (index: number) => update(draft => ({ ...draft, paths: draft.paths.filter((_, i) => i !== index) }));
  const clear = (sent: ComposeDraft, keepPaths = false) => update(draft => draft.text === sent.text &&
    draft.paths.length === sent.paths.length && draft.paths.every((path, index) => path === sent.paths[index])
    ? { text: '', paths: keepPaths ? draft.paths : [] } : draft);
  return { value, get: () => current.current, setText, add, remove, clear, update };
}

function useComposeUpload(w: Work, enabled: boolean, run: ReturnType<typeof useAction>[1], add: (path: string) => void, onAttachment: NoteAttachment) {
  const [uploading, setUploading] = useState(false);
  const [failed, setFailed] = useState<{ files: File[]; message: string } | undefined>(undefined);
  const upload = (files: File[]) => {
    if (!enabled) return;
    const batch = attachable(files);
    if (!batch.length) return;
    run(async () => {
      setUploading(true);
      setFailed(undefined);
      const failures: File[] = [];
      let message = '';
      try {
        for (const [index, file] of batch.entries()) {
          try {
            const attachment = await uploadAttachment(w.id, file, index, true);
            if (!attachment || !isAttachmentPath(attachment.path)) throw new Error('The upload did not return an attachment.');
            onAttachment(w.id, attachment);
            add(attachment.path);
          } catch (e) {
            failures.push(file);
            message = e instanceof Error ? e.message : 'Could not attach the file.';
          }
        }
      } finally {
        if (failures.length) setFailed({ files: failures, message });
        setUploading(false);
      }
    });
  };
  const alert = failed && <div class="composer-alert">
    <span class="small c-danger" role="alert">{failed.message}</span>
    <button type="button" class="btn quiet" disabled={!enabled} onClick={() => upload(failed.files)}>Retry attachment</button>
  </div>;
  return { uploading, upload, alert };
}

function NativeComposer({ w, session, live, chatReady, offlineQueue, last, onTerminal, onSend, onSendFinished, onInteraction, onAttachment }: {
  w: Work; session: string; live: boolean; chatReady: boolean; offlineQueue: boolean; last?: string; onTerminal: () => void;
  onSend: (text: string) => number; onSendFinished: (id: number, sent: boolean, queued?: string) => void;
  onInteraction: () => void; onAttachment: NoteAttachment;
}) {
  const draftKey = 'native-draft.' + JSON.stringify([w.id, session]);
  const draft = useComposeDraft(w, draftKey);
  const { text, paths } = draft.value;
  const saveDraft = draft.setText;
  const [error, setError] = useState('');
  const [busy, run] = useAction();
  const [sending, setSending] = useState(false);
  const [cmds, setCmds] = useState<SlashCommand[]>([]);
  const [closedFor, setClosedFor] = useState<string | null>(null);
  const [browseCommands, setBrowseCommands] = useState<'' | 'commands' | 'skills'>('');
  const ta = useRef<HTMLTextAreaElement>(null);
  const composer = useRef<HTMLDivElement>(null);
  const tap = useMemo(() => tapFocus(() => ta.current), []);
  const command = isNativeSlashCommand(text);
  const offlineCommand = offlineQueue && /^\s*[/$]/.test(text);
  const canSend = live && !!session && !busy && (!!text.trim() || !!paths.length) && browseCommands !== 'skills' && (offlineQueue ? !offlineCommand : chatReady);
  const canAttach = live && !!session && !w.offline && !busy;
  const { uploading, upload, alert } = useComposeUpload(w, canAttach, run, draft.add, onAttachment);
  const canDiscover = canAttach && cmds.length > 0;
  useEffect(() => {
    if (!live || !session || w.offline) return;
    let active = true;
    api(wpath(w.id) + '/commands').then((list) => {
      if (active) setCmds(Array.isArray(list) ? list : []);
    }).catch(() => { if (active) setCmds([]); });
    return () => { active = false; };
  }, [w.id, session, live, !!w.offline]);
  useEffect(() => {
    const restore = (event: Event) => {
      const detail = (event as CustomEvent).detail;
      if (detail?.id !== w.id || typeof detail.text !== 'string') return;
      const { text, attachments } = splitMessageAttachments(w, detail.text);
      draft.update(current => ({
        text: current.text && text && current.text !== text ? current.text + '\n\n' + text : current.text || text,
        paths: [...new Set([...current.paths, ...attachments.map(attachment => attachment.path)])],
      }));
      ta.current?.focus({ preventScroll: true });
    };
    window.addEventListener('lasagna:compose', restore);
    return () => window.removeEventListener('lasagna:compose', restore);
  }, [draftKey, w.attachments, w.folder]);
  const skills = cmds.filter(item => !!item.insert_text);
  const partialCommand = /^\/([^\s]*)$/.exec(text.trimStart());
  const skillQuery = /^\/skills(?:\s+(.*))?$/i.exec(text.trimStart());
  const q = !canDiscover ? undefined : browseCommands === 'skills' ? skillQuery?.[1] || '' :
    browseCommands === 'commands' ? '' : closedFor !== text ? partialCommand?.[1] : undefined;
  const closeCommands = () => {
    if (browseCommands === 'skills' && /^\/skills\s/i.test(draft.get().text)) saveDraft('/skills');
    setBrowseCommands('');
    setClosedFor(draft.get().text);
  };
  const skillPicker = browseCommands === 'skills';
  const slash = useSlashMenu(q, skillPicker ? skills : cmds, (command) => {
    const args = browseCommands === 'commands' && !partialCommand ? text.trimStart() : '';
    saveDraft(commandText(command) + ' ' + args);
    closeCommands();
    setTimeout(() => ta.current?.focus({ preventScroll: true }));
  }, closeCommands, true, skillPicker ? 'Skills' : 'Commands');
  usePopover(composer, slash.shown || skillPicker, on => { if (!on) closeCommands(); });
  const send = () => {
    if (!canSend) return;
    if (!offlineQueue && text.trim().toLowerCase() === '/skills' && skills.length) {
      saveDraft('/skills ');
      setBrowseCommands('skills');
      ta.current?.focus({ preventScroll: true });
      return;
    }
    run(async () => {
      setError('');
      setSending(true);
      const sent = draft.get();
      const message = messageWithAttachments(w, sent.text, command ? [] : sent.paths);
      const echo = command ? undefined : onSend(message);
      try {
        const response = await api(wpath(w.id) + '/send', {
          method: 'POST', body: { native_chat: true, queue_if_busy: !command, agent_session_id: session, text: message, enter: true },
        });
        if (echo !== undefined) onSendFinished(echo, response?.terminal !== true, response?.queued);
        draft.clear(sent, command);
        onInteraction();
      } catch (e) {
        if (echo !== undefined) onSendFinished(echo, false);
        setError(e instanceof HttpError ? e.message : 'Could not confirm delivery. Check the conversation before sending again.');
      } finally {
        setSending(false);
      }
    });
  };

  return (
    <div ref={composer} class="surface composer native-composer" onDragOver={(e: DragEvent) => {
      if (e.dataTransfer?.types.includes('Files')) e.preventDefault();
    }} onDrop={(e: DragEvent) => {
      if (!e.dataTransfer?.files.length) return;
      e.preventDefault();
      upload(Array.from(e.dataTransfer?.files || []));
    }}>
      {slash.menu}
      {skillPicker && !slash.shown && <div class="small muted" role="status">No matching skills</div>}
      <label for="composer" class="sr">Message to {agentName(w.agent)}</label>
      <textarea id="composer" ref={ta} rows={2} value={text} disabled={!session} readOnly={sending}
        aria-controls={slash.shown ? slash.menuId : undefined} aria-activedescendant={slash.activeId} aria-autocomplete="list"
        aria-describedby={error ? 'native-send-error' : undefined}
        placeholder={!session ? 'Finish setup in Terminal' : offlineQueue ? 'Queue a message' : 'Message ' + agentName(w.agent)}
        enterkeyhint={isPhone() ? 'enter' : 'send'}
        {...tap}
        onInput={(e: Event) => {
          const value = (e.currentTarget as HTMLTextAreaElement).value;
          setClosedFor(null);
          if (!skillPicker || !/^\/skills(?:\s|$)/i.test(value)) setBrowseCommands('');
          setError('');
          saveDraft(value);
        }}
        onPaste={(e: ClipboardEvent) => {
          const files = Array.from(e.clipboardData?.files || []);
          if (files.length || sending) e.preventDefault();
          if (files.length) upload(files);
        }}
        onKeyDown={(e: KeyboardEvent) => {
          if (composing(e) || slash.onKeyDown(e)) return;
          if (e.key === 'Enter' && !e.shiftKey && !e.altKey && !isPhone()) {
            e.preventDefault();
            if (!e.repeat) send();
          }
        }} />
      {error && <div id="native-send-error" class="small c-danger" role="alert">{error}</div>}
      {offlineCommand && <div class="small muted" role="status">Commands are available when the machine reconnects.</div>}
      <ChatAttachments work={w} paths={paths} disabled={busy} onRemove={index => {
        draft.remove(index);
        ta.current?.focus({ preventScroll: true });
      }} />
      {alert}
      <div class="bar">
        <label class="icon attach-trigger" title="Attach an image or PDF" style={canAttach ? '' : 'opacity:.5'}>⌁
          <input type="file" accept={attachmentAccept} multiple class="sr" aria-label="Attach an image or PDF"
            disabled={!canAttach} onChange={(e: Event) => {
              const input = e.currentTarget as HTMLInputElement;
              upload(Array.from(input.files || []));
              input.value = '';
            }} />
        </label>
        {canDiscover && <button type="button" class="icon command-trigger" title="Browse commands" aria-label="Browse commands"
          aria-haspopup="listbox" aria-expanded={slash.shown || skillPicker} aria-controls={slash.shown ? slash.menuId : undefined}
          onClick={() => {
            if (slash.shown || skillPicker) closeCommands();
            else { setBrowseCommands('commands'); ta.current?.focus({ preventScroll: true }); }
          }}>/</button>}
        {!w.offline && <NativeModelMenu id={w.id} session={session} live={live} last={last} busy={busy} run={run} onTerminal={onTerminal} onInteraction={onInteraction} />}
        {!w.offline && session && error && <button class="btn quiet" onClick={onTerminal}>Open Terminal</button>}
        <span class="grow" />
        {uploading && <span class="small muted attaching" role="status"><span class="spin" /> Attaching…</span>}
        <button class="send" onClick={send} onMouseDown={(e: MouseEvent) => { if (document.activeElement === ta.current) e.preventDefault(); }}
          disabled={!canSend} aria-label={offlineQueue ? 'Queue message' : 'Send'} title={offlineQueue ? 'Queue message' : 'Send'}>↑</button>
      </div>
    </div>
  );
}

function Composer({ w, blocked, models, onTerminal, tms, onAsked, onAttachment }: any) {
  const draft = useComposeDraft(w, 'draft.' + w.id);
  const { text, paths } = draft.value;
  const setText = draft.setText;
  const [focus, setFocus] = useState(false);
  const [busy, run] = useAction();
  const [sending, setSending] = useState(false);
  const [cmds, setCmds] = useState<SlashCommand[]>(BUILTINS);
  const [st, setSt] = useState<{ model?: string; mode?: string }>({});
  const [pop, setPop] = useState<'' | 'model' | 'mode'>('');
  const [switching, setSwitching] = useState(false);
  const [other, setOther] = useState<string | null>(null);
  const [askInterrupt, setAskInterrupt] = useState(false);
  const [mPick, setMPick] = useState(0);
  const tap = useMemo(() => tapFocus(() => ta.current), []);
  // The text an @ list or / list was closed for with Esc.
  const [closedFor, setClosedFor] = useState<string | null>(null);
  const ta = useRef<HTMLTextAreaElement>(null);
  const disabled = blocked || !!w.offline || w.status === 'ended' || w.status === 'queued';
  const canAttach = !disabled && !busy;
  const { uploading, upload, alert } = useComposeUpload(w, canAttach, run, draft.add, onAttachment);
  const placeholder = blocked ? 'Waiting for your answer above' : w.offline ? `${w.node || 'That machine'} is offline`
    : w.status === 'ended' ? 'The agent ended. Resume it from the ⋯ menu.' : w.status === 'queued' ? 'Queued: press Start above to begin'
      : w.pair && !w.node ? `Ask anything. @${firstName(w.pair)} to ask ${profileOf(firstName(w.pair))}.`
        : 'Ask anything. Paste or drop a screenshot to attach it.';
  // "Reply to Dana" on a teammate's chat card fills the composer.
  useEffect(() => {
    const fill = (e: any) => {
      if (e.detail?.id !== w.id) return;
      setText(e.detail.text); setTimeout(() => { const el = ta.current; if (el) { el.focus({ preventScroll: true }); el.setSelectionRange(el.value.length, el.value.length); grow(); } });
    };
    window.addEventListener('lasagna:compose', fill);
    return () => window.removeEventListener('lasagna:compose', fill);
  }, [w.id]);

  const loadState = () => api(wpath(w.id) + '/mode').then((s: any) => setSt(s || {})).catch(() => {});
  useEffect(() => { setSt({}); api(wpath(w.id) + '/commands').then((c: any) => setCmds(Array.isArray(c) && c.length ? c : BUILTINS)).catch(() => setCmds(BUILTINS)); }, [w.id]);
  useEffect(() => { if (!w.offline && !switching) loadState(); }, [w.id, w.status]);

  const q = disabled || closedFor === text ? undefined : /^\/([^\s]*)$/.exec(text)?.[1];
  const slash = useSlashMenu(q, cmds, (command) => {
    setText('/' + command.name + ' ');
    setTimeout(() => ta.current?.focus());
  }, () => setClosedFor(text));
  // The @ list: teammates to ask, the pair first. Only this machine's
  // works can ask them.
  const mq = disabled || closedFor === text ? null : mentionQuery(text);
  const people = mentionsFor(mq, w, tms);
  useEffect(() => setMPick(0), [mq]);
  const mention = (t: any) => { setText('@' + firstName(t) + ' '); setClosedFor(null); setTimeout(() => ta.current?.focus({ preventScroll: true })); };

  const grow = () => { const el = ta.current; if (el) { el.style.height = 'auto'; el.style.height = Math.min(180, el.scrollHeight) + 'px'; } };
  useEffect(() => { if (text) grow(); }, []);
  const send = async () => {
    const sent = draft.get();
    const t = sent.text.trim();
    if ((!t && !sent.paths.length) || disabled || busy) return;
    // @Name goes to that teammate, not the agent.
    const to = w.node ? null : mentionRoute(t, w.pair?.login, tms || []);
    const command = /^\/([^\s]+)/.exec(t)?.[1];
    const keepAttachments = isNativeSlashCommand(t);
    if (to) {
      if (!to.question) { showToast('Type your question after @' + firstName({ login: to.login, name: (tms || []).find((x: any) => x.login === to.login)?.name })); return; }
      await run(async () => {
        setSending(true);
        try {
          const it = await askPair(w.id, messageWithAttachments(w, to.question, sent.paths), 'composer', to.login);
          draft.clear(sent);
          setTimeout(grow);
          onAsked?.(it);
        } finally { setSending(false); }
      });
      return;
    }
    await run(async () => {
      setSending(true);
      try {
        const message = messageWithAttachments(w, t, keepAttachments ? [] : sent.paths);
        await api(wpath(w.id) + '/send', { method: 'POST', body: { text: message, enter: true } });
        draft.clear(sent, keepAttachments);
        setTimeout(grow);
        // A command that opens its own screen (/model, /mcp, ...) shows up in
        // the terminal, so go there.
        if (command && cmds.find((c) => c.name === command)?.interactive) onTerminal();
      } finally { setSending(false); }
    });
  };
  const interrupt = () => api(wpath(w.id) + '/keys', { method: 'POST', body: { keys: ['Escape'] } }).catch(fail);
  // Switches the agent's model as `/model <id>` does.
  const setModel = async (alias: string) => {
    setPop('');
    try { await api(wpath(w.id) + '/send', { method: 'POST', body: { text: '/model ' + alias, enter: true } }); setTimeout(loadState, 1500); } catch (e) { fail(e); }
  };
  // Shift+Tab steps through Claude's modes: press once at a time and read
  // the screen after each press, until it shows the mode asked for.
  const setMode = async (target: string) => {
    setPop('');
    if (switching) return;
    setSwitching(true);
    try {
      const read = async () => ((await api(wpath(w.id) + '/mode')) || {}).mode || '';
      const start = await read();
      if (!start) throw new Error("Claude's mode can't be read while a dialog is up. Answer it first.");
      let now = start; let presses = 0;
      while (now !== target) {
        if (presses === 6 || (presses > 0 && now === start)) throw new Error(`Claude didn't offer ${modeLabel(target).toLowerCase()} mode. Its settings decide which modes Shift+Tab steps through.`);
        await api(wpath(w.id) + '/keys', { method: 'POST', body: { keys: ['BTab'] } });
        presses++;
        const from = now;
        for (let i = 0; i < 8; i++) { await new Promise((r) => setTimeout(r, 150)); now = await read(); if (now && now !== from) break; }
      }
    } catch (e) { fail(e); }
    setSwitching(false);
    loadState();
  };
  const statusLine = w.offline ? 'Offline' : working(w) ? 'Claude is working' : w.status === 'needs_input' ? 'Claude is waiting on you'
    : w.status === 'ended' ? 'Agent ended' : w.status === 'queued' ? 'Queued' : 'Claude is ready';
  const statusColor = w.offline || w.status === 'ended' ? 'var(--faint)' : working(w) ? 'var(--primary)' : w.status === 'needs_input' ? 'var(--warning)' : 'var(--success)';
  const modeKnown = !!st.mode;

  return (
    <div class={'surface composer' + (focus ? ' focus' : '')} style={disabled ? 'opacity:.7' : ''}
      onDragOver={(e: any) => e.preventDefault()} onDrop={(e: any) => { e.preventDefault(); upload([...(e.dataTransfer?.files || [])]); }}>
      {slash.menu}
      {people.length > 0 && <MentionList people={people} pair={w.pair?.login} pick={Math.min(mPick, people.length - 1)} onPick={mention} />}
      <label for="composer" class="sr">Message to the agent</label>
      <textarea id="composer" ref={ta} rows={2} value={text} placeholder={placeholder} disabled={disabled} readOnly={sending} enterkeyhint={isPhone() ? 'enter' : 'send'}
        onFocus={() => setFocus(true)} onBlur={() => setFocus(false)}
        {...tap}
        onInput={(e: any) => { setText(e.target.value); grow(); }}
        onPaste={(e: any) => { const f = [...(e.clipboardData?.files || [])]; if (f.length) { e.preventDefault(); upload(f as File[]); } }}
        onKeyDown={(e: any) => {
          if (composing(e) || slash.onKeyDown(e)) return;
          if (people.length) {
            const at = Math.min(mPick, people.length - 1);
            if (e.key === 'ArrowDown') { e.preventDefault(); setMPick((at + 1) % people.length); return; }
            if (e.key === 'ArrowUp') { e.preventDefault(); setMPick((at - 1 + people.length) % people.length); return; }
            if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey)) { e.preventDefault(); mention(people[at]); return; }
            if (e.key === 'Escape') { e.preventDefault(); setClosedFor(text); return; }
          }
          if (e.key === 'Escape' && !w.offline) {
            e.preventDefault();
            if (ls.get('interruptConfirmed') === '1') interrupt(); else setAskInterrupt(true);
            return;
          }
          if (e.key === 'Enter' && !e.shiftKey && !e.altKey && !isPhone()) { e.preventDefault(); send(); }
        }} />
      <ChatAttachments work={w} paths={paths} disabled={busy} onRemove={index => {
        draft.remove(index);
        ta.current?.focus({ preventScroll: true });
      }} />
      {alert}
      <div class="bar">
        <label class="icon attach-trigger" title="Attach an image or PDF (or paste or drop one)" style={!canAttach ? 'opacity:.5' : ''}>⌁
          <input type="file" accept={attachmentAccept} multiple class="sr" aria-label="Attach an image or PDF"
            disabled={!canAttach} onChange={(e: any) => { upload([...e.target.files]); e.target.value = ''; }} /></label>
        <ChipMenu label={<Fragment><span aria-hidden="true">◇</span><span class="model-label">{modelName(st.model)}</span></Fragment>} disabled={disabled} open={pop === 'model'}
          title={st.model ? `Model: ${st.model}. Choosing one sends /model.` : 'The model shows once the agent has answered.'}
          onToggle={() => setPop(pop === 'model' ? '' : 'model')} onClose={() => setPop('')}>
          {modelChoices(st.model, models).map(([id, label]) => (
            <button key={id} role="menuitemradio" aria-checked={isCurrentModel(id, st.model)} onClick={() => setModel(id)}>
              <span class="check">{isCurrentModel(id, st.model) ? '✓' : ''}</span>{label}</button>
          ))}
          <hr />
          <button role="menuitem" onClick={() => { setPop(''); setOther(''); }}><span class="check" />Other…</button>
        </ChipMenu>
        <ChipMenu label={<Fragment><span aria-hidden="true">{switching ? '…' : modeSymbol(st.mode)}</span><span class="model-label">{switching ? 'Switching…' : modeKnown ? modeLabel(st.mode) : 'Mode'}</span></Fragment>}
          disabled={disabled || !modeKnown || switching} open={pop === 'mode'}
          title={modeKnown ? 'Permission mode. Choosing one presses Shift+Tab until Claude shows it.' : "Claude's mode shows when its input box is on screen."}
          onToggle={() => setPop(pop === 'mode' ? '' : 'mode')} onClose={() => setPop('')}>
          {MODES.map(([m, l]) => (
            <button key={m} role="menuitemradio" aria-checked={st.mode === m} onClick={() => setMode(m)}><span class="check">{st.mode === m ? '✓' : ''}</span>{l}</button>
          ))}
        </ChipMenu>
        {(busy || uploading) && <span class="spin" />}
        {uploading && <span class="small muted attaching">Attaching…</span>}
        <span class="grow" />
        <span class="agent-st"><span class="dot" style={`background:${statusColor}`} /><span class="agent-st-t">{statusLine}</span></span>
        <button class="send" onClick={send} disabled={disabled || busy || (!text.trim() && !paths.length)} aria-label="Send" title="Send (Return)">↑</button>
      </div>
      {other !== null && (
        <Sheet title="Use another model" onClose={() => setOther(null)}>
          <form style="display:flex;flex-direction:column;gap:14px" onSubmit={(e: any) => { e.preventDefault(); const id = (other || '').trim(); setOther(null); if (id) setModel(id); }}>
            <h2>Use another model</h2>
            <input class="field" value={other} autoFocus placeholder="Model ID, e.g. claude-opus-5-5" aria-label="Model ID" onInput={(e: any) => setOther(e.target.value)} />
            <p class="small muted" style="margin:0">Lasagna sends /model with it. Claude Code says if your account can't use it.</p>
            <div class="acts"><button type="button" class="btn" onClick={() => setOther(null)}>Cancel</button><button class="btn primary" type="submit" disabled={!(other || '').trim()}>Use</button></div>
          </form>
        </Sheet>
      )}
      {askInterrupt && (
        <Sheet title="Interrupt the agent?" onClose={() => setAskInterrupt(false)}>
          <h2>Interrupt the agent?</h2>
          <p class="muted" style="margin:0">Esc stops what the agent is doing, as Esc does in the terminal.</p>
          <div class="acts">
            <button class="btn" onClick={() => setAskInterrupt(false)}>Cancel</button>
            <button class="btn primary" autoFocus onClick={() => { ls.set('interruptConfirmed', '1'); setAskInterrupt(false); interrupt(); }}>Interrupt</button>
          </div>
        </Sheet>
      )}
    </div>
  );
}

// ---- the terminal --------------------------------------------------------

const CHAR_W = 0.602, LINE_H = 1.2, FIT_FONT = 13;
const cssVar = (n: string) => getComputedStyle(document.documentElement).getPropertyValue(n).trim();
// The terminal's colours: the theme's, or the page's own with no theme known.
const termTheme = () => Look.xtermTheme() ||
  { background: cssVar('--card') || '#111113', foreground: cssVar('--text') || '#f4f4f5', cursor: cssVar('--text') || '#f4f4f5' };

function AgentTerm({ w, onResume }: { w: Work; onResume: (fresh?: boolean) => void }) {
  const box = useRef<HTMLDivElement>(null);
  // gone while it retries, failed once it has stopped retrying.
  const [state, setState] = useState<'connecting' | 'live' | 'gone' | 'failed'>('connecting');
  // Fitting is on by default on a phone, where the pane's own width can't be read.
  const [fit, setFit] = useState(ls.get('fit') ? ls.get('fit') === '1' : isPhone());
  const ws = useRef<WebSocket | null>(null);
  const term = useRef<any>(null);
  const size = useRef({ cols: 0, rows: 0 });
  const live = hasAgent(w);
  // Scrolled back through the pane's history (tmux copy mode), as the
  // last frame said.
  const [back, setBack] = useState(false);
  const backRef = useRef(false);
  const reconnect = useRef(() => {});

  // Read through a ref: the socket's open and the resize observer, set up
  // once per work, call the one sendFit and must see Fit as it is now.
  const fitRef = useRef(fit);
  fitRef.current = fit;
  const sendFit = useCallback(() => {
    const el = box.current; const s = ws.current;
    // A page temporarily hides the work pane. Don't resize the live PTY to zero.
    if (!el?.clientWidth || !el.clientHeight || !s || s.readyState !== 1) return;
    if (!fitRef.current) { s.send(JSON.stringify({ t: 'unfit' })); return; }
    const cols = Math.floor((el.clientWidth - 8) / (FIT_FONT * CHAR_W));
    const rows = Math.floor((el.clientHeight - 8) / (FIT_FONT * LINE_H));
    s.send(JSON.stringify({ t: 'fit', cols, rows }));
  }, []);

  const scale = () => {
    const el = box.current; const t = term.current;
    if (!el?.clientWidth || !el.clientHeight || !t || !size.current.cols) return;
    const fs = Math.max(6, Math.min(15, Math.floor(Math.min(
      (el.clientWidth - 8) / (size.current.cols * CHAR_W),
      (el.clientHeight - 8) / (size.current.rows * LINE_H)) * 10) / 10));
    if (t.options.fontSize !== fs) t.options.fontSize = fs;
  };

  useEffect(() => {
    if (!live || !box.current) return;
    const t = new Terminal({
      fontSize: FIT_FONT, fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace', scrollback: 0,
      theme: termTheme(),
      cursorBlink: false, allowTransparency: false,
    });
    term.current = t;
    t.open(box.current);
    t.onData((d: string) => ws.current?.readyState === 1 && ws.current.send(JSON.stringify({ t: 'input', data: d })));
    // The wheel scrolls the pane's history as tmux does, instead of
    // reaching the agent as mouse keys; one message per frame at most.
    const wheel = new WheelScroll((lines) => ws.current?.readyState === 1 && ws.current.send(JSON.stringify({ t: 'scroll', lines })));
    t.attachCustomWheelEventHandler((e: WheelEvent) => {
      wheel.add(e, (t.options.fontSize || FIT_FONT) * LINE_H, size.current.rows);
      return false;
    });
    // Esc while scrolled back goes back to live and isn't typed.
    t.attachCustomKeyEventHandler((e: KeyboardEvent) => {
      if (e.key !== 'Escape' || !backRef.current) return true;
      if (e.type === 'keydown' && ws.current?.readyState === 1) ws.current.send(JSON.stringify({ t: 'live' }));
      return false;
    });
    let stop = false; let timer: any; let tries = 0;
    const connect = () => {
      setState('connecting');
      const s = new WebSocket(wsURL(wpath(w.id) + '/screen'));
      ws.current = s;
      s.onopen = () => { setState('live'); tries = 0; sendFit(); };
      s.onmessage = (m) => {
        let f: any;
        try { f = JSON.parse(m.data); } catch { return; }
        if (!!f.scrolled !== backRef.current) { backRef.current = !!f.scrolled; setBack(!!f.scrolled); }
        if (f.cols !== size.current.cols || f.rows !== size.current.rows) {
          size.current = { cols: f.cols, rows: f.rows };
          t.resize(f.cols, f.rows);
          scale();
        }
        let out = '\x1b[?25l';
        (f.lines || []).forEach((l: string, i: number) => { out += `\x1b[${i + 1};1H\x1b[0m\x1b[2K` + l; });
        out += `\x1b[0m\x1b[${f.cy + 1};${f.cx + 1}H` + (f.scrolled ? '' : '\x1b[?25h');
        t.write(out);
      };
      s.onclose = () => {
        if (stop) return;
        if (tries++ < 20) { setState('gone'); timer = setTimeout(connect, Math.min(1000 * tries, 5000)); } else setState('failed');
      };
    };
    reconnect.current = () => { clearTimeout(timer); tries = 0; connect(); };
    connect();
    const ro = new ResizeObserver(() => { scale(); sendFit(); });
    ro.observe(box.current);
    const unlook = Look.subscribe(() => { t.options.theme = termTheme(); });
    return () => { unlook(); stop = true; clearTimeout(timer); ro.disconnect(); ws.current?.close(); ws.current = null; t.dispose(); term.current = null; size.current = { cols: 0, rows: 0 }; };
  }, [w.id, live]);

  useEffect(() => { sendFit(); }, [fit]);

  return (
    <Fragment>
      {live && <div class="term-tools">
        <span class="small muted grow">The agent's own terminal. Type straight into it.</span>
        <button class="chip" aria-pressed={fit} onClick={() => { ls.set('fit', fit ? '0' : '1'); setFit(!fit); }}
          title="Resize the agent's window to this screen while it is open here">{fit ? 'Fitted' : 'Fit'}</button>
      </div>}
      <div class="surface term-card">
        {live ? <div ref={box} class="box" aria-label="Agent terminal" /> : null}
        {live && back && <div class="term-back small">Scrolled back · type or press Esc to return</div>}
        {(!live || state === 'gone' || state === 'failed') && (
          <div class="term-empty">
            {w.status === 'queued' && <Fragment><p>Queued. Its agent starts when you start it.</p><button class="btn primary" onClick={() => api(wpath(w.id) + '/start', { method: 'POST' }).catch(fail)}>Start</button></Fragment>}
            {w.status === 'ended' && <Fragment>
              <p>The agent has ended.</p>
              {!isClaude(w) && <span class="small">{w.agent_session_id ? 'Resume the saved conversation or start fresh in this task.' : 'This task has no saved conversation ID. You can start a new conversation here.'}</span>}
              <button class="btn primary" onClick={() => onResume()}>{isClaude(w) || w.agent_session_id ? 'Resume' : 'Start fresh…'}</button>
              {!isClaude(w) && w.agent_session_id && <button class="btn quiet" onClick={() => onResume(true)}>Start fresh…</button>}
            </Fragment>}
            {w.status === 'completed' && <p>Completed {when(w.completed)}.</p>}
            {live && state === 'gone' && <p>The agent's terminal isn't reachable right now. Retrying…</p>}
            {live && state === 'failed' && <Fragment><p>The agent's terminal isn't reachable.</p><button class="btn primary" onClick={() => reconnect.current()}>Reconnect</button></Fragment>}
          </div>
        )}
      </div>
    </Fragment>
  );
}

// WheelScroll turns wheel and trackpad events into whole lines to scroll
// (negative is back), keeping the fraction a trackpad's small deltas leave,
// and hands them on at most once per animation frame.
class WheelScroll {
  private rest = 0;
  private pending = 0;
  private queued = false;
  constructor(private send: (lines: number) => void) {}
  add(e: WheelEvent, lineHeight: number, rows: number) {
    const unit = e.deltaMode === 1 ? 1 : e.deltaMode === 2 ? Math.max(rows, 1) : 1 / Math.max(lineHeight, 1);
    this.rest += e.deltaY * unit;
    const whole = Math.trunc(this.rest);
    if (!whole) return;
    this.rest -= whole;
    this.pending += whole;
    if (this.queued) return;
    this.queued = true;
    requestAnimationFrame(() => {
      this.queued = false;
      const n = this.pending;
      this.pending = 0;
      if (n) this.send(n);
    });
  }
}

const QUICK: [string, string][] = [['Esc', 'Escape'], ['Ctrl-C', 'C-c'], ['↑', 'Up'], ['↓', 'Down'], ['Tab', 'Tab'], ['⇧Tab', 'BTab'], ['Enter', 'Enter'], ['1', '1'], ['2', '2'], ['3', '3'], ['y', 'y'], ['n', 'n']];

function InputBar({ w }: { w: Work }) {
  const [text, setText] = useState('');
  const send = async () => {
    if (!text.trim()) return;
    try { await api(wpath(w.id) + '/send', { method: 'POST', body: { text, enter: true } }); setText(''); } catch (e) { fail(e); }
  };
  const key = (k: string) => api(wpath(w.id) + '/keys', { method: 'POST', body: { keys: [k] } }).catch(fail);
  return (
    <div class="inputbar">
      <div class="row" style="flex-wrap:nowrap;align-items:flex-end">
        <label for="say" class="sr">Message to the agent</label>
        <textarea id="say" class="field grow" rows={1} placeholder="Type into the terminal" value={text}
          onInput={(e: any) => { setText(e.target.value); e.target.style.height = 'auto'; e.target.style.height = e.target.scrollHeight + 'px'; }}
          onKeyDown={(e: any) => { if (e.key === 'Enter' && !e.shiftKey && !isPhone() && !composing(e)) { e.preventDefault(); send(); } }} />
        <button class="btn primary" onClick={send} disabled={!text.trim()}>Send</button>
      </div>
      <div class="keys" role="toolbar" aria-label="Keys">
        {QUICK.map(([l, k]) => <button key={k} onClick={() => key(k)} aria-label={'Send ' + l}>{l}</button>)}
      </div>
    </div>
  );
}

// ---- the header ----------------------------------------------------------

// The cloud build boxes a work can build on.
const buildBoxes = (machines: any[]) => machines.filter((m) => m.cloud);
const boxOf = (w: Work, machines: any[]) => (w.build_box ? buildBoxes(machines).find((m) => m.cloud.id === w.build_box.id) : undefined);

// A build box as a work names it.
const boxRef = (m: any) => ({ provider: m.cloud.provider, id: m.cloud.id, name: m.name });

// Moves a work's heavy commands to a build box, or back to this Mac.
function setBuildBox(w: Work, m: any) {
  return api(wpath(w.id), { method: 'PATCH', body: { build_box: m ? boxRef(m) : { provider: '', id: '' } } }).catch(fail);
}

// Uploads the ith file attached to a work. A pasted screenshot (the
// browser calls them all image.png) is named pasted-<i+1>.<type>.
function uploadAttachment(workId: string, f: File, i: number, draft = false): Promise<WorkAttachment> {
  const name = f.name && f.name !== 'image.png' ? f.name : `pasted-${i + 1}.${f.type.split('/')[1] || 'png'}`;
  return api(wpath(workId) + '/attachments?name=' + enc(name) + (draft ? '&draft=1' : ''), { method: 'POST', raw: f });
}

// Beside the Builds chip while the work's box runs its commands: a pulsing
// dot and "building" (or "waking" while it starts).
function BoxActivityPill({ a }: { a: any }) {
  return (
    <span class="pill-act" title={a.waking ? `Waking ${a.box} for a command` : `Running on ${a.box}`}>
      <span class="pulse" />{a.waking ? 'waking' : a.running > 1 ? `building · ${a.running}` : 'building'}
    </span>
  );
}

// The header's "Builds" chip: where the work's heavy commands run,
// switchable any time, with the ports forwarded from its box.
function BuildsChip({ w, machines, act, host }: any) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLSpanElement>(null);
  usePopover(ref, open, setOpen);
  const boxes = buildBoxes(machines);
  const current = boxOf(w, machines);
  const ports: any[] = current?.cloud?.sync?.ports || [];
  const on = !!w.build_box;
  return (
    <span class="builds" ref={ref} style="position:relative">
      <button class={'pill-builds' + (on ? ' on' : '')} onClick={() => setOpen(!open)} aria-haspopup="menu" aria-expanded={open} aria-label={`Builds: ${on ? boxTitle(w.build_box) : host}`} title="Where this task's builds and tests run">
        <span aria-hidden="true">{on ? '▤' : '▭'}</span><span class="builds-label">Builds: {on ? boxTitle(w.build_box) : host}</span>
        {ports.length > 0 && <span class="muted builds-label">· {ports.length} port{ports.length === 1 ? '' : 's'}</span>}
      </button>
      {on && act && (act.running > 0 || act.waking) && <BoxActivityPill a={act} />}
      {open && (
        <div class="pop" role="menu" style="top:calc(100% + 6px);min-width:220px">
          <div class="pop-h">Builds run on</div>
          <button role="menuitemradio" aria-checked={!on} onClick={() => { setOpen(false); if (on) setBuildBox(w, null); }}><span class="check">{!on ? '✓' : ''}</span>▭ {host}</button>
          {boxes.map((m) => (
            <button key={m.cloud.id} role="menuitemradio" aria-checked={w.build_box?.id === m.cloud.id}
              onClick={() => { setOpen(false); if (w.build_box?.id !== m.cloud.id) setBuildBox(w, m); }}>
              <span class="check">{w.build_box?.id === m.cloud.id ? '✓' : ''}</span>▤ {m.name}</button>
          ))}
          {ports.length > 0 && <Fragment>
            <hr /><div class="pop-h">Forwarded from {current?.name || 'the box'}</div>
            {ports.map((p) => (
              <a key={p.remote} role="menuitem" class="pop-a" href={`http://localhost:${p.local}`} target="_blank" rel="noopener" onClick={() => setOpen(false)}
                title={`Port ${p.remote} on the box, forwarded to the daemon's Mac`}>localhost:{p.local}{p.local === p.remote ? '' : `  (box :${p.remote})`}</a>
            ))}
          </Fragment>}
        </div>
      )}
    </span>
  );
}

// "Commit & PR" is for a work with a worktree here; a joined machine's
// works open theirs from there.
const canShip = (w: Work) => !w.node && !w.offline && (w.repos || []).some((r: any) => r.worktree);

// Whether the agent is in plan mode: its screen says so, or a plan waits
// for approval.
function usePlanMode(w: Work, prompt: any) {
  const [mode, setMode] = useState('');
  useEffect(() => {
    let gone = false;
    if (!isClaude(w) || w.node || !hasAgent(w)) { setMode(''); return; }
    api(wpath(w.id) + '/mode').then((s: any) => { if (!gone) setMode(s?.mode || ''); }).catch(() => {});
    return () => { gone = true; };
  }, [w.id, w.agent, w.status, w.status_detail]);
  return isClaude(w) && (mode === 'plan' || prompt?.kind === 'plan');
}

function Header({ w, machines, boxAct, host, shipping, term, setTerm, details, setDetails, onBack, onMenu, onShip, onMore, tms, sideHidden, onShowSide, prompt }: any) {
  const planMode = usePlanMode(w, prompt);
  const use = Use.useUse();
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(w.summary);
  useEffect(() => { setEditing(false); setDraft(w.summary); }, [w.id, w.summary]);
  const save = async () => {
    const s = draft.trim();
    if (!s || s === w.summary) { setEditing(false); return; }
    try { await api(wpath(w.id), { method: 'PATCH', body: { summary: s } }); setEditing(false); } catch (e) { fail(e); }
  };
  const first = repoNames(w)[0];
  const canEdit = !w.offline && w.status !== 'completed';
  const ship = canShip(w);
  return (
    <header class="head">
      <button class="icon back phone" onClick={onBack} aria-label="Back to tasks">‹</button>
      <button class="icon back menu-btn" onClick={onMenu} aria-label="Show tasks">☰</button>
      {sideHidden && <button class="icon side-show" onClick={onShowSide} title="Show sidebar" aria-label="Show sidebar">◧</button>}
      <div class="crumb">
        {first && <Fragment><Badge name={first} /><span class="repo">{repoLine(w)}</span><span class="faint slash-sep">/</span></Fragment>}
        {editing ? (
          <input value={draft} autoFocus onInput={(e: any) => setDraft(e.target.value)} onBlur={() => setEditing(false)}
            onKeyDown={(e: any) => { if (e.key === 'Enter') save(); if (e.key === 'Escape') setEditing(false); }} aria-label="Summary" />
        ) : (
          <span class="sum" title={canEdit ? 'Double-click to edit' : ''} onDblClick={() => canEdit && setEditing(true)}>{w.summary || w.id}</span>
        )}
        <span class="pill-agent">{agentName(w.agent)}</span>
        {w.node && <span class="pill-node" title={w.node}>▣ {w.node}</span>}
        {planMode && <span class="pill-plan" title="The agent plans before it writes code">Plan mode</span>}
        {isClaude(w) && w.workflows > 0 && <span class="faint small wf-count" title="Workflows that watch this task">{w.workflows} workflow{w.workflows === 1 ? '' : 's'}</span>}
      </div>
      {isClaude(w) && <TakeMenu w={w} tms={tms} />}
      {isClaude(w) && !w.node && (w.build_box || buildBoxes(machines).length > 0) && <BuildsChip w={w} machines={machines} act={boxAct} host={host} />}
      {isClaude(w) && !w.node && (w.repos || []).length > 0 && w.status !== 'completed' && Use.showsShip(use, w) && (
        <button class="btn quiet ship" aria-label={shipping ? "Waiting for OK" : "Commit & PR"} onClick={onShip} disabled={shipping || !ship}
          title={ship ? 'Commit, push and open a PR, after your OK' : "No worktree yet: the agent's first edit in a repo makes one"}>
          {shipping ? <Fragment><span class="spin" /> <span class="ship-label">Waiting for OK</span></Fragment> : <Fragment>⇡ <span class="ship-label">Commit &amp; PR</span></Fragment>}
        </button>
      )}
      {(hasNativeChat(w) || (isClaude(w) && (use.show.terminal || term))) && <span class="seg" role="group" aria-label="View">
        <button class={'icon' + (!term || w.offline ? ' on' : '')} onClick={() => setTerm(false)} title="Rich Text" aria-label="Rich Text" aria-pressed={!term || !!w.offline}>◱</button>
        <button class={'icon' + (term && !w.offline ? ' on' : '')} disabled={w.offline} onClick={() => setTerm(true)} title="Terminal" aria-label="Terminal" aria-pressed={term && !w.offline}>▣</button>
      </span>}
      {use.show.results && <button class={'icon' + (details ? ' on' : '')} onClick={() => setDetails(!details)} title="Details" aria-pressed={details}>◨</button>}
      <button class="icon" onClick={(e: any) => { const r = e.currentTarget.getBoundingClientRect(); onMore(r.right - 200, r.bottom + 4); }} title="More" aria-label="More">⋯</button>
    </header>
  );
}

// ---- details -------------------------------------------------------------

function glyph(p: any): [string, string] {
  const s = (p.state || '').toUpperCase();
  if (s === 'MERGED') return ['◆', 'c-merged'];
  if (s === 'CLOSED') return ['✕', 'c-faint'];
  if (p.draft) return ['◌', 'c-faint'];
  switch (p.ci) {
    case 'passing': return ['✓', 'c-success'];
    case 'failing': return ['✕', 'c-danger'];
    case 'pending': return ['●', 'c-warning'];
  }
  return ['·', 'c-faint'];
}

function Group({ title, children }: any) {
  return <div class="group"><h4>{title}</h4><div class="surface">{children}</div></div>;
}

// "Running": what the work runs at web addresses, named by its agent or
// found listening in its processes, each with whether it answers. Checked
// every ten seconds while shown; hidden when there is nothing.
function Running({ w }: { w: any }) {
  const [list, setList] = useState<any[]>([]);
  useEffect(() => {
    setList([]);
    let gone = false;
    const load = () => api(wpath(w.id) + '/servers').then((l: any) => { if (!gone) setList(l || []); }).catch(() => {});
    load();
    const t = setInterval(load, 10000);
    return () => { gone = true; clearInterval(t); };
  }, [w.id]);
  if (!list.length) return null;
  const remove = (key: string) => api(wpath(w.id) + '/servers?key=' + enc(key), { method: 'DELETE' }).then((l: any) => setList(l || [])).catch(fail);
  return (
    <Group title="Running">
      {list.map((s: any) => {
        const remoteLoopback = w.node && isLoopbackURL(s.url);
        const label = <>{s.name} <span class="small muted">{s.url}{s.up ? '' : ' · not running'}{w.node ? ' · on ' + w.node : ''}</span></>;
        return <div class="line" key={s.url}>
          <span class="dot" style={`background:${s.up ? 'var(--success)' : 'var(--faint)'};width:7px;height:7px;flex:none`} aria-label={s.up ? 'running' : 'not running'} />
          {remoteLoopback ? <span class="t grow" title={remoteLoopbackHint}>{label}</span> :
            <a class="t grow" href={safeHref(s.url)} target="_blank" rel="noopener noreferrer" style={`color:var(${s.up ? '--text' : '--muted'})`} title={s.url}>{label}</a>}
          <button class="icon" style="width:20px;height:20px" aria-label={'Copy ' + s.url} title="Copy URL" onClick={() => copyText(s.url, true)}>⧉</button>
          {!s.detected && !w.offline && <button class="icon" style="width:20px;height:20px" aria-label={'Remove ' + s.name} onClick={() => remove(s.url)}>×</button>}
        </div>;
      })}
    </Group>
  );
}

// A doc's mark: small marks drawn here in each service's colour (Claude
// artifacts, Confluence, Google Docs, Sheets and Slides), else a link.
function DocMark({ kind, url }: { kind: string; url: string }) {
  const svg = (body: any) => <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true" style="flex:none">{body}</svg>;
  if (kind === 'artifact') {
    const rays = Array.from({ length: 10 }, (_, i) => {
      const a = (i / 10) * 2 * Math.PI, r = i % 2 ? 4.2 : 5.7;
      return <line key={i} x1={6 + Math.cos(a) * 1.4} y1={6 + Math.sin(a) * 1.4} x2={6 + Math.cos(a) * r} y2={6 + Math.sin(a) * r} />;
    });
    return svg(<g stroke="#D97857" stroke-width="1.7" stroke-linecap="round">{rays}</g>);
  }
  if (kind === 'wiki') {
    return svg(<g fill="none" stroke="#176AD8" stroke-width="2.4" stroke-linecap="round">
      <path d="M1.2 4.6 Q5.4 0.6 10.8 2.4" /><path d="M10.8 7.4 Q6.6 11.4 1.2 9.6" /></g>);
  }
  if (kind === 'doc') {
    const sheet = url.includes('/spreadsheets/'), slide = url.includes('/presentation/');
    const fill = sheet ? '#0F9E59' : slide ? '#F4B400' : '#4285F4';
    const marks = slide ? <rect x="3.6" y="4.3" width="4.8" height="3.6" fill="none" />
      : sheet ? <g fill="none"><rect x="3.6" y="3.6" width="4.8" height="5" /><path d="M6 3.6v5M3.6 6.1h4.8" /></g>
      : <path d="M3.6 3.8h4.8M3.6 6h4.8M3.6 8.2h2.4" />;
    return svg(<g><rect x="1.3" y="0" width="9.4" height="12" rx="1.6" fill={fill} /><g stroke="#fff" stroke-width="1" stroke-linecap="round">{marks}</g></g>);
  }
  return <span class="faint" style="width:12px" aria-hidden="true">↗</span>;
}

function Details({ w, works, machines, host, diff, onPick, onLink, onDiff, tms }: any) {
  const id = w.id;
  const ro = !!w.offline;
  const done = w.status === 'completed' || ro;
  // The doc being renamed, by number; 0 is none.
  const [naming, setNaming] = useState(0);
  const rename = (n: number, title: string) => {
    setNaming(0);
    const l = (w.links || []).find((x: any) => x.n === n);
    if (l && title.trim() !== (l.title || '')) api(wpath(id) + '/links/' + n, { method: 'PATCH', body: { title: title.trim() } }).catch(fail);
  };
  const prsByRepo = useMemo(() => {
    const m = new Map<string, any[]>();
    // By the repo's short name, so a linked PR (owner/name) joins its
    // repo's group instead of making a second one.
    for (const p of allPRs(w)) { const k = prRepo(p) || 'linked'; m.set(k, [...(m.get(k) || []), p]); }
    return [...m.entries()];
  }, [w]);
  const parent = w.parent_id ? works.find((x: Work) => x.id === w.parent_id) : null;
  const children = works.filter((x: Work) => x.parent_id === w.id);
  const changed = (name: string) => diff?.repos?.find((r: any) => r.repo === name);
  const use = Use.useUse();
  return (
    <div class="details-body">
      {(w.tickets || []).length > 0 && <Group title="Tickets">
        {w.tickets.map((t: any) => (
          <div key={t.key}>
            <div class="line"><span class="faint">▭</span><a class="t" href={safeHref(t.url)} target="_blank" rel="noopener" style="font-weight:600;color:var(--text)">{t.key}</a>{t.status && <span class="tag">{t.status}</span>}</div>
            {t.title && <div class="small muted" style="padding-left:19px">{t.title}</div>}
          </div>
        ))}
      </Group>}
      {Use.showsRepos(use, w) && <Group title="Repos">
        {(w.repos || []).length === 0 && <span class="faint">None yet</span>}
        {(w.repos || []).map((r: any) => {
          const d = changed(r.name);
          return (
            <div key={r.name}>
              <div class="line"><Badge name={r.name} /><span class="t" style="font-weight:500">{r.name}</span></div>
              {r.branch && use.show.branches && <div class="line small muted" style="padding-left:23px"><span>⑂</span><span class="t mono">{r.branch}</span></div>}
              {d && (d.added || d.removed || d.uncommitted) ? (
                <button class="line small" style="padding-left:23px;border:0;background:none;cursor:pointer;color:inherit" onClick={onDiff}>
                  <span class="plus">+{d.added}</span><span class="minus">−{d.removed}</span>
                  {d.uncommitted > 0 && <span class="c-warning">{d.uncommitted} uncommitted</span>}
                  {d.unpushed > 0 && <span class="c-warning">{d.unpushed} unpushed</span>}
                </button>
              ) : null}
            </div>
          );
        })}
      </Group>}
      {w.output && <Group title="Standalone files"><div class="line"><span class="faint">▭</span><span class="t mono" title={w.output}>{w.output}</span></div></Group>}
      {isClaude(w) && <WhoReviews w={w} tms={tms} />}
      {prsByRepo.length > 0 && <Group title="Pull requests">
        {prsByRepo.map(([repo, prs]) => (
          <div key={repo} style="display:flex;flex-direction:column;gap:7px">
            <div class="small faint">{repo}</div>
            {prStacks(prs).map(({ pr: p, depth }) => { const [g, c] = glyph(p); return (
              <div class="line" key={p.url}>
                {depth > 0 && <span class={p.state === 'OPEN' ? 'muted' : 'faint'} style={`width:10px;margin-left:${(depth - 1) * 14}px`} aria-hidden="true">└</span>}
                <span class={c} style="width:12px">{g}</span>
                <a href={safeHref(p.url)} target="_blank" rel="noopener" style="font-weight:500;color:var(--text)">#{p.number}</a>
                <span class="t grow" style="color:var(--text2)">{p.title}</span>
                {!ro && <button class="icon rm" style="width:20px;height:20px" title={`Remove #${p.number} from this task (the PR itself stays)`} aria-label={'Remove #' + p.number + ' from this task'}
                  onClick={() => api(wpath(id) + '/linked-prs?url=' + enc(p.url), { method: 'DELETE' }).catch(fail)}>×</button>}</div>
            ); })}
          </div>
        ))}
      </Group>}
      {!ro && <Running w={w} />}
      <Group title="Docs">
        {(w.links || []).length === 0 && (w.attachments || []).length === 0 && <span class="faint">None yet</span>}
        {(w.links || []).map((l: any) => (
          <div class="line" key={l.n}>
            <DocMark kind={l.kind} url={l.url} />
            {naming === l.n ? <input class="field grow" style="padding:2px 6px" autoFocus defaultValue={l.title} aria-label="Name"
              onKeyDown={(e: any) => { if (e.key === 'Enter') rename(l.n, e.target.value); if (e.key === 'Escape') setNaming(0); }}
              onBlur={(e: any) => rename(l.n, e.target.value)} />
              : w.node && isLoopbackURL(l.url) ? <span class="t grow" title={remoteLoopbackHint}>{l.title || l.url}</span>
              : <a class="t grow" href={safeHref(l.url)} target="_blank" rel="noopener" style="color:var(--text)">{l.title || l.url}</a>}
            {!done && naming !== l.n && <button class="icon" style="width:20px;height:20px" aria-label={'Rename ' + (l.title || l.url)} title="Rename" onClick={() => setNaming(l.n)}>✎</button>}
            {!done && <button class="icon" style="width:20px;height:20px" aria-label={'Remove ' + (l.title || l.url)} onClick={() => api(wpath(id) + '/links/' + l.n, { method: 'DELETE' }).catch(fail)}>×</button>}
          </div>
        ))}
        {!ro && (w.attachments || []).length > 0 && <div class="thumbs">{w.attachments.map((a: any) => (
          <a key={a.n} href={wpath(id) + '/attachments/' + a.n} target="_blank" rel="noopener" title={a.name}>
            <img src={wpath(id) + '/attachments/' + a.n} alt={a.name} loading="lazy" /></a>
        ))}</div>}
        {!done && <button class="line" style="border:0;background:none;cursor:pointer;color:var(--muted);padding:0" onClick={onLink}><span style="width:12px">+</span>Add link</button>}
      </Group>
      <Group title="Run on"><div class="line"><span class={w.node ? 'c-node' : 'faint'}>{w.node ? '▣' : '▭'}</span>{w.node || host}{ro && <span class="tag">offline</span>}</div></Group>
      {w.build_box && <Group title="Builds run on">
        <div class="line"><span class="c-box" style="width:12px">▤</span>{boxTitle(w.build_box)}</div>
        {(boxOf(w, machines)?.cloud?.sync?.ports || []).map((p: any) => (
          <a key={p.remote} class="mono" href={`http://localhost:${p.local}`} target="_blank" rel="noopener" title={`Port ${p.remote} on the box`}>localhost:{p.local}</a>
        ))}
      </Group>}
      {(parent || children.length > 0 || w.parent_id) && <Group title="Related">
        {w.parent_id && <div class="line small">From: {parent ? <a href="#" onClick={(e: any) => { e.preventDefault(); onPick(parent.id); }}>{parent.summary}</a> : <span class="muted">{w.parent_id}</span>}</div>}
        {children.map((c: Work) => <div class="line small" key={c.id}>Led to: <a href="#" onClick={(e: any) => { e.preventDefault(); onPick(c.id); }}>{c.summary}</a></div>)}
      </Group>}
      {w.error && <div class="small c-danger">{w.error}</div>}
      <p class="small faint" style="margin:0 4px">Started {when(w.created)}{w.completed ? ' · completed ' + when(w.completed) : ''}</p>
    </div>
  );
}

// The right panel: the work's details and, while a teammate pairs on it,
// a tab for them (Details | Dana). Without a pair there's no tab bar. On a
// phone it is a sheet from the bottom, with a close button.
function RightPanel({ w, pairing, onPair, loadPair, tms, onClose, ...rest }: any) {
  const paired = isClaude(w) && !!w.pair && !w.node;
  const [tab, setTab] = useState<'details' | 'pair'>(() => (ls.get('rightTab.' + w.id) === 'pair' ? 'pair' : 'details'));
  useEffect(() => { setTab(ls.get('rightTab.' + w.id) === 'pair' ? 'pair' : 'details'); }, [w.id]);
  // Starting a pair from a menu shows their tab.
  useEffect(() => {
    const show = (e: any) => { if (e.detail === w.id) choose('pair'); };
    window.addEventListener('lasagna:show-pair', show);
    return () => window.removeEventListener('lasagna:show-pair', show);
  }, [w.id]);
  useEffect(() => { if (paired) loadPair(w.id); }, [w.id, paired, w.pair?.login]);
  const choose = (t: 'details' | 'pair') => { setTab(t); if (t === 'pair') ls.set('rightTab.' + w.id, t); else ls.del('rightTab.' + w.id); };
  const shown = paired ? tab : 'details';
  return (
    <aside class={'details' + (paired ? ' paired' : '')} aria-label="Task details">
      <div class="details-top">
        {paired ? <PairTabs w={w} tab={shown} setTab={choose} unread={shown === 'pair' ? 0 : unreadFor(w.id, pairing)} onPair={onPair} tms={tms} />
          : <span class="grow details-title">Details</span>}
        {onClose && <button class="icon details-close" onClick={onClose} aria-label="Close details" title="Close">×</button>}
      </div>
      {shown === 'pair' ? <PairTab w={w} p={pairing} onPair={onPair} /> : <Details w={w} tms={tms} {...rest} />}
    </aside>
  );
}

// ---- sheets --------------------------------------------------------------

function DiffSheet({ w, onClose }: any) {
  const [d, setD] = useState<any>(null);
  const [sel, setSel] = useState<[number, number]>([0, 0]);
  const load = () => api(wpath(w.id) + '/diff').then(setD).catch((e) => { fail(e); setD({ repos: [] }); });
  useEffect(() => { load(); }, [w.id]);
  const repos = d?.repos || [];
  const files = repos.reduce((n: number, r: any) => n + (r.files || []).length, 0);
  const add = repos.reduce((n: number, r: any) => n + (r.added || 0), 0), del = repos.reduce((n: number, r: any) => n + (r.removed || 0), 0);
  const f = repos[sel[0]]?.files?.[sel[1]];
  const stColor = (s: string) => (s === 'added' || s === 'A' || s === 'untracked' ? 'c-success' : s === 'deleted' || s === 'D' ? 'c-danger' : 'c-warning');
  const stLetter = (s: string) => (s ? s[0].toUpperCase() : 'M');
  return (
    <Sheet title="Changes" onClose={onClose} wide>
      <div class="diff-head">
        <h2>Changes</h2>
        {d && <span class="muted">{files} file{files === 1 ? '' : 's'}</span>}<span class="plus">+{add}</span><span class="minus">−{del}</span>
        <span class="grow" />
        <button class="icon" onClick={load} title="Reload">↻</button>
        <button class="btn" onClick={onClose}>Done</button>
      </div>
      {!d ? <div class="empty"><span class="spin" />Reading the changes…</div> : files === 0 ? (
        <div class="empty"><b>No changes</b>{repos.find((r: any) => r.error)?.error || 'This task hasn\'t changed any files yet.'}</div>
      ) : (
        <div class="diff-body">
          <div class="diff-files">
            {repos.map((r: any, ri: number) => (
              <div key={r.repo}>
                <div class="diff-repo">
                  <div class="line"><Badge name={r.repo} /><b>{r.repo}</b><span class="grow" /><span class="plus">+{r.added}</span><span class="minus">−{r.removed}</span></div>
                  <div class="small muted">{r.branch} → {r.base}</div>
                  {(r.uncommitted > 0 || r.unpushed > 0) && <div class="small c-warning">{[r.uncommitted ? r.uncommitted + ' uncommitted' : '', r.unpushed ? r.unpushed + ' unpushed' : ''].filter(Boolean).join(' · ')}</div>}
                </div>
                {(r.files || []).map((x: any, fi: number) => {
                  const parts = x.path.split('/');
                  return (
                    <button key={x.path} class={'diff-file' + (sel[0] === ri && sel[1] === fi ? ' on' : '')} onClick={() => setSel([ri, fi])}>
                      <span class={'st-l ' + stColor(x.status)}>{stLetter(x.status)}</span>
                      <span class="p"><div>{parts[parts.length - 1]}</div><div class="small muted">{parts.slice(0, -1).join('/')}</div></span>
                      <span class="small"><span class="plus">+{x.added}</span> <span class="minus">−{x.removed}</span></span>
                    </button>
                  );
                })}
              </div>
            ))}
          </div>
          <div class="diff-main">
            {f && <Fragment>
              <div class="diff-path"><span>{f.path}</span><span><span class="plus">+{f.added}</span> <span class="minus">−{f.removed}</span></span></div>
              {f.binary && <div class="empty">A binary file.</div>}
              {(f.hunks || []).map((hk: any, hi: number) => {
                let o = hk.old_start, n = hk.new_start;
                return (
                  <div key={hi}>
                    <div class="hunk-h">{hk.header}</div>
                    {(hk.lines || []).map((l: string, li: number) => {
                      const s = l[0]; const body = l.slice(1);
                      const cls = s === '+' ? 'add' : s === '-' ? 'del' : '';
                      const on = s === '+' ? '' : String(o++), nn = s === '-' ? '' : String(n++);
                      return <div key={li} class={'dl ' + cls}><span class="n">{on}</span><span class="n">{nn}</span><span class="s">{s === ' ' ? '' : s}</span><span>{body}</span></div>;
                    })}
                  </div>
                );
              })}
              {f.truncated && <div class="empty small">Cut short: the rest is in git.</div>}
            </Fragment>}
          </div>
        </div>
      )}
    </Sheet>
  );
}

function ShipSheet({ w, onClose, onShipping }: any) {
  const repos = (w.repos || []).filter((r: any) => r.worktree || r.branch);
  const [repo, setRepo] = useState(repos[0]?.name || '');
  const [d, setD] = useState<any>(null);
  const key = (w.tickets || [])[0]?.key;
  const [title, setTitle] = useState(key && !w.summary.includes(key) ? `${key} ${w.summary}` : w.summary);
  const [commit, setCommit] = useState(w.summary);
  const [body, setBody] = useState('');
  const [draft, setDraft] = useState(false);
  useEffect(() => { api(wpath(w.id) + '/diff').then(setD).catch(() => setD({ repos: [] })); }, [w.id]);
  const rd = d?.repos?.find((r: any) => r.repo === repo);
  const unc = rd?.uncommitted || 0;
  const go = () => {
    onClose();
    showToast('Opening the PR…');
    onShipping(true);
    api(wpath(w.id) + '/prs', { method: 'POST', body: { repo, title: title.trim(), body, draft, commit: unc ? commit.trim() : undefined } })
      .then((r: any) => showToast('Opened ' + (r?.url || 'the PR')))
      .catch(fail)
      .finally(() => onShipping(false));
  };
  return (
    <Sheet title="Commit & open a PR" onClose={onClose}>
      <h2>Commit &amp; open a PR</h2>
      {repos.length > 1 && <div class="row"><label class="lbl" for="sh-repo">Repo</label>
        <select id="sh-repo" class="field" style="width:auto" value={repo} onChange={(e: any) => setRepo(e.target.value)}>{repos.map((r: any) => <option key={r.name}>{r.name}</option>)}</select></div>}
      {repo && <div class="line"><Badge name={repo} /><b>{repo}</b><span class="muted mono">{repos.find((r: any) => r.name === repo)?.branch}</span><span class="grow" />
        {rd && <span class="small"><span class="plus">+{rd.added}</span> <span class="minus">−{rd.removed}</span> {unc > 0 && <span class="c-warning">{unc} uncommitted</span>}{rd.unpushed > 0 && <span class="c-warning"> · {rd.unpushed} unpushed</span>}</span>}</div>}
      <label class="lbl" for="sh-title">Title</label>
      <input id="sh-title" class="field" value={title} onInput={(e: any) => setTitle(e.target.value)} />
      {unc > 0 && <Fragment><label class="lbl" for="sh-commit">Commit message, for the {unc} uncommitted file{unc === 1 ? '' : 's'}</label>
        <input id="sh-commit" class="field" value={commit} onInput={(e: any) => setCommit(e.target.value)} /></Fragment>}
      <label class="lbl" for="sh-body">Description (optional)</label>
      <textarea id="sh-body" class="field" rows={4} value={body} onInput={(e: any) => setBody(e.target.value)} />
      <label class="row" style="font-size:14px"><input type="checkbox" checked={draft} onChange={(e: any) => setDraft(e.target.checked)} /> Open as a draft</label>
      <p class="small muted" style="margin:0">Lasagna asks for your OK on the task's approval card before it commits, pushes or opens anything. The card lists the files it will commit.</p>
      <div class="acts">
        <button class="btn" onClick={onClose}>Cancel</button>
        <button class="btn primary" disabled={!repo || !title.trim() || (unc > 0 && !commit.trim()) || !d} onClick={go}>Continue</button>
      </div>
    </Sheet>
  );
}

// A Run on choice with its room under it ("room for 3"). A machine with no
// room is dimmed but can still be picked.
function RoomChip({ hint, children }: any) {
  return (
    <span class="roomchip">
      <span style={hint.full ? 'opacity:.55' : ''}>{children}</span>
      {hint.text && <span class="small muted"><span class="dot" style={`background:${hint.color};width:5px;height:5px`} /> {hint.text}</span>}
    </span>
  );
}

// Whether a helper is allowed: an empty list allows all.
const helperAllowed = (name: string, list?: string[]) => !(list || []).length || (list || []).includes(name);

function NewWork({ nodes, machines, host, tms, onClose, onMade }: any) {
  const [summary, setSummary] = useState('');
  const [space, setSpace] = useState(ls.get('space'));
  const [files, setFiles] = useState<File[]>([]);
  const [over, setOver] = useState(false);
  const [busy, setBusy] = useState(false);
  const [node, setNode] = useState('');
  const [agent, setAgent] = useState('');
  const discovery = useAgents(node);
  const lead = selectedAgent(discovery.list, agent);
  const claude = lead?.id === 'claude';
  const [box, setBox] = useState('');
  const [helpers, setHelpers] = useState<any>(null);
  const [useHelpers, setUseHelpers] = useState(true);
  const [pair, setPair] = useState('');
  const use = Use.useUse();
  // Everyday work (Your Lasagna) has no Plan mode, pair, helpers, build
  // box or Jira space; an empty box starts a blank work in either mode.
  const everyday = use.mode === 'everyday';
  // Plan mode is the work's own: off for each new work.
  const [planMode, setPlanMode] = useState(false);
  const boxes = buildBoxes(machines);
  const hintFor = (name: string) => roomHint((name ? machines.find((m: any) => m.name === name) : machines.find((m: any) => m.this))?.stats);
  // The chosen machine's helpers; the switch starts at its default.
  useEffect(() => {
    let gone = false;
    setHelpers(null);
    if (!claude) return;
    api('/helpers' + (node ? '?node=' + enc(node) : '')).then((h: any) => { if (!gone) { setHelpers(h); setUseHelpers(!!h?.ready); } }).catch(() => {});
    return () => { gone = true; };
  }, [node, claude]);
  const brigade = (helpers?.tools || []).find((t: any) => t.name === 'brigade');
  const add = (list: FileList | File[] | null) => {
    const imgs = attachable([...(list || [])]);
    if (imgs.length) setFiles((cur) => [...cur, ...imgs]);
  };
  const keys = [...new Set((summary.match(/\b[A-Z][A-Z0-9]+-\d+\b/g) || []))];
  // Once the work is made, a failed upload or start is tried again on its
  // own: Create doesn't make a second work.
  const going = useRef(false);
  const made = useRef('');
  const uploaded = useRef(new Set<File>());
  const make = async (e: Event) => {
    e.preventDefault();
    if (going.current || (!made.current && (!lead || !agentReady(lead)))) return;
    going.current = true; setBusy(true);
    try {
      if (!made.current) {
        if (!everyday) ls.set('space', space.trim());
        const m = claude && !node && box ? boxes.find((x: any) => x.cloud.id === box) : null;
        const base = { summary: summary.trim(), hold: true, node: node || undefined, agent: discovery.legacy ? undefined : lead?.id };
        // Made held so the images are there before the agent starts.
        const w = await api('/works', { method: 'POST', body: everyday ? base : {
          ...base, jira_space: claude && !keys.length ? space.trim() || undefined : undefined,
          helpers: claude && brigade?.installed ? useHelpers : undefined,
          plan_mode: claude && planMode || undefined,
          pair: claude && !node && pair ? pair : undefined,
          build_box: m ? boxRef(m) : undefined,
          area: newWorkArea(),
        } });
        made.current = w.id;
      }
      for (const [i, f] of files.entries()) {
        if (uploaded.current.has(f)) continue;
        await uploadAttachment(made.current, f, i);
        uploaded.current.add(f);
      }
      await api(wpath(made.current) + '/start', { method: 'POST' });
      onMade(made.current);
    } catch (err) { fail(err); going.current = false; setBusy(false); }
  };
  const names = (helpers?.roster || []).map((a: any) => a.name).filter((n: string) => helperAllowed(n, helpers?.allowed));
  const online = nodes.filter((n: any) => n.connected);
  const chooseNode = (name: string) => { if (name !== node) { setNode(name); setAgent(''); } };
  return (
    <Sheet title="New task" onClose={onClose}>
      <form onSubmit={make} style="display:flex;flex-direction:column;gap:12px">
        <h2><Mark /> New task</h2>
        <label for="nw-sum" class="sr">What do you need?</label>
        <textarea id="nw-sum" class={'field' + (over ? ' over' : '')} rows={5} value={summary} autoFocus enterkeyhint="go"
          placeholder="What do you need? Describe it, or leave it empty and just start."
          onInput={(e: any) => setSummary(e.target.value)}
          onKeyDown={(e: any) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) make(e); }}
          onPaste={(e: any) => add(e.clipboardData?.files)}
          onDragOver={(e: any) => { e.preventDefault(); setOver(true); }} onDragLeave={() => setOver(false)}
          onDrop={(e: any) => { e.preventDefault(); setOver(false); add(e.dataTransfer?.files); }} />
        {(files.length > 0 || keys.length > 0) && <div class="chips">
          {files.map((f, i) => <span key={i} class="tag" style="margin:0">⎘ {f.name}
            <button type="button" class="icon" style="width:18px;height:18px" aria-label={'Remove ' + f.name} onClick={() => setFiles(files.filter((_, j) => j !== i))}>×</button></span>)}
          {keys.map((k) => <span key={k} class="tag" style="margin:0">▭ {k}</span>)}
        </div>}
        {use.kinds?.length > 0 && <div class="chips" role="group" aria-label="Kind of task">
          {use.kinds.map((k) => <button type="button" key={k.label} class={summary.startsWith(k.prompt) ? 'on' : ''}
            onClick={() => { setSummary(Use.startWith(k, summary, use.kinds)); document.getElementById('nw-sum')?.focus(); }}>{k.label}</button>)}
        </div>}
        {online.length > 0 && <div style="display:flex;flex-direction:column;gap:6px">
          <span class="lbl">Run on</span>
          <div class="chips">
            <RoomChip hint={hintFor('')}><button type="button" class={node === '' ? 'on' : ''} disabled={busy || !!made.current} onClick={() => chooseNode('')}>▭ {host}</button></RoomChip>
            {online.map((n: any) => <RoomChip key={n.id} hint={hintFor(n.name)}><button type="button" class={node === n.name ? 'on' : ''} disabled={busy || !!made.current} onClick={() => chooseNode(n.name)}>▣ {n.name}</button></RoomChip>)}
          </div>
        </div>}
        <AgentPicker discovery={discovery} value={agent} onChange={setAgent} disabled={busy || !!made.current} machine={node || host.toLowerCase()} />
        {!everyday && claude && brigade?.installed && (
          <div class="helpers-t">
            <span class="c-primary" aria-hidden="true">✦</span>
            <span class="grow"><div style="font-weight:500;font-size:13px">Helpers</div>
              <div class="small muted">{names.length ? 'Claude can hand tasks to ' + names.join(', ') : 'Other models through brigade'}</div></span>
            <Switch on={useHelpers} label="Helpers" onChange={setUseHelpers} />
          </div>
        )}
        {!everyday && claude && <div class="helpers-t">
          <span class="grow"><div style="font-weight:600;font-size:13px">Plan mode</div>
            <div class="small muted">The agent starts in plan mode and shows you a plan before writing any code.</div></span>
          <Switch on={planMode} label="Plan mode" onChange={setPlanMode} />
        </div>}
        {!everyday && claude && !node && pairPeople(tms).length > 0 && <PairPicker tms={tms} login={pair} setLogin={setPair} />}
        <details open={!everyday && claude && !!space}>
          <summary class="small muted" style="cursor:pointer">More options</summary>
          <div style="display:flex;flex-direction:column;gap:10px;margin-top:8px">
            <div style="display:flex;flex-direction:column;gap:4px">
              <span class="lbl">Save in</span>
              {node ? <span class="small muted">On {node}, in its own Lasagna folder.</span> : <Fragment>
                <span class="mono small">{use.folder}</span>
                <span class="small muted">Each task gets a folder here, named for it, the first time it saves something. Change it in Settings › Workspace.</span>
              </Fragment>}
            </div>
            {!everyday && claude && !node && boxes.length > 0 && <div style="display:flex;flex-direction:column;gap:6px">
              <span class="lbl">Builds run on</span>
              <div class="chips">
                <button type="button" class={box === '' ? 'on' : ''} onClick={() => setBox('')}>▭ {host}</button>
                {boxes.map((m: any) => <button type="button" key={m.cloud.id} class={box === m.cloud.id ? 'on' : ''} onClick={() => setBox(m.cloud.id)}>▤ {m.name}</button>)}
              </div>
              <span class="small faint">{box ? 'Claude stays here; builds and tests run on the box, which wakes when needed.' : 'Claude runs everything here.'}</span>
            </div>}
            {!everyday && claude && keys.length === 0 && <Fragment>
              <label for="nw-space" class="sr">Jira space</label>
              <input id="nw-space" class="field" value={space} onInput={(e: any) => setSpace(e.target.value.toUpperCase())} placeholder="Jira space for a new ticket (optional)" autocapitalize="characters" />
            </Fragment>}
          </div>
        </details>
        <div class="acts">
          <button type="button" class="btn" onClick={onClose}>Cancel</button>
          <button class="btn primary" type="submit" disabled={busy || (!made.current && !agentReady(lead))}>{busy ? 'Starting…' : made.current ? 'Try again' : 'Start'}</button>
        </div>
      </form>
    </Sheet>
  );
}

function AddLink({ w, onClose }: any) {
  const [url, setUrl] = useState('');
  const [title, setTitle] = useState('');
  const save = async (e: Event) => {
    e.preventDefault();
    try { await api(wpath(w.id) + '/links', { method: 'POST', body: { url: url.trim(), title: title.trim() || undefined } }); onClose(); } catch (err) { fail(err); }
  };
  return (
    <Sheet title="Add a link" onClose={onClose}>
      <form onSubmit={save} style="display:flex;flex-direction:column;gap:14px">
        <h2>Add a link</h2>
        <input class="field" type="url" value={url} placeholder="https://…" onInput={(e: any) => setUrl(e.target.value)} autoFocus required aria-label="URL" />
        <input class="field" value={title} placeholder="Title (optional)" onInput={(e: any) => setTitle(e.target.value)} aria-label="Title" />
        <div class="acts">
          <button type="button" class="btn" onClick={onClose}>Cancel</button>
          <button class="btn primary" type="submit" disabled={!url.trim()}>Add</button>
        </div>
      </form>
    </Sheet>
  );
}

function EditSummary({ w, onClose }: any) {
  const [s, setS] = useState(w.summary);
  const save = async (e: Event) => {
    e.preventDefault();
    try { await api(wpath(w.id), { method: 'PATCH', body: { summary: s.trim() } }); onClose(); } catch (err) { fail(err); }
  };
  return (
    <Sheet title="Edit summary" onClose={onClose}>
      <form onSubmit={save} style="display:flex;flex-direction:column;gap:14px">
        <h2>Edit summary</h2>
        <input class="field" value={s} onInput={(e: any) => setS(e.target.value)} autoFocus aria-label="Summary" />
        <div class="acts"><button type="button" class="btn" onClick={onClose}>Cancel</button><button class="btn primary" type="submit" disabled={!s.trim()}>Save</button></div>
      </form>
    </Sheet>
  );
}

// Completing asks first, says what goes, and is refused when a worktree
// holds work saved nowhere else, unless the user discards it.
const fileSize = (b: number) => (b < 1024 ? b + ' B' : b < 1048576 ? (b / 1024).toFixed(0) + ' KB' : (b / 1048576).toFixed(1) + ' MB');

function Complete({ w, onClose }: any) {
  const [unsaved, setUnsaved] = useState<any[] | null>(null);
  const [busy, run] = useAction();
  useEffect(() => { api(wpath(w.id) + '/unsaved').then((u: any) => setUnsaved(u || [])).catch(() => setUnsaved([])); }, [w.id]);
  // The work's files (null while loading): all kept unless ticked
  // for the Trash.
  const [files, setFiles] = useState<any[] | null>(null);
  const [trash, setTrash] = useState<string[]>([]);
  useEffect(() => { api(wpath(w.id) + '/output/files').then((f: any) => setFiles(f || [])).catch(() => setFiles([])); }, [w.id]);
  const use = Use.useUse();
  const tick = (name: string, on: boolean) => setTrash((t) => (on ? [...t, name] : t.filter((x) => x !== name)));
  const go = (discard: boolean) => run(async () => {
    const body: any = discard ? { discard: true } : {};
    if (trash.length) body.trash = trash;
    try { await api(wpath(w.id) + '/complete', { method: 'POST', body }); showToast('Completed'); onClose(); }
    catch (e: any) { if (e.status === 409 && e.json?.unsaved) setUnsaved(e.json.unsaved); else throw e; }
  });
  return (
    <Sheet title="Complete this task?" onClose={onClose}>
      <h2>Complete this task?</h2>
      <div style="color:var(--text2)">{w.summary}</div>
      {(w.repos || []).length > 0 && (
        <div class="surface" style="padding:12px;display:flex;flex-direction:column;gap:8px;font-size:13px;background:var(--canvas)">
          <span class="small muted">The agent stops, and these go:</span>
          {(w.repos || []).map((r: any) => <div class="line" key={r.name}><Badge name={r.name} /><span>{r.name} worktree</span>{r.branch && <span class="mono muted t">{r.branch}</span>}</div>)}
        </div>
      )}
      {files && files.length === 0 && <div style="color:var(--text2);font-size:13px">Nothing was saved by this task, so nothing is removed.</div>}
      {files && files.length > 0 && (
        <div class="surface" style="padding:12px;display:flex;flex-direction:column;gap:6px;font-size:13px;background:var(--canvas)">
          <span class="small muted">Files from this task</span>
          <span class="small muted">{w.output ? <>Kept in <span class="mono">{w.output}</span></> : <>Kept in a new folder in <span class="mono">{use.folder}</span></>}</span>
          {files.slice(0, 12).map((f: any) => (
            <label class="line" key={f.name} style="cursor:pointer">
              <input type="checkbox" checked={trash.includes(f.name)} onChange={(e: any) => tick(f.name, e.target.checked)} />
              <span class="t">{f.dir ? '▢ ' : ''}{f.name}</span><span class="grow" />
              <span class="small muted">{fileSize(f.size)}</span><span class="small faint">{ago(f.modified)}</span>
            </label>
          ))}
          {files.length > 12 && <span class="small muted">and {files.length - 12} more, kept</span>}
          <span class={'small ' + (trash.length ? 'c-warning' : 'muted')}>{trash.length ? 'Ticked files go to the Trash, where you can put them back. The rest is kept.' : 'Everything here is kept. Tick files to move them to the Trash.'}</span>
        </div>
      )}
      <span class="small muted">Its summary, tickets, PRs and docs stay in History.</span>
      {unsaved && unsaved.length > 0 && (
        <div style="background:color-mix(in srgb, var(--warning) 9%, transparent);border-radius:12px;padding:12px;display:flex;flex-direction:column;gap:6px">
          <b class="c-warning" style="font-size:13px">Not completed: this holds work saved nowhere else</b>
          {unsaved.map((u: any, i: number) => <div key={i} class="small" style="color:var(--text2)">{u.repo} ({u.branch}): {u.reason}</div>)}
          <span class="small c-danger">Discarding throws this work away for good.</span>
        </div>
      )}
      <div class="acts">
        <button class="btn" onClick={onClose}>Cancel</button>
        {unsaved && unsaved.length > 0 ? <button class="btn danger" disabled={busy} onClick={() => go(true)}>Discard and complete</button>
          : <button class="btn primary" disabled={busy || unsaved === null} onClick={() => go(false)}>{trash.length ? `Complete and move ${trash.length} to Trash` : 'Complete'}</button>}
      </div>
    </Sheet>
  );
}

// Moving a work to another Lasagna machine: its branches are pushed, it's
// made again there on the same branches with a fresh agent, and this copy
// is completed with its folder kept. Uncommitted changes stop it. First
// the daemon says what would stop it: a branch the target already has with
// commits never pushed is shown with its log, and may be replaced (its
// commits kept on a backup branch there).
function MoveSheet({ w, to, label, onClose, onMoved }: any) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [conflicts, setConflicts] = useState<any[] | null>(null);
  // Why the check failed: Move isn't offered until one succeeds.
  const [checkErr, setCheckErr] = useState('');
  const [done, setDone] = useState<any>(null);
  const check = () => {
    setCheckErr('');
    return api(wpath(w.id) + '/move/check', { method: 'POST', body: { machine: to } })
      .then((c: any) => setConflicts(c?.conflicts || []))
      .catch((e: any) => { setConflicts(null); setCheckErr(e.message || String(e)); });
  };
  useEffect(() => { check(); }, [w.id, to]);
  const blocked = (conflicts || []).some((c) => c.blocker);
  const go = async (replace: boolean) => {
    setBusy(true); setError('');
    try {
      const moved = await api(wpath(w.id) + '/move', { method: 'POST', body: { machine: to, replace } });
      showToast('Moved to ' + label);
      // Replaced branches: say where their commits are kept before closing.
      if (moved?.backups?.length) setDone(moved);
      else if (moved?.id) onMoved(moved.id); else onClose();
    } catch (e: any) { setError(e.message || String(e)); check(); }
    setBusy(false);
  };
  const n = (c: any) => c.unpushed === 1 ? '1 commit that was' : c.unpushed + ' commits that were';
  if (done) return (
    <Sheet title={'Moved to ' + label} onClose={() => onMoved(done.id)} cls="move-sheet">
      <h2>Moved to {label}</h2>
      <span>The commits of the branches it replaced are kept on {label}, on these local branches:</span>
      <pre class="mono surface" style="margin:0;padding:8px;background:var(--canvas);white-space:pre-wrap;overflow-wrap:anywhere">{done.backups.map((b: any) => b.backup + '  (' + b.repo + ')').join('\n')}</pre>
      <div class="acts"><button class="btn primary" onClick={() => onMoved(done.id)}>Done</button></div>
    </Sheet>
  );
  return (
    <Sheet title={'Move to ' + label + '?'} onClose={onClose} cls="move-sheet">
      <h2>Move to {label}?</h2>
      <div style="color:var(--text2)">{w.summary}</div>
      <div class="surface" style="padding:12px;display:flex;flex-direction:column;gap:8px;font-size:13px;background:var(--canvas)">
        {(w.repos || []).map((r: any) => <div class="line" key={r.name}><Badge name={r.name} /><span>{r.name}</span>{r.branch && <span class="mono muted t">{r.branch}</span>}</div>)}
        <span class="small muted">Its branches are pushed, then it's made again on {label} on the same branches, with its tickets, links, pin and build box, and a fresh agent told that it carries on. This copy is completed; its folder and worktrees stay where they are.</span>
      </div>
      {(conflicts || []).map((c: any) => (
        <div key={c.repo + c.branch} style="display:flex;flex-direction:column;gap:6px">
          <span><span class="c-warning">⚠</span> {label} already has its own <span class="mono">{c.branch}</span> branch in {c.repo}, with {n(c)} never pushed</span>
          {c.log?.length > 0 && <pre class="mono surface" style="margin:0;padding:8px;background:var(--canvas);white-space:pre-wrap;overflow-wrap:anywhere">{c.log.join('\n')}{c.unpushed > c.log.length ? '\nand ' + (c.unpushed - c.log.length) + ' more' : ''}</pre>}
          {c.blocker && <span class="small c-danger" style="overflow-wrap:anywhere">It can't be replaced: {c.blocker}.</span>}
        </div>
      ))}
      {conflicts && conflicts.length > 0 && !blocked
        ? <span class="small muted">{conflicts.length === 1 ? 'Those commits are kept on a backup branch, lasagna/backup/' + conflicts[0].branch + '-…' : 'Those commits are kept on backup branches: ' + conflicts.map((c) => 'lasagna/backup/' + c.branch + '-…').join(', ')}</span>
        : (!conflicts || conflicts.length === 0) && <span class="small muted">Uncommitted changes stop the move: commit them first.</span>}
      {error && <div class="small c-danger" style="overflow-wrap:anywhere">{error}</div>}
      {checkErr && <div class="small c-danger" style="overflow-wrap:anywhere">Couldn't check what would stop the move: {checkErr}</div>}
      <div class="acts">
        <button class="btn" onClick={onClose}>Cancel</button>
        {checkErr ? <button class="btn primary" onClick={check}>Check again</button> : conflicts && conflicts.length > 0
          ? <button class="btn primary" disabled={busy || blocked} onClick={() => go(true)}>{busy ? 'Moving…' : conflicts.length === 1 ? 'Replace branch and move' : 'Replace branches and move'}</button>
          : <button class="btn primary" disabled={busy || conflicts === null} onClick={() => go(false)}>{busy ? 'Moving…' : conflicts === null ? 'Checking…' : 'Move'}</button>}
      </div>
    </Sheet>
  );
}

// Completed work has no live session. Keep its history out of the active
// chat store and never route a transcript request to a sleeping machine.
function CompletedDetail({ w }: { w: Work }) {
  const remote = !!w.node || w.id.includes(':');
  const terminalOnly = w.agent === 'agy';
  const [items, setItems] = useState<Item[]>([]);
  const [cursor, setCursor] = useState('');
  const [busy, setBusy] = useState(true);
  const [failed, setFailed] = useState(false);
  const [request, setRequest] = useState(0);
  useEffect(() => {
    if (remote || terminalOnly) return;
    let closed = false;
    setBusy(true);
    setFailed(false);
    api(wpath(w.id) + '/chat?limit=100' + (cursor ? '&after=' + enc(cursor) : '')).then(page => {
      if (closed) return;
      setItems(current => [...(page.items || []), ...current]);
      setCursor(page.cursor === cursor ? '' : page.cursor || '');
    }).catch(error => {
      if (!closed && (cursor || ![404, 409].includes(error.status))) setFailed(true);
    }).finally(() => { if (!closed) setBusy(false); });
    return () => { closed = true; };
  }, [request]);

  const links = [
    ...allPRs(w).map(p => ({ url: p.url, label: [p.repo, '#' + p.number, p.title].filter(Boolean).join(' ') })),
    ...(w.tickets || []).map((t: any) => ({ url: t.url, label: [t.key, t.title].filter(Boolean).join(' ') })),
    ...(w.links || []).map((l: any) => ({ url: l.url, label: l.title || l.url })),
  ];
  const info = [agentName(w.agent), w.node, repoNames(w).join(', '), w.completed > 0 && new Date(w.completed * 1000).toLocaleDateString()];
  return (
    <article class="completed-detail">
      <div>
        <h2>{w.summary || w.id}</h2>
        <div class="small muted">{info.filter(Boolean).join(' · ')}</div>
      </div>
      {links.length > 0 && <div class="surface completed-links">{links.map(({ url, label }, i) =>
        safeHref(url) ? <a key={i} href={safeHref(url)} target="_blank" rel="noopener">{label} ↗</a> : <span key={i}>{label}</span>
      )}</div>}
      <h3>Saved conversation</h3>
      {remote ? <div class="muted">This conversation is stored on the machine that ran the task.</div>
        : terminalOnly ? <div class="muted">Antigravity runs in Terminal only. There’s no saved conversation to display.</div>
        : busy ? <div role="status"><span class="spin" /> Loading messages…</div>
        : failed ? <div role="alert">Couldn’t load messages. <button class="btn" onClick={() => setRequest(n => n + 1)}>Retry</button></div>
        : cursor ? <button class="btn" onClick={() => setRequest(n => n + 1)}>Load older messages</button>
        : !items.length && <div class="muted">No saved conversation for this task.</div>}
      {items.map(it => {
        // Live action cards would offer controls for work that's finished.
        const record = it.workflow ? [it.workflow.rule_name, it.workflow.why, ...(it.workflow.plan || []), ...(it.workflow.did || []), it.workflow.error]
          : it.pair ? [it.pair.display, it.pair.question, it.pair.say, it.pair.error]
          : it.prereview ? [it.prereview.display, it.prereview.on, ...(it.prereview.findings || []).map((f: any) => f.say), it.prereview.error]
          : it.kind === 'question' ? [it.prompt, ...(it.options || [])] : null;
        return record ? <div key={it.id} class="surface completed-record">{record.filter(Boolean).join('\n')}</div>
          : <Fragment key={it.id}>
            <ChatItem it={it} now={w.completed} bx={{ work: w.id }} nativeTools={w.agent === 'codex' || w.agent === 'muse'}
              w={it.kind === 'user' ? w : undefined} />
            <ChatArtifacts work={w.id} artifacts={it.artifacts} />
          </Fragment>;
      })}
    </article>
  );
}

function History({ onClose }: any) {
  const [list, setList] = useState<Work[] | null>(null);
  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<'all' | 'pr' | 'ticket' | 'unlinked'>('all');
  const [error, setError] = useState('');
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let closed = false;
    api('/works?status=completed').then((works: Work[] | null) => {
      if (!closed) setList([...(works || [])].sort((a, b) => (b.completed || 0) - (a.completed || 0)));
    }).catch(() => {
      if (!closed) setError('Could not load completed tasks.');
    });
    return () => { closed = true; };
  }, [attempt]);

  const matches = useMemo(() => query.trim().split(/\s+/).reduce(matchWorks, list || []), [query, list]);
  const filters = [
    { id: 'all', label: 'All', works: matches },
    { id: 'pr', label: 'Has PR', works: matches.filter((w) => allPRs(w).length > 0) },
    { id: 'ticket', label: 'Has ticket', works: matches.filter((w) => (w.tickets || []).length > 0) },
    { id: 'unlinked', label: 'No links', works: matches.filter((w) => !allPRs(w).length && !w.tickets?.length && !w.links?.length) },
  ] as const;
  const shown = filters.find((choice) => choice.id === filter)?.works || [];
  const [selected, select] = useState<Work | null>(null);
  const returnTo = useRef('');
  const open = (work: Work) => { returnTo.current = work.id; select(work); };
  // Restore focus before paint so a later click in Search keeps the caret.
  useLayoutEffect(() => {
    if (!selected && returnTo.current) document.getElementById('completed-' + returnTo.current)?.focus();
  }, [selected]);
  if (selected) {
    const back = () => select(null);
    return <WorkspacePage title="Task details" backLabel="Back to Completed" onClose={back} key="detail">
      <CompletedDetail w={selected} />
    </WorkspacePage>;
  }
  return (
    <WorkspacePage title="Completed" onClose={onClose} key="list" cls="history-page"
      search={{ placeholder: 'Search completed', value: query, change: setQuery, submit: () => { if (shown.length) open(shown[0]); } }}>
      <div class="completed-history">
        <div class="completed-filters" role="group" aria-label="Completed task filters">
          {filters.map((choice) => (
            <button key={choice.id} type="button" class="btn quiet" aria-pressed={filter === choice.id} onClick={() => setFilter(choice.id)}>
              {choice.label}{list && <span class="completed-count">{choice.works.length}</span>}
            </button>
          ))}
        </div>
        <div class="completed-results">
          <div class="completed-heading">
            <h2>Completed</h2>
            <div class="muted">Browse completed tasks, saved conversations, and links.</div>
          </div>
          {error ? (
            <div class="empty" role="status">
              <b>{error}</b>
              <button type="button" class="btn" onClick={() => { setError(''); setAttempt((n) => n + 1); }}>Retry</button>
            </div>
          ) : !list ? (
            <div class="empty" role="status"><span class="spin" />Loading completed tasks…</div>
          ) : list.length === 0 ? (
            <div class="empty"><b>Nothing completed yet</b>Completed tasks show here with their tickets and PRs.</div>
          ) : shown.length === 0 ? (
            <div class="empty"><b>No matching tasks</b></div>
          ) : (
            <ul class="completed-list">
              {shown.map(w => {
                const meta = [repoLine(w), ...(w.tickets || []).slice(0, 2).map((t: any) => t.key), ...allPRs(w).slice(0, 3).map(p => '#' + p.number)]
                  .filter(Boolean).join(' · ');
                return <li key={w.id}>
                  <button id={'completed-' + w.id} class="completed-row surface" onClick={() => open(w)}>
                    <span class="completed-item">
                      <span class="completed-meta small muted">
                        <span class="pref-agent-swatch" data-agent={w.agent || 'claude'} aria-hidden="true" />
                        {agentName(w.agent)}
                        {w.completed > 0 && <time>{new Date(w.completed * 1000).toLocaleDateString()}</time>}
                      </span>
                      <span class="completed-summary">{w.summary || w.id}</span>
                      {meta && <span class="small muted">{meta}</span>}
                    </span>
                    <span aria-hidden="true" class="muted">›</span>
                  </button>
                </li>;
              })}
            </ul>
          )}
        </div>
      </div>
    </WorkspacePage>
  );
}

// ---- moving around ---------------------------------------------------------

// The quick switcher (⌘K, Ctrl+K elsewhere): every open work by summary,
// ticket, repo or PR. Up and down move, Return opens, Esc closes.
function Switcher({ works, onPick, onClose }: { works: Work[]; onPick: (id: string) => void; onClose: () => void }) {
  const [q, setQ] = useState('');
  const [i, setI] = useState(0);
  const found = useMemo(() => matchWorks(sidebarOrder(works), q).slice(0, 50), [works, q]);
  const at = Math.min(i, Math.max(0, found.length - 1));
  const list = useRef<HTMLDivElement>(null);
  useEffect(() => setI(0), [q]);
  useEffect(() => { (list.current?.children[at] as HTMLElement | undefined)?.scrollIntoView({ block: 'nearest' }); }, [at]);
  const detail = (w: Work) => {
    const parts: string[] = [];
    const r = repoLine(w); if (r) parts.push(r);
    const t = (w.tickets || [])[0]; if (t) parts.push(t.key);
    const prs = allPRs(w).slice(0, 3).map((p) => '#' + p.number); if (prs.length) parts.push(prs.join(' '));
    if (w.node) parts.push('on ' + w.node);
    return parts.join(' · ');
  };
  return (
    <div class="backdrop switcher-bg" onClick={(e: any) => e.target === e.currentTarget && onClose()}>
      <div class="switcher" role="dialog" aria-modal="true" aria-label="Go to a task">
        <label class="sw-in"><span aria-hidden="true">⌕</span><span class="sr">Go to a task</span>
          <input autoFocus value={q} placeholder="Go to a task: summary, ticket, repo or PR" role="combobox" aria-expanded="true"
            aria-controls="sw-list" aria-activedescendant={found[at] ? 'sw-' + at : undefined}
            onInput={(e: any) => setQ(e.target.value)}
            onKeyDown={(e: any) => {
              if (composing(e)) return;
              if (e.key === 'ArrowDown') { e.preventDefault(); if (found.length) setI((at + 1) % found.length); }
              else if (e.key === 'ArrowUp') { e.preventDefault(); if (found.length) setI((at - 1 + found.length) % found.length); }
              else if (e.key === 'Enter') { e.preventDefault(); if (found[at]) onPick(found[at].id); }
              else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onClose(); }
            }} /></label>
        <div class="sw-list" id="sw-list" role="listbox" ref={list}>
          {found.length === 0 && <div class="empty">{works.length ? <Fragment>Nothing matches “{q}”.</Fragment> : 'No tasks yet'}</div>}
          {found.map((x, n) => {
            const first = repoNames(x)[0];
            return (
              <button key={x.id} id={'sw-' + n} role="option" aria-selected={n === at} class={n === at ? 'on' : ''}
                onMouseMove={() => n !== at && setI(n)} onClick={() => onPick(x.id)}>
                {first ? <Badge name={first} /> : <span class="faint" aria-hidden="true" style="width:16px;text-align:center">▭</span>}
                <span class="sw-t"><span class="sw-s">{x.summary || x.id}</span><span class="sw-d">{detail(x)}</span></span>
                {x.pinned && <span class="faint" aria-label="Pinned"><PinIcon /></span>}
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}

// The sidebar's and details panel's widths on a wide screen, as last
// dragged: within limits, kept in localStorage, reset by a double-click.
const PANES = { side: { key: 'sideWidth', def: 300, min: 220, max: 440 }, details: { key: 'detailsWidth', def: 280, min: 220, max: 480 } };
type Pane = typeof PANES.side;
const clampWidth = (p: Pane, v: number) => (Number.isFinite(v) && v > 0 ? Math.min(p.max, Math.max(p.min, Math.round(v))) : p.def);
const loadWidth = (p: Pane) => clampWidth(p, parseFloat(ls.get(p.key)));

// The grip on a pane's edge. dir is 1 when dragging right widens the pane
// (the sidebar), -1 when it narrows it (the details panel).
function Resizer({ pane, width, dir, style, onWidth }: { pane: Pane; width: number; dir: number; style: string; onWidth: (w: number) => void }) {
  const [drag, setDrag] = useState(false);
  const save = (w: number) => { if (w === pane.def) ls.del(pane.key); else ls.set(pane.key, String(w)); };
  const down = (e: PointerEvent) => {
    e.preventDefault();
    const el = e.currentTarget as HTMLElement;
    el.setPointerCapture(e.pointerId);
    const x0 = e.clientX, w0 = width;
    let w = w0;
    setDrag(true);
    const move = (m: PointerEvent) => { w = clampWidth(pane, w0 + dir * (m.clientX - x0)); onWidth(w); };
    const up = () => { el.removeEventListener('pointermove', move); el.removeEventListener('pointerup', up); el.removeEventListener('pointercancel', up); setDrag(false); save(w); };
    el.addEventListener('pointermove', move); el.addEventListener('pointerup', up); el.addEventListener('pointercancel', up);
  };
  return <div class={'resizer' + (drag ? ' drag' : '')} style={style} role="separator" aria-orientation="vertical"
    aria-valuenow={width} aria-valuemin={pane.min} aria-valuemax={pane.max} title="Drag to resize. Double-click to reset."
    onPointerDown={down as any} onDblClick={() => { onWidth(pane.def); save(pane.def); }} />;
}

// ---- the app ---------------------------------------------------------------

// Keeps the app the size of what is on screen. On a phone the on-screen
// keyboard covers the bottom of the page without (on iOS) resizing it, and
// iOS pans the page to show the focused field: the app follows the visual
// viewport instead (--app-h, --app-shift), so the composer sits just above
// the keyboard with the chat filling the rest, and the page itself never
// scrolls. While a keyboard is up the bottom safe-area inset is dropped
// (the keyboard covers the home indicator).
function useViewport() {
  useEffect(() => {
    const vv = window.visualViewport;
    const root = document.documentElement;
    if (!vv) return;
    root.classList.add('vv');
    let raf = 0;
    const apply = () => {
      raf = 0;
      // The page has nothing to scroll; undo a pan the browser made (not
      // while pinch-zoomed, where panning is the user's).
      if (vv.scale <= 1.01 && (window.scrollY || window.scrollX)) window.scrollTo(0, 0);
      const f = viewportFrame({ height: vv.height, pageTop: vv.pageTop, scale: vv.scale, layoutHeight: window.innerHeight });
      root.style.setProperty('--app-h', f.height + 'px');
      root.style.setProperty('--app-shift', f.shift + 'px');
      root.classList.toggle('kb', f.keyboard);
    };
    const on = () => { if (!raf) raf = requestAnimationFrame(apply); };
    vv.addEventListener('resize', on); vv.addEventListener('scroll', on);
    window.addEventListener('scroll', on, { passive: true });
    window.addEventListener('orientationchange', on);
    apply();
    return () => {
      cancelAnimationFrame(raf);
      vv.removeEventListener('resize', on); vv.removeEventListener('scroll', on);
      window.removeEventListener('scroll', on); window.removeEventListener('orientationchange', on);
    };
  }, []);
}

function App() {
  // null while asking; 'out' signed out; 'down' when the daemon can't be
  // reached at all (not a sign-in problem).
  const [state, setState] = useState<'in' | 'out' | 'down' | null>(null);
  useViewport();
  const check = () => api('/web/me').then(() => setState('in'))
    .catch((e) => setState(e instanceof HttpError && e.status === 401 ? 'out' : 'down'));
  useEffect(() => { setSignedOut(() => setState('out')); check(); }, []);
  if (state === null) return null;
  if (state === 'down') {
    return (
      <div class="login"><div class="surface" style="padding:24px;display:flex;flex-direction:column;gap:12px;width:min(380px,100%)">
        <h1 style="margin:0;font-size:20px;display:flex;align-items:center;gap:8px"><Mark /> Lasagna</h1>
        <p class="muted" style="margin:0">Can't reach Lasagna. Check this device can reach the machine it runs on (your VPN or Wi-Fi), then try again.</p>
        <button class="btn primary" onClick={() => { setState(null); check(); }}>Try again</button>
      </div></div>
    );
  }
  if (state === 'out') return <Login onDone={() => setState('in')} />;
  return <Main onLogout={async () => { await fetch('/logout', { method: 'POST', credentials: 'same-origin' }).catch(() => {}); setState('out'); }} />;
}

function settingsDestination(search: string, hash: string) {
  const section = settingsFromLocation(search, hash);
  if (section === 'machines') return { kind: 'machines' };
  return section ? { kind: 'settings', section } : null;
}

function Main({ onLogout }: { onLogout: () => void }) {
  const { works, live, everLive, reconnects, retry, chats, prompts, activity, boxes, nodesTick, updateTick, wfList, setWfList, tmEvent, loadChat, loadOlder, loadPrompt, pairs, loadPair, setPair, mergeChat, noteAttachment } = useLive(true);
  const tms = useTeammates(live, tmEvent);
  const [sel, setSel] = useState(workFromLocation(location.search, location.hash));
  const [screen, setScreen] = useState<'list' | 'work'>(sel ? 'work' : 'list');
  const screenRef = useRef(screen);
  screenRef.current = screen;
  const [term, setTerm] = useState(false);
  const [details, setDetails] = useState(isWide());
  const use = Use.useUse();
  // The details panel is the Results and sources panel of Your Lasagna.
  const detailsOn = details && use.show.results;
  const [drawer, setDrawer] = useState(false);
  const [sheet, setSheet] = useState<any>(() => settingsDestination(location.search, location.hash));
  const page = pageKinds.includes(sheet?.kind) ? sheet.kind : null;
  const [menu, setMenu] = useState<any>(null);
  const [nodes, setNodes] = useState<any[]>([]);
  // This machine, the joined ones and the build boxes, with their room.
  const [machines, setMachines] = useState<any[]>([]);
  const [completed, setCompleted] = useState<number | null>(null);
  // The models the user's Claude settings name, for the model chip.
  const [models, setModels] = useState<any>(null);
  const [shipping, setShipping] = useState<Record<string, boolean>>({});
  const [diff, setDiff] = useState<any>(null);
  const [switcher, setSwitcher] = useState(false);
  const [sideW, setSideW] = useState(() => loadWidth(PANES.side));
  const [detailsW, setDetailsW] = useState(() => loadWidth(PANES.details));
  // The sidebar hidden on a wide screen, remembered in this browser.
  const [sideHidden, setSideHiddenState] = useState(() => ls.get('sideHidden') === '1');
  const [sideAnim, setSideAnim] = useState(false);
  const setSideHidden = (on: boolean) => {
    setSideAnim(true); setTimeout(() => setSideAnim(false), 260);
    setSideHiddenState(on);
    if (on) ls.set('sideHidden', '1'); else ls.del('sideHidden');
  };

  const refreshMachines = useCallback(() => api('/machines').then((m: any) => setMachines(Array.isArray(m) ? m : [])).catch(() => {}), []);
  const refreshSide = useCallback(() => {
    api('/nodes').then((n: any) => setNodes(n || [])).catch(() => {});
    api('/works?status=completed').then((l: any) => setCompleted((l || []).length)).catch(() => {});
    refreshMachines();
  }, []);
  useEffect(() => { if (live) refreshSide(); }, [live, nodesTick]);
  useEffect(() => { if (live) api('/workflows').then(setWfList).catch(() => {}); }, [live]);
  // "Edit workflow" on a chat card opens the page on that rule.
  useEffect(() => {
    const open = (e: any) => { setDrawer(false); setSheet({ kind: 'workflows', focus: e.detail }); };
    window.addEventListener('lasagna:edit-workflow', open);
    return () => window.removeEventListener('lasagna:edit-workflow', open);
  }, []);
  // A take card or a reviewer opens a teammate's profile; a take started
  // from a profile opens its work.
  useEffect(() => {
    const tm = (e: any) => { setDrawer(false); setSheet({ kind: 'teammates', open: e.detail }); };
    const wk = (e: any) => pick(e.detail);
    window.addEventListener('lasagna:open-teammate', tm);
    window.addEventListener('lasagna:open-work', wk);
    return () => { window.removeEventListener('lasagna:open-teammate', tm); window.removeEventListener('lasagna:open-work', wk); };
  }, []);
  // Build boxes change state on their own (starting, stopping, installing).
  useEffect(() => { const t = setInterval(refreshMachines, sheet?.kind === 'machines' ? 4000 : 30000); return () => clearInterval(t); }, [sheet?.kind]);
  useEffect(() => { api('/web/claude-models').then(setModels).catch(() => {}); }, []);
  // New work shows each machine's room: read it fresh.
  useEffect(() => { if (sheet?.kind === 'new') refreshMachines(); }, [sheet?.kind]);
  // The address names the shown work; the history entry's state (a phone's
  // works list or work) stays as it was.
  // Commit the URL with the view. A post-paint effect can overwrite the
  // next hash change before the browser delivers its hashchange event.
  useLayoutEffect(() => { history.replaceState(history.state, '', location.pathname + (sel ? workHash(sel) : '')); }, [sel]);
  useEffect(() => {
    const on = () => {
      const id = workFromHash(location.hash);
      if (id) pick(id);
      const destination = settingsDestination('', location.hash);
      if (destination) { setDrawer(false); setSheet(destination); }
    };
    // On a phone, the browser's back (or the swipe back) goes from a work
    // to the works list, as the ‹ button does.
    const pop = (e: PopStateEvent) => { if (e.state?.lasagna === 'list') { setScreen('list'); setDetails(false); } };
    window.addEventListener('hashchange', on);
    window.addEventListener('popstate', pop);
    return () => { window.removeEventListener('hashchange', on); window.removeEventListener('popstate', pop); };
  }, []);
  useEffect(() => { if (!sel && works.length && !isPhone()) setSel(sidebarOrder(works)[0].id); }, [works.length]);

  const w = works.find((x) => x.id === sel) || null;
  const nativeSession: string | undefined = w && hasNativeChat(w) ? w.agent_session_id || '' : undefined;
  const phone = usePhone();
  const offlineQueue = !!(w?.offline && nativeSession && w.offline_queue_key);
  const interacting = nativeSession !== undefined && live && !w.offline && !term && !page && !drawer && (!phone || screen === 'work');
  const interaction = useNativeInteraction(interacting ? w.id : undefined, nativeSession);
  const thread = w && chats[w.id]?.session === nativeSession ? chats[w.id] : undefined;
  const nextEcho = useRef(0);
  const [nativeEchoes, setNativeEchoes] = useState<Record<string, { session: string; items: NativeEcho[] }>>({});
  const [queueRead, setQueueRead] = useState(0);
  const [offlineOutbox, setOfflineOutbox] = useState<{ scope: string; outbox?: QueueReceipt[]; error?: string } | undefined>(undefined);
  const queueScope = offlineQueue ? JSON.stringify([w.id, nativeSession, w.offline_queue_key]) : '';
  useEffect(() => {
    if (!queueScope || !live) return;
    const controller = new AbortController();
    api(wpath(w.id) + '/outbox', { signal: controller.signal }).then(data => {
      if (!controller.signal.aborted) setOfflineOutbox({ scope: queueScope, outbox: data?.outbox });
    }).catch((e: unknown) => {
      if (!controller.signal.aborted) setOfflineOutbox({
        scope: queueScope, error: e instanceof Error ? e.message : 'Could not load queued messages.',
      });
    });
    return () => controller.abort();
  }, [queueScope, live, queueRead]);
  const offlineStatus = offlineOutbox?.scope === queueScope ? offlineOutbox : undefined;
  const queue = offlineQueue ? offlineStatus?.outbox : thread?.outbox;
  // Consume each snapshot once. A read already in flight must not bring
  // back a receipt after a cancellation or a terminal delivery result.
  const restored = useRef(new WeakSet<QueueReceipt[]>());
  const resolvedReceipts = useRef(new Set<string>());
  const receiptKey = (id: string, session: string, receipt: string) => JSON.stringify([id, session, receipt]);
  useEffect(() => {
    if (!queue?.length || !w || !nativeSession || restored.current.has(queue)) return;
    restored.current.add(queue);
    const after = nativeEchoAfter(thread?.items || []);
    const receipts = queue.filter((m) => m.session === nativeSession && !resolvedReceipts.current.has(receiptKey(w.id, nativeSession, m.id)))
      .map((m) => ({ id: ++nextEcho.current, text: m.text, queued: m.id, after }));
    setNativeEchoes((current) => {
      const entry = current[w.id];
      const items = entry?.session === nativeSession ? entry.items : [];
      const missing = receipts.filter((m) => !items.some((e) => e.queued === m.queued));
      if (!missing.length) return current;
      return { ...current, [w.id]: { session: nativeSession, items: [...missing, ...items] } };
    });
  }, [queue, w?.id, nativeSession]);
  const reconciledEchoes = useMemo(() => {
    let next = nativeEchoes;
    for (const [id, entry] of Object.entries(nativeEchoes)) {
      const work = works.find((work) => work.id === id);
      if (!work || work.agent_session_id !== entry.session) {
        if (next === nativeEchoes) next = { ...next };
        delete next[id];
        continue;
      }
      const chat = chats[id];
      if (chat?.session !== entry.session) continue;
      const items = reconcileNativeEchoes(entry.items, chat.items, false, true);
      if (items === entry.items) continue;
      if (next === nativeEchoes) next = { ...next };
      if (items.length) next[id] = { ...entry, items }; else delete next[id];
    }
    return next;
  }, [nativeEchoes, works, chats]);
  useEffect(() => {
    if (reconciledEchoes !== nativeEchoes) setNativeEchoes((current) => current === nativeEchoes ? reconciledEchoes : current);
  }, [nativeEchoes, reconciledEchoes]);
  useEffect(() => {
    const expiries = Object.values(nativeEchoes).flatMap((entry) => entry.items.map((echo) => echo.expiresAt ?? Infinity));
    const nextExpiry = Math.min(...expiries);
    if (!Number.isFinite(nextExpiry)) return;
    const timer = setTimeout(() => {
      setNativeEchoes((current) => {
        const now = Date.now();
        const next = { ...current };
        for (const [id, entry] of Object.entries(current)) {
          const items = entry.items.map((echo) => (echo.expiresAt ?? Infinity) > now ? echo :
            { ...echo, expiresAt: undefined, notice: 'Delivery unconfirmed. Check the conversation before sending again.' });
          next[id] = { ...entry, items };
        }
        return next;
      });
    }, Math.max(0, nextExpiry - Date.now()));
    return () => clearTimeout(timer);
  }, [nativeEchoes]);
  const activeEchoes = w && nativeSession && reconciledEchoes[w.id]?.session === nativeSession ? reconciledEchoes[w.id].items : undefined;
  const pending = activeEchoes?.some((e) => !e.expiresAt && !e.queued && !e.notice && !e.deliveredItem)
    ? reconcileNativeEchoes(activeEchoes, thread?.items || [], true) : activeEchoes;
  const showNativeEcho = (workId: string, session: string, text: string) => {
    const id = ++nextEcho.current;
    const echo = { id, text, after: nativeEchoAfter(thread?.items || []) };
    setNativeEchoes((current) => {
      const entry = current[workId];
      const items = entry?.session === session ? entry.items : [];
      return { ...current, [workId]: { session, items: [...items, echo] } };
    });
    return id;
  };
  const updateNativeEcho = (workId: string, session: string, id: number, update: (echo: NativeEcho) => NativeEcho | null) => {
    setNativeEchoes((current) => {
      const entry = current[workId];
      if (entry?.session !== session) return current;
      const echo = entry.items.find((item) => item.id === id);
      if (!echo) return current;
      const changed = update(echo);
      if (changed === echo) return current;
      const next = { ...current };
      const items = entry.items.flatMap((item) => {
        if (item === echo) return changed ? [changed] : [];
        return changed?.queued && item.queued === changed.queued ? [] : [item];
      });
      if (items.length) next[workId] = { ...entry, items }; else delete next[workId];
      return next;
    });
  };
  const finishNativeEcho = (workId: string, session: string, id: number, sent: boolean, queued?: string) => {
    const expiresAt = Date.now() + 120_000;
    updateNativeEcho(workId, session, id, (echo) => {
      if (!sent) return null;
      return queued ? { ...echo, queued } : { ...echo, expiresAt };
    });
  };
  const updateOutbox = (workId: string, session: string, id: number, queued: string, status: NativeOutboxStatus) => {
    const expiresAt = Date.now() + 120_000;
    if (status.state !== 'queued') resolvedReceipts.current.add(receiptKey(workId, session, queued));
    updateNativeEcho(workId, session, id, (echo) => resolveNativeOutbox(echo, queued, status, expiresAt));
  };
  const cancelNativeEcho = async (workId: string, session: string, echo: NativeEcho) => {
    if (!echo.queued) return;
    const status = await nativeOutbox(workId, echo.queued, 'DELETE');
    updateOutbox(workId, session, echo.id, echo.queued, status);
  };
  const restoreNativeEcho = (workId: string, session: string, echo: NativeEcho) => {
    window.dispatchEvent(new CustomEvent('lasagna:compose', { detail: { id: workId, text: echo.text } }));
    updateNativeEcho(workId, session, echo.id, () => null);
  };
  const waiting = works.filter((x) => waits(x) && !x.offline).length;
  useEffect(() => { document.title = waiting ? `(${waiting}) Lasagna` : 'Lasagna'; }, [waiting]);
  // What the daemon's own machine is called: the Mac app's "This Mac", or
  // "This machine" when the daemon runs on something else.
  const os = machines.find((m) => m.this)?.stats?.os || '';
  const host = !os || os.startsWith('darwin') ? 'This Mac' : 'This machine';

  // A work's chat, dialog and changes load when it is opened; events keep
  // them live after that.
  // After a lost connection comes back, the open work's chat and dialog
  // load again (the other chats were dropped and load when opened).
  useEffect(() => {
    if (!w || w.offline || !isClaude(w)) return;
    if (!thread) loadChat(w.id);
    loadPrompt(w.id);
  }, [w?.id, w?.agent, w?.offline, reconnects]);
  const offlineChats = useRef(new Set<string>());
  useEffect(() => {
    if (!w || nativeSession === undefined) return;
    const scope = JSON.stringify([w.id, nativeSession]);
    if (w.offline) offlineChats.current.add(scope);
    else if (live && !term && (offlineChats.current.delete(scope) || !thread || thread.error)) loadChat(w.id, nativeSession);
  }, [w?.id, w?.offline, live, term, nativeSession, reconnects]);
  useEffect(() => {
    if (!w || w.offline || !(w.repos || []).length) { setDiff(null); return; }
    api(wpath(w.id) + '/diff').then(setDiff).catch(() => setDiff(null));
  }, [w?.id, w?.status]);

  // New work starts in the area of the work last opened.
  useEffect(() => { if (sel) noteOpened(sel); }, [sel]);
  const pick = (id: string) => {
    // A phone going from the list to a work leaves a history entry for the
    // list, so back returns to it.
    if (isPhone() && screenRef.current === 'list') {
      history.replaceState({ lasagna: 'list' }, '', location.pathname);
      history.pushState({ lasagna: 'work' }, '', location.pathname + workHash(id));
    }
    setSheet((current: any) => pageKinds.includes(current?.kind) ? null : current);
    setSel(id); setDrawer(false); setScreen('work'); setTerm(false); if (!isWide()) setDetails(false);
  };
  const back = () => {
    setDetails(false);
    if (history.state?.lasagna === 'work') history.back(); else setScreen('list');
  };
  const resume = (work: Work, fresh = false) => {
    if (!work || work.offline || work.status !== 'ended') return;
    const startFresh = !isClaude(work) && (fresh || !work.agent_session_id);
    if (startFresh && !confirm('Start a fresh conversation in this task? Its files and tickets stay here.')) return;
    return api(wpath(work.id) + '/resume' + (startFresh ? '?fresh=1' : ''), { method: 'POST' }).catch(fail);
  };
  const startWork = (x: Work) => api(wpath(x.id) + '/start', { method: 'POST' }).catch(fail);
  // "Pair with ▸" and "End pairing" for a work's menu.
  const onPair = (id: string) => (p: Pairing) => setPair(id, p);
  const pairItems = (x: Work): any[] => {
    const why = pairBlocker(x, tms);
    if (why) return [{ label: `Pair with (${why})`, disabled: true, run: () => {} }];
    const people = pairPeople(tms).filter((t) => t.login.toLowerCase() !== (x.pair?.login || '').toLowerCase()).slice(0, 8);
    return [
      { label: 'Pair with', heading: true },
      ...people.map((t) => ({
        label: profileOf(t.name || t.login), disabled: !!x.offline,
        run: async () => { await startPair(x.id, t.login, onPair(x.id)); ls.set('rightTab.' + x.id, 'pair'); pick(x.id); setDetails(true); window.dispatchEvent(new CustomEvent('lasagna:show-pair', { detail: x.id })); },
      })),
      ...(x.pair ? [{ label: `End pairing with ${profileOf(firstName(x.pair))}`, run: () => endPair(x.id, onPair(x.id)), disabled: !!x.offline }] : []),
    ];
  };
  // "Ask to review…", in Developer: teammates with a review profile.
  const reviewItems = (x: Work): any[] => {
    if (use.mode === 'everyday') return [];
    const why = takeBlocker(x, nodes);
    if (why) return [{ label: `Ask to review (${why})`, disabled: true, run: () => {} }];
    const people = pairPeople(tms).slice(0, 8);
    if (!people.length) return [];
    return [
      { label: 'Ask to review', heading: true },
      ...people.map((t: any) => ({
        label: profileOf(t.name || t.login),
        run: () => api(wpath(x.id) + '/reviewers', { method: 'POST', body: { login: t.login, remove: false } })
          .then(() => window.dispatchEvent(new CustomEvent('lasagna:reviewers', { detail: x.id }))).catch(fail),
      })),
    ];
  };
  const pin = (x: Work) => api(wpath(x.id), { method: 'PATCH', body: { pinned: !x.pinned } }).catch(fail);
  // The other Lasagna machines a work can move to: online, not its own.
  const moveTargets = (x: Work) => {
    const own = x.node || machines.find((m) => m.this)?.name;
    return machines.filter((m) => m.kind === 'lasagna' && m.online && m.name !== own);
  };
  const movable = (x: Work) => !x.offline && ['idle', 'ended', 'queued'].includes(x.status);
  const workMenu = (x: Work, mx: number, my: number) => setMenu({
    x: mx, y: my, items: [
      // The browser keeps the tab, and brings it back on restore.
      { label: 'Open in new tab', run: () => window.open(location.pathname + workHash(x.id), '_blank', 'noopener') },
      '-',
      { label: x.pinned ? 'Unpin' : 'Pin to top', run: () => pin(x), disabled: !!x.offline },
      '-',
      ...areaMenuItems(x),
      '-',
      { label: 'Edit summary…', run: () => setSheet({ kind: 'edit', w: x }), disabled: !!x.offline || x.status === 'completed' },
      { label: 'Add link…', run: () => setSheet({ kind: 'link', w: x }), disabled: !!x.offline },
      ...(use.show.terminal || !isClaude(x) ? [{ label: 'Show terminal', run: () => { pick(x.id); setTerm(true); }, disabled: !!x.offline }] : []),
      ...(Use.showsChanges(use, x) ? [{ label: 'Show diff', run: () => setSheet({ kind: 'diff', w: x }), disabled: !!x.offline }] : []),
      ...(isClaude(x) && x.status !== 'completed' && (tms || []).some(hasProfile) ? ['-', ...(tms || []).filter(hasProfile).slice(0, 6).map((t: any) => ({
        label: `Get a take from ${profileOf(firstName(t))}`, run: () => startTake(x, t), disabled: !!takeBlocker(x, nodes), title: takeBlocker(x, nodes) || undefined,
      }))] : []),
      ...(x.status === 'ended' ? [{ label: isClaude(x) || x.agent_session_id ? 'Resume agent' : 'Start fresh conversation…', run: () => resume(x), disabled: !!x.offline }] : []),
      ...(x.status === 'ended' && !isClaude(x) && x.agent_session_id ? [{ label: 'Start fresh conversation…', run: () => resume(x, true), disabled: !!x.offline }] : []),
      ...(x.status === 'queued' ? [{ label: 'Start', run: () => startWork(x), disabled: !!x.offline }] : []),
      ...(isClaude(x) && x.status !== 'completed' ? ['-', ...pairItems(x), ...reviewItems(x)] : []),
      ...(x.status !== 'completed' && moveTargets(x).length ? ['-', ...moveTargets(x).map((m) => ({
        label: `Move to ${m.this ? host : m.name}…`, run: () => setSheet({ kind: 'move', w: x, to: m.name, label: m.this ? host : m.name }), disabled: !movable(x),
      }))] : []),
      '-',
      { label: 'Complete…', danger: true, run: () => setSheet({ kind: 'complete', w: x }), disabled: !!x.offline },
    ],
  });
  const openMachines = () => { ls.set('machinesSelection', 'this'); setDrawer(false); setSheet({ kind: 'machines' }); };
  const openSettings = () => { setDrawer(false); setSheet({ kind: 'settings' }); };

  // Keys for moving between works. ⌘K (Ctrl+K off a Mac) opens the
  // switcher; ⌥↑ and ⌥↓ pick the previous and next work and ⌥1 to ⌥9 the
  // nth, except while typing in a field that has text. ⌘1 to ⌘9 and ⌘↑/⌘↓
  // are the browser's own, so they are left alone.
  const nav = useRef({ works, sel, sheet });
  nav.current = { works, sel, sheet };
  useEffect(() => {

    const k = (e: KeyboardEvent) => {
      const mod = macKeyboard ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
      if (mod && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') { e.preventDefault(); setSwitcher((on) => !on); return; }
      // Opening another sheet would discard the current draft.
      if (nav.current.sheet) return;
      if (mod && !e.altKey && e.shiftKey && e.key.toLowerCase() === 'm') { e.preventDefault(); openMachines(); return; }
      if (mod && !e.altKey && !e.shiftKey && e.key === ',') { e.preventDefault(); openSettings(); return; }
      if (!e.altKey || e.metaKey || e.ctrlKey || e.shiftKey) return;
      const t = e.target as HTMLInputElement;
      if (t && (t.tagName === 'TEXTAREA' || t.tagName === 'INPUT' || t.isContentEditable) && t.value) return;
      const list = sidebarOrder(nav.current.works);
      if (!list.length) return;
      const at = list.findIndex((x) => x.id === nav.current.sel);
      let to: Work | undefined;
      if (e.key === 'ArrowUp') to = list[at < 0 ? list.length - 1 : (at - 1 + list.length) % list.length];
      else if (e.key === 'ArrowDown') to = list[at < 0 ? 0 : (at + 1) % list.length];
      else { const m = /^Digit([1-9])$/.exec(e.code); if (m) to = list[+m[1] - 1]; }
      if (!to) return;
      e.preventDefault();
      pick(to.id);
    };
    window.addEventListener('keydown', k);
    return () => window.removeEventListener('keydown', k);
  }, []);

  const ro = !!w?.offline;
  const claude = !!w && isClaude(w);
  const prompt = claude ? prompts[w.id] : null;
  const boxAct = w && w.build_box ? boxes[w.id] : undefined;
  const round = claude ? (prompt?.kind === 'plan' ? openPlanRound(chats[w.id]?.items) : cardRound(chats[w.id]?.items)) : null;
  // The approvals bar, drawn once: at the top of the sidebar on a phone's
  // works list (the only screen showing it), else over the work.
  const bar = <ApprovalBar works={works.filter(isClaude)} onView={(id) => { setSheet(null); pick(id); }} />;
  const barInSide = phone && screen === 'list';
  // Asked a teammate from the composer: the question shows in the chat at
  // once (and in the pair's tab when it's the pair), and fills in on events.
  const asked = (it: any) => {
    if (!it?.work) return;
    mergeChat(it.work, [{ id: 'pair-' + it.id, kind: 'pair', at: new Date((it.at || Date.now() / 1000) * 1000).toISOString(), pair: it }]);
    setPair(it.work, mergePairItem(pairs[it.work], it) as Pairing);
  };

  return (
    <div class={`app screen-${screen}` + (page ? ' showing-page' : '') + (drawer ? ' drawer' : '') + (detailsOn && w && !page ? '' : ' no-details') + (sideHidden ? ' side-hidden' : '') + (sideAnim ? ' side-anim' : '')} style={`--side-w:${sideHidden && isWide() ? 0 : sideW}px;--preferred-details-w:${detailsW}px`}>
      {everLive && !live && (
        <div class="conn-banner" role="status">
          <span class="spin" />Lost connection to Lasagna, reconnecting…
          <button class="btn" onClick={retry}>Retry</button>
        </div>
      )}
      <UpdateNotice live={live} tick={updateTick} />
      {!sideHidden && <Resizer pane={PANES.side} width={sideW} dir={1} style="left:var(--side-w)" onWidth={setSideW} />}
      {!page && w && detailsOn && <Resizer pane={PANES.details} width={detailsW} dir={-1} style="left:calc(100% - var(--details-w))" onWidth={setDetailsW} />}
      <Sidebar page={page} works={works} sel={page ? null : sel} live={live} activity={activity} nodes={nodes} machines={machines} completed={completed}
        wfOn={wfList ? wfList.on || 0 : null} onWorkflows={() => { setDrawer(false); setSheet({ kind: 'workflows' }); }}
        tmCount={tms ? tms.length : null} onTeammates={() => { setDrawer(false); setSheet({ kind: 'teammates' }); }}
        onCollapse={isWide() ? () => setSideHidden(true) : undefined}
        onPick={pick} onMenu={workMenu} onNew={() => setSheet({ kind: 'new' })} onHistory={() => { setDrawer(false); setSheet({ kind: 'history' }); }}
        onMachines={openMachines} onSettings={openSettings} top={barInSide ? bar : null} />
      <div class="scrim" onClick={() => setDrawer(false)} />
      <main class="center">
        {!barInSide && bar}
        {w ? (
          <Fragment>
            <Header w={w} machines={machines} boxAct={boxAct} host={host} shipping={!!shipping[w.id]}
              term={term} setTerm={setTerm} details={details} setDetails={setDetails}
              onBack={back} onMenu={() => setDrawer(true)} onShip={() => setSheet({ kind: 'ship', w })}
              onMore={(x: number, y: number) => workMenu(w, x, y)}
              tms={tms} sideHidden={sideHidden && isWide()} onShowSide={() => setSideHidden(false)} prompt={prompt} />
            {ro && !offlineQueue ? (
              <div class="empty" style="flex:1;justify-content:center"><b>{w.node} is offline</b>Its tasks come back, live, when it reconnects.</div>
            ) : !ro && showTerminal(w, term) ? (
              <Fragment>
                <AgentTerm key={w.id} w={w} onResume={(fresh) => resume(w, fresh)} />
                {claude && hasAgent(w) && <InputBar w={w} />}
                {!claude && w.moving_to && <MovingCard w={w} />}
              </Fragment>
            ) : (
              <Fragment>
                <ChatView key={JSON.stringify([w.id, nativeSession])} w={w} thread={thread} pending={pending} boxAct={boxAct} since={activity[w.id]} interaction={interaction.data} onOlder={(c: string) => loadOlder(w.id, c, nativeSession)}
                  onRetry={nativeSession && live ? offlineQueue ? () => setQueueRead(value => value + 1) : () => loadChat(w.id, nativeSession) : undefined}
                  queueError={offlineStatus?.error}
                  onCancelPending={nativeSession && live ? (echo) => cancelNativeEcho(w.id, nativeSession, echo) : undefined}
                  onRestorePending={nativeSession ? (echo) => restoreNativeEcho(w.id, nativeSession, echo) : undefined}
                  onDiff={() => setSheet({ kind: 'diff', w })} onTerminal={() => setTerm(true)} tms={tms}
                  onReply={(text: string) => window.dispatchEvent(new CustomEvent('lasagna:compose', { detail: { id: w.id, text } }))} />
                <div class="foot">{nativeSession !== undefined ? (
                  <Fragment>
                    <NativeInteractionPanel key={JSON.stringify([w.id, nativeSession])}
                      interaction={interaction} runningTools={!!thread?.items.some(ticking)} loopback={!w.node}
                      shortcuts={interacting && !sheet && !menu && !switcher && (!detailsOn || isWide())} onTerminal={() => setTerm(true)} />
                    <NativeComposer key={JSON.stringify([w.id, nativeSession])} w={w} session={nativeSession} live={live}
                      chatReady={!!thread?.loaded && !thread.error} offlineQueue={offlineQueue} last={thread?.items?.[thread.items.length - 1]?.id}
                      onAttachment={noteAttachment}
                      onTerminal={() => setTerm(true)} onInteraction={interaction.refresh} onSend={(text) => showNativeEcho(w.id, nativeSession, text)}
                      onSendFinished={(id, sent, queued) => finishNativeEcho(w.id, nativeSession, id, sent, queued)} />
                  </Fragment>
                ) : (
                  <Fragment>
                    {prompt && (prompt.kind === 'plan'
                      ? <PlanCard w={w} p={prompt} round={round} tms={tms} onTerminal={() => setTerm(true)} onReload={() => loadPrompt(w.id)} onBig={() => setSheet({ kind: 'plan' })} />
                      : <PromptCard w={w} p={prompt} onTerminal={() => setTerm(true)} onReload={() => loadPrompt(w.id)} />)}
                    {!prompt && round && <PlanCard w={w} p={null} round={round} tms={tms} onTerminal={() => setTerm(true)} onReload={() => loadPrompt(w.id)} onBig={() => setSheet({ kind: 'plan' })} />}
                    {(w.approvals || []).map((a: any) => <ApprovalCard key={a.id} a={a} ro={ro} />)}
                    {w.moving_to && <MovingCard w={w} />}
                    {w.status === 'queued' && <QueuedCard w={w} onStart={() => startWork(w)} />}
                    {w.status === 'ended' && <button class="btn" style="align-self:center" onClick={() => resume(w)}>Resume the agent</button>}
                    <Composer key={w.id} w={w} blocked={!!prompt} models={models} onTerminal={() => setTerm(true)} tms={tms} onAsked={asked} onAttachment={noteAttachment} />
                  </Fragment>
                )}</div>
              </Fragment>
            )}
          </Fragment>
        ) : (
          <Fragment>
            <header class="head"><button class="icon back phone" onClick={back} aria-label="Back to tasks">‹</button>
              <button class="icon back menu-btn" onClick={() => setDrawer(true)} aria-label="Show tasks">☰</button>
              {sideHidden && isWide() && <button class="icon side-show" onClick={() => setSideHidden(false)} title="Show sidebar" aria-label="Show sidebar">◧</button>}</header>
            <div class="empty" style="flex:1;justify-content:center">{sel && live && works.length > 0
              ? <Fragment><b>That task isn't open</b>It may have been completed, or it's on a machine that isn't connected.</Fragment>
              : <Fragment><b>No task open</b>Pick one on the left, or start one.</Fragment>}
              <button class="btn primary" onClick={() => setSheet({ kind: 'new' })}>New task</button></div>
          </Fragment>
        )}
      </main>
      {w && detailsOn && <RightPanel w={w} works={works} machines={machines} host={host} diff={diff} onPick={pick} onLink={() => setSheet({ kind: 'link', w })}
        onDiff={() => setSheet({ kind: 'diff', w })} tms={tms} pairing={pairs[w.id]} onPair={onPair(w.id)} loadPair={loadPair}
        onClose={isWide() ? undefined : () => setDetails(false)} />}
      {!page && w && detailsOn && !isWide() && <div class="scrim" style="display:block;position:fixed;inset:0;z-index:21;background:rgba(0,0,0,.3)" onClick={() => setDetails(false)} />}
      {menu && <Menu x={menu.x} y={menu.y} items={menu.items} onClose={() => setMenu(null)} />}
      {sheet?.kind === 'new' && <NewWork nodes={nodes} machines={machines} host={host} tms={tms} onClose={() => setSheet(null)} onMade={(id: string) => { setSheet(null); pick(id); }} />}
      {sheet?.kind === 'link' && <AddLink w={sheet.w} onClose={() => setSheet(null)} />}
      {sheet?.kind === 'edit' && <EditSummary w={sheet.w} onClose={() => setSheet(null)} />}
      {sheet?.kind === 'complete' && <Complete w={sheet.w} onClose={() => setSheet(null)} />}
      {sheet?.kind === 'move' && <MoveSheet w={sheet.w} to={sheet.to} label={sheet.label} onClose={() => setSheet(null)} onMoved={(id: string) => { setSheet(null); pick(id); }} />}
      {sheet?.kind === 'history' && <History onClose={() => setSheet(null)} />}
      {sheet?.kind === 'teammates' && <TeammatesSheet list={tms} works={works} open={sheet.open} onClose={() => setSheet(null)} />}
      {sheet?.kind === 'workflows' && <WorkflowsSheet list={wfList} focus={sheet.focus} onClose={() => setSheet(null)} />}
      {sheet?.kind === 'diff' && <DiffSheet w={sheet.w} onClose={() => setSheet(null)} />}
      {sheet?.kind === 'ship' && <ShipSheet w={sheet.w} onClose={() => setSheet(null)} onShipping={(on: boolean) => setShipping((s) => ({ ...s, [sheet.w.id]: on }))} />}
      {sheet?.kind === 'settings' && <Settings section={sheet.section} host={host} onLogout={onLogout} onClose={() => setSheet(null)} />}
      {sheet?.kind === 'machines' && <Machines machines={machines} nodes={nodes} works={works} host={host}
        onRefresh={refreshSide} onPick={(id: string) => { setSheet(null); pick(id); }} onClose={() => setSheet(null)} />}
      {sheet?.kind === 'plan' && w && claude && <PlanSheet onClose={() => setSheet(null)}>
        {(prompt?.kind === 'plan' || round) ? <PlanCard w={w} p={prompt?.kind === 'plan' ? prompt : null} round={round} tms={tms} expanded
          onTerminal={() => { setSheet(null); setTerm(true); }} onReload={() => loadPrompt(w.id)} /> : null}
      </PlanSheet>}
      {switcher && <Switcher works={works} onPick={(id: string) => { setSwitcher(false); pick(id); }} onClose={() => setSwitcher(false)} />}
      <Welcome />
      {live && works.flatMap((work) => {
        const entry = reconciledEchoes[work.id];
        if (!entry || (work.offline && !work.offline_queue_key)) return [];
        return entry.items.map(({ id, queued }) => queued && (!work.offline || heldOffline(queued)) && <NativeOutboxPoll key={id} work={work.id} id={queued}
          onStatus={(status) => updateOutbox(work.id, entry.session, id, queued, status)} />);
      })}
      <Toast />
    </div>
  );
}

// Should drawing fail anyway, the page says so instead of going blank.
const Broken = () => (
  <div class="login"><div class="surface" style="padding:24px;display:flex;flex-direction:column;gap:12px;width:min(380px,100%)">
    <h1 style="margin:0;font-size:20px;display:flex;align-items:center;gap:8px"><Mark /> Lasagna</h1>
    <p class="muted" style="margin:0">Something went wrong showing this page.</p>
    <button class="btn primary" onClick={() => location.reload()}>Reload</button>
  </div></div>
);

render(<Boundary fallback={<Broken />}><App /></Boundary>, document.getElementById('app')!);
