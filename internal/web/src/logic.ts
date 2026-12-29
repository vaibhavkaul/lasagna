// The web UI's rules that need no page: how tall the app is while a
// phone's keyboard is up, where an @mention goes, how an approval and a
// delivery read, which pair items Send all takes, and the agent's markdown
// as HTML. Kept free of the DOM and of Preact so logic_test.go can run them
// in node.

import { belongsToNativeChat } from './agent-selection';

// ---- the visible viewport ----------------------------------------------------

// What the browser says about the part of the page on screen: the visual
// viewport's height and its top in the page (visualViewport.pageTop), the
// pinch zoom, and the layout viewport's height (window.innerHeight).
export type Viewport = { height: number; pageTop: number; scale: number; layoutHeight: number };

// How the app is laid out for it: its height, how far down the page it
// sits so it covers what is on screen, and whether an on-screen keyboard
// takes the rest. iOS doesn't shrink the layout viewport for the keyboard
// and may pan the page to show the focused field; the app follows the
// visible part instead, so the composer stays just above the keyboard.
// While pinch-zoomed the app keeps the layout's height and doesn't move,
// so zooming in to read never squeezes it.
export function viewportFrame(v: Viewport): { height: number; shift: number; keyboard: boolean } {
  const layout = Math.round(v.layoutHeight > 0 ? v.layoutHeight : v.height);
  if (!(v.height > 0) || v.scale > 1.01) return { height: layout, shift: 0, keyboard: false };
  const height = Math.round(v.height);
  return { height, shift: Math.max(0, Math.round(v.pageTop || 0)), keyboard: layout - height > 120 };
}

// ---- native chat -----------------------------------------------------------

type ChatPosition = { offset: number; index: number };
type NativeChatItem = { id: string; kind: string; text?: string; truncated?: boolean };
type ChatRow = {
  id: string;
  kind: string;
  calls?: { id?: string; tool?: string; running?: boolean; background?: boolean }[];
};

function nativeToolTransition(current: ChatRow, incoming: ChatRow, live = false): boolean | undefined {
  if (current.kind !== 'tools' || incoming.kind !== 'tools' || current.calls?.length !== 1 || incoming.calls?.length !== 1) return;
  const [before] = current.calls;
  const [after] = incoming.calls;
  if (before.background && !after.background) return false;
  if (before.running && !after.running) return true;
  if (!before.running && after.running) {
    // Codex can report a shell call returning before it identifies the
    // call's still-running background process.
    return live && !before.background && after.background === true &&
      before.tool === 'Bash' && after.tool === before.tool && !!before.id && before.id === after.id;
  }
}

// Keep the first position assigned to an ID. Live items replace existing
// rows, but an old page only replaces a running row with its terminal result.
export function mergeChatItems<T extends ChatRow>(current: T[], incoming: T[], session?: string, prepend = false): T[] {
  if (!incoming.length) return current;
  let items = current;
  const positions = incoming.length > 1 ? new Map(current.map((it, i) => [it.id, i])) : undefined;
  const older: T[] = [];
  const olderPositions = new Map<string, number>();
  for (const item of incoming) {
    if (session !== undefined && !belongsToNativeChat(item.id, session)) continue;
    const index = positions ? positions.get(item.id) ?? -1 : current.findIndex((it) => it.id === item.id);
    if (index >= 0) {
      const transition = session === undefined ? undefined : nativeToolTransition(items[index], item, !prepend);
      if (transition === false || (prepend && transition !== true) || items[index] === item) continue;
      if (items === current) items = current.slice();
      items[index] = item;
    } else if (prepend) {
      const old = olderPositions.get(item.id);
      if (old === undefined) {
        olderPositions.set(item.id, older.length);
        older.push(item);
      } else if (session !== undefined && nativeToolTransition(older[old], item) === true) {
        older[old] = item;
      }
    } else {
      if (items === current) items = current.slice();
      positions?.set(item.id, items.length);
      items.push(item);
    }
  }
  return older.length ? [...older, ...items] : items;
}

export type NativeEcho = {
  id: number; text: string; after?: ChatPosition; expiresAt?: number; queued?: string; notice?: string;
  deliveredItem?: string;
};

export type NativeOutboxStatus = {
  state: 'queued' | 'sent' | 'failed' | 'cancelled' | 'unknown'; error?: string;
};

export const isNativeSlashCommand = (text: string) => /^\/[a-zA-Z][a-zA-Z0-9_:-]*(?:\s|$)/.test(text.trim());

export function resolveNativeOutbox(echo: NativeEcho, queued: string, status: NativeOutboxStatus, expiresAt: number): NativeEcho | null {
  if (echo.queued !== queued) return echo;
  switch (status.state) {
    case 'sent': return { ...echo, queued: undefined, expiresAt };
    case 'cancelled': return null;
    case 'failed': return { ...echo, queued: undefined, notice: status.error || 'Queued message failed to send' };
    case 'unknown': return { ...echo, queued: undefined, notice: 'Queued message status unknown' };
    default: return echo;
  }
}

// Native transcript IDs end in a byte offset and an index within that line.
// Unlike a list index, this position doesn't move when earlier pages load.
function chatPosition(id: string): ChatPosition | undefined {
  const match = /:(\d+):(\d+)$/.exec(id);
  if (match) return { offset: Number(match[1]), index: Number(match[2]) };
}

const compareChatPositions = (a: ChatPosition, b: ChatPosition) => a.offset - b.offset || a.index - b.index;
const echoText = (text: string) => text.trim().replace(/\s+/g, ' ');

export function nativeEchoAfter(items: NativeChatItem[]): ChatPosition | undefined {
  return items.reduce<ChatPosition | undefined>((last, it) => {
    const position = chatPosition(it.id);
    return position && (!last || compareChatPositions(position, last) > 0) ? position : last;
  }, undefined);
}

export function reconcileNativeEchoes(pending: NativeEcho[], items: NativeChatItem[], displayOnly = false, keepDelivered = false): NativeEcho[] {
  if (!pending.length) return pending;
  const users = items.flatMap((it) => {
    if (it.kind !== 'user' || !it.text) return [];
    const position = chatPosition(it.id);
    return position ? [{ ...it, position, normalized: echoText(it.text) }] : [];
  }).sort((a, b) => compareChatPositions(a.position, b.position));
  const usersByID = new Map(users.map(it => [it.id, it]));
  let matched: ChatPosition | undefined;
  const unconfirmed = new Set<string>();
  const remaining = pending.flatMap((echo) => {
    if (echo.notice) return [echo];
    const normalized = echoText(echo.text);
    const matchesText = (it: typeof users[number]) =>
      it.normalized === normalized || (!!it.truncated && !!it.normalized && normalized.startsWith(it.normalized));
    if (echo.deliveredItem) {
      // A transcript replacement can reuse an ID for a different message.
      const original = usersByID.get(echo.deliveredItem);
      if (!original || !matchesText(original)) return [];
      if (!matched || compareChatPositions(original.position, matched) > 0) matched = original.position;
      return [echo];
    }
    const after = matched && (!echo.after || compareChatPositions(matched, echo.after) > 0) ? matched : echo.after;
    // A transcript entry can arrive before the send or outbox response.
    // Wait for confirmation before spending it on an identical pending send.
    // For display, hide an echo already visible in the transcript while
    // retaining its receipt in state until the response arrives.
    if ((!echo.expiresAt && (!displayOnly || echo.queued)) || unconfirmed.has(normalized)) {
      unconfirmed.add(normalized);
      return [after === echo.after ? echo : { ...echo, after }];
    }
    const found = users.find(it => (!after || compareChatPositions(it.position, after) > 0) && matchesText(it));
    if (!found) return [after === echo.after ? echo : { ...echo, after }];
    matched = found.position;
    return keepDelivered ? [{ ...echo, deliveredItem: found.id, expiresAt: undefined }] : [];
  });
  return remaining.length !== pending.length || remaining.some((echo, index) => echo !== pending[index]) ? remaining : pending;
}

// ---- @mentions -----------------------------------------------------------------

export type Person = { login: string; name?: string; asks?: any[]; style?: any[]; blocks?: any[] };

// A person as shown: their name, else their login; and their first name.
export const display = (t: Person) => (t.name || '').trim() || t.login || '';
export const firstName = (t: Person) => display(t).split(/\s+/)[0] || t.login || '';
// Whether a teammate's profile is built: only they can be asked.
export const hasProfile = (t: Person) => (t.asks || []).length + (t.style || []).length + (t.blocks || []).length > 0;
const same = (a?: string, b?: string) => !!a && !!b && a.toLowerCase() === b.toLowerCase();

// What the @ list filters by: the name typed after a leading "@", up to a
// space. null when the list shouldn't show.
export function mentionQuery(text: string): string | null {
  if (!text.startsWith('@')) return null;
  const rest = text.slice(1);
  return /[\s]/.test(rest) ? null : rest;
}

// The teammates the @ list offers: the pair first, then everyone else with
// a profile whose first name, login or name starts with the query.
export function mentionCandidates<T extends Person>(query: string, pair: string | undefined, people: T[]): T[] {
  const q = query.toLowerCase();
  const found = people.filter(hasProfile).filter((t) => !q || firstName(t).toLowerCase().startsWith(q)
    || t.login.toLowerCase().startsWith(q) || display(t).toLowerCase().startsWith(q));
  return [...found.filter((t) => same(t.login, pair)), ...found.filter((t) => !same(t.login, pair))];
}

// Where a message goes: to a teammate, when it starts with @ and their
// first name or login, with the question after it; else null (the agent).
// The pair wins a first name two people share.
export function mentionRoute(text: string, pair: string | undefined, people: Person[]): { login: string; question: string } | null {
  const t = text.trim();
  if (!t.startsWith('@')) return null;
  const name = /^@(\S+)/.exec(t)?.[1] || '';
  if (!name) return null;
  const matches = people.filter(hasProfile).filter((p) => same(firstName(p), name) || same(p.login, name));
  const who = matches.find((p) => same(p.login, pair)) || matches[0];
  if (!who) return null;
  return { login: who.login, question: t.slice(name.length + 1).trim() };
}

// ---- approvals -----------------------------------------------------------------

export type ApprovalLike = { id: string; work: string; kind: string; summary: string; created?: number; repo?: string; space?: string; title?: string; draft?: boolean; machine?: string };

// "open a PR", "open a draft PR", "create a ticket", "move this work".
export function approvalVerb(a: ApprovalLike) {
  if (a.kind === 'pr_create') return a.draft ? 'open a draft PR' : 'open a PR';
  if (a.kind === 'ticket_create') return 'create a ticket';
  if (a.kind === 'work_move') return 'move this task';
  if (a.kind === 'repo_secrets') return 'copy secrets';
  return 'do something';
}
// " in billing-service", " in Jira WEB" or " to mini", or "".
export function approvalPlace(a: ApprovalLike) {
  if (a.kind === 'repo_secrets') return ' of ' + a.repo + ' to ' + a.machine;
  if (a.repo) return ' in ' + a.repo;
  if (a.space) return ' in Jira ' + a.space;
  if (a.machine) return ' to ' + a.machine;
  return '';
}
// The PR's title, the ticket's summary or the move's reason; the whole
// summary without one.
export const approvalTitle = (a: ApprovalLike) => a.title || (a.kind === 'work_move' ? 'no reason given' : a.summary);

// Every waiting approval of every work, oldest first, with whether its
// work's machine is offline.
export function pendingApprovals(works: { id: string; offline?: boolean; approvals?: ApprovalLike[] }[]): { workId: string; offline: boolean; a: ApprovalLike }[] {
  const out = works.flatMap((w) => (w.approvals || []).map((a) => ({ workId: w.id, offline: !!w.offline, a })));
  return out.sort((x, y) => (x.a.created || 0) - (y.a.created || 0) || (x.a.id < y.a.id ? -1 : x.a.id > y.a.id ? 1 : 0));
}

// ---- deliveries ----------------------------------------------------------------

// How a card's message to the agent went, in words: sending, failed (with
// Send again) or delivered. A card from before deliveries were kept has no
// state: it says what the card gives (fallback), or nothing.
export function deliveryLine(d: { state?: string; error?: string } | undefined | null, fallback?: string):
  { kind: 'sending' | 'failed' | 'sent' | 'none'; text: string; why?: string } {
  if (d?.state === 'sending') return { kind: 'sending', text: 'Sending to the agent…' };
  if (d?.state === 'failed') return { kind: 'failed', text: "Didn't reach the agent", why: d.error ? 'Why: ' + d.error : undefined };
  if (d?.state === 'delivered') return { kind: 'sent', text: '✓ Sent to the agent' };
  if (fallback === undefined) return { kind: 'none', text: '' };
  return { kind: 'sent', text: fallback };
}

// ---- pairing -------------------------------------------------------------------

export type PairItemLike = { kind: string; say?: string; ignored?: boolean; sent?: boolean; delivery?: any; queued?: boolean; via?: string; file?: string; line?: number };

// Whether Send all takes an item: a concern or question with words, not
// put away, sent or queued for auto-send yet (api.PairSendable).
export const pairSendable = (it: PairItemLike) =>
  (it.kind === 'concern' || it.kind === 'question') && !!it.say && !it.ignored && !it.sent && !it.delivery && !it.queued;

// The label over an item: CONCERN, QUESTION, NICE, ANSWER.
export function pairLabel(it: PairItemLike) {
  if (it.kind === 'answer') return it.via === 'agent' ? 'ANSWERED THE AGENT' : 'ANSWER';
  return (it.kind || '').toUpperCase();
}

// "sender.go:88": where in the diff an item is about.
export function pairPlace(it: PairItemLike): string {
  if (!it.file) return '';
  const name = it.file.split('/').pop() || it.file;
  return it.line && it.line > 0 ? name + ':' + it.line : name;
}

// What the pair is doing while a chime-in runs.
export function pairReading(trigger?: string) {
  switch (trigger) {
    case 'plan': return 'reading the plan';
    case 'commit': return 'looking before the commit';
    case 'pr': return 'looking before the PR';
    case 'stuck': return 'looking at what keeps failing';
  }
  return 'reading the changes';
}

export const CHATTINESS: [string, string, string][] = [
  ['quiet', 'Quiet', "Only concerns they'd hold a PR for"],
  ['normal', 'Normal', 'Concerns and questions, no small points'],
  ['chatty', 'Chatty', 'Everything, small points and good calls included'],
];

// "billing-service #640" for a PR's address; the address otherwise.
export function shortLink(u: string) {
  const m = /^https?:\/\/[^/]+\/[^/]+\/([^/]+)\/pull\/(\d+)/.exec(u);
  return m ? `${m[1]} #${m[2]}` : u;
}

// A repo's PRs as stacks: a PR whose base is another listed PR's head goes
// right under it, one level deeper (shown at most 4 deep). Roots and
// siblings keep their order. Duplicate heads or a cycle leave it flat.
export function prStacks<P extends { base?: string; head?: string }>(prs: P[]): { pr: P; depth: number }[] {
  const flat = prs.map((pr) => ({ pr, depth: 0 }));
  const byHead = new Map<string, number>();
  for (let i = 0; i < prs.length; i++) {
    const h = prs[i].head;
    if (!h) continue;
    if (byHead.has(h)) return flat;
    byHead.set(h, i);
  }
  const parent = prs.map((p, i) => { const j = p.base ? byHead.get(p.base) : undefined; return j === undefined || j === i ? -1 : j; });
  const out: { pr: P; depth: number }[] = [];
  const walk = (i: number, d: number) => {
    out.push({ pr: prs[i], depth: Math.min(d, 4) });
    parent.forEach((p, k) => { if (p === i) walk(k, d + 1); });
  };
  parent.forEach((p, i) => { if (p < 0) walk(i, 0); });
  // A cycle has no root, so its PRs were never reached.
  return out.length === prs.length ? out : flat;
}

// A pairing with an item the daemon answered with put in: replaced in
// place, added at the end, or taken out once ignored. Another teammate's
// answer (asked from the composer) isn't the pair's, so it stays out.
export function mergePairItem<P extends { login?: string; items?: any[] }>(p: P | null | undefined, it: { id: string; login: string; ignored?: boolean }): P | null | undefined {
  if (!p || !same(p.login, it.login)) return p;
  const items = (p.items || []).slice();
  const i = items.findIndex((x) => x.id === it.id);
  if (i >= 0) { if (it.ignored) items.splice(i, 1); else items[i] = it; } else if (!it.ignored) items.push(it);
  return { ...p, items };
}

// The newest item's time, and how many came after the user last looked.
export const pairNewest = (items: { at?: number }[]) => items.reduce((m, x) => Math.max(m, x.at || 0), 0);
// The user's own questions (from the tab or the composer) don't count.
export const pairUnread = (items: { at?: number; via?: string; state?: string }[], seen: number) =>
  items.filter((x) => (x.at || 0) > seen && x.via !== 'tab' && x.via !== 'composer' && x.state !== 'thinking').length;

// ---- markdown ------------------------------------------------------------

// A small markdown renderer for the agent's replies: everything is escaped,
// and only these tags are made: headings, paragraphs, lists, quotes, code,
// tables, bold, italic, inline code and http(s) links.
const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

export const remoteLoopbackHint = 'Open this address on the machine running the task.';

export function isLoopbackURL(href: string): boolean {
  try {
    const host = new URL(href, 'https://lasagna.invalid').hostname.replace(/\.$/, '');
    return host === 'localhost' || host.endsWith('.localhost') || host === '0.0.0.0' ||
      /^127(?:\.\d{1,3}){3}$/.test(host) || host === '[::1]' || host === '[::]' ||
      /^\[::ffff:7f[0-9a-f]{2}:[0-9a-f]+\]$/.test(host) || host === '[::ffff:0:0]';
  } catch { return false; }
}

// Turn loopback addresses printed by an agent into links without changing
// their text or treating an arbitrary hostname as local.
export function localChatLinks(text: string): { text: string; href?: string }[] {
  const pattern = /(?:^|[\s(\[<])((https?:\/\/)?(localhost|127\.0\.0\.1|\[::1\])(?=[:/?#\s)\]>]|$)([^\s<>"'`\\]*))/gi;
  const parts: { text: string; href?: string }[] = [];
  let offset = 0;
  for (const match of text.matchAll(pattern)) {
    const [, raw, scheme, host, suffix] = match;
    const tail = suffix.replace(/[.,;!?)\]}]+$/, '');
    if (!scheme && !/^:\d+(?:[/?#]|$)/.test(tail)) continue;
    const url = (scheme || '') + host + tail;
    const candidate = (scheme || 'http://') + host + tail;
    try {
      const address = new URL(candidate);
      if (!['localhost', '127.0.0.1', '[::1]'].includes(address.hostname) || address.username || address.password) continue;
    } catch { continue; }
    const start = match.index! + match[0].length - raw.length;
    if (start > offset) parts.push({ text: text.slice(offset, start) });
    parts.push({ text: url, href: candidate });
    offset = start + url.length;
  }
  if (offset < text.length) parts.push({ text: text.slice(offset) });
  return parts;
}

// A line's inline markup. Code spans and links are made first and held as
// \u0000<n>\u0000 placeholders, so bold and italic never reach inside them
// (an underscore in a URL stays one); the text can't hold one of its own,
// as NULs are dropped first.
function inline(src: string, loopback: boolean): string {
  const held: { html: string; label: string }[] = [];
  const hold = (html: string, label = html) => { held.push({ html, label }); return `\u0000${held.length - 1}\u0000`; };
  const put = (s: string, key: 'html' | 'label' = 'html') => s.replace(/\u0000(\d+)\u0000/g, (_m, i) => held[+i][key]);
  const anchor = (text: string, href: string, rel = 'noopener noreferrer') => !loopback && isLoopbackURL(href)
    ? `<span title="${remoteLoopbackHint}">${text}</span>`
    : `<a href="${esc(href)}" target="_blank" rel="${rel}">${text}</a>`;
  const local = (text: string, link: (text: string, href: string) => string) =>
    localChatLinks(text).map(p => p.href ? link(esc(p.text), p.href) : esc(p.text)).join('');
  let s = src.replace(/\u0000/g, '').replace(/`([^`]+)`/g, (_m, c) =>
    hold(`<code>${local(c, anchor)}</code>`, `<code>${esc(c)}</code>`));
  s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)\u0000]+)\)/g, (_m, t, u) => hold(anchor(put(emphasis(esc(t)), 'label'), u, 'noopener')));
  return put(emphasis(local(s, (text, href) => hold(anchor(text, href)))));
}
function emphasis(s: string): string {
  s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  s = s.replace(/(^|[\s(])\*([^*\s][^*]*)\*/g, '$1<em>$2</em>');
  return s.replace(/(^|[\s(])_([^_\s][^_]*)_(?=[\s.,;:)!?]|$)/g, '$1<em>$2</em>');
}

export function markdown(src: string, loopback = true): string {
  const lines = (src || '').replace(/\r/g, '').split('\n');
  const out: string[] = [];
  let i = 0;
  const cells = (l: string) => l.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());
  const markup = (text: string) => inline(text, loopback);
  while (i < lines.length) {
    const l = lines[i];
    if (/^\s*```/.test(l)) {
      const body: string[] = [];
      i++;
      while (i < lines.length && !/^\s*```/.test(lines[i])) body.push(lines[i++]);
      i++;
      out.push(`<pre><button type="button" class="copy" data-copy aria-label="Copy code">Copy</button><code>${esc(body.join('\n'))}</code></pre>`);
      continue;
    }
    if (/^\s*$/.test(l)) { i++; continue; }
    const hm = /^(#{1,6})\s+(.*)$/.exec(l);
    if (hm) { const n = Math.min(3, hm[1].length); out.push(`<h${n}>${markup(hm[2])}</h${n}>`); i++; continue; }
    if (l.includes('|') && i + 1 < lines.length && /^\s*\|?\s*:?-{2,}/.test(lines[i + 1])) {
      const head = cells(l);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].includes('|') && lines[i].trim()) rows.push(cells(lines[i++]));
      out.push('<div class="tbl"><table><thead><tr>' + head.map((c) => `<th>${markup(c)}</th>`).join('') + '</tr></thead><tbody>' +
        rows.map((r) => '<tr>' + r.map((c) => `<td>${markup(c)}</td>`).join('') + '</tr>').join('') + '</tbody></table></div>');
      continue;
    }
    if (/^\s*>/.test(l)) {
      const q: string[] = [];
      while (i < lines.length && /^\s*>/.test(lines[i])) q.push(lines[i++].replace(/^\s*>\s?/, ''));
      out.push(`<blockquote>${markup(q.join(' '))}</blockquote>`);
      continue;
    }
    if (/^\s*([-*+]|\d+[.)])\s+/.test(l)) {
      const ordered = /^\s*\d/.test(l);
      const items: string[] = [];
      while (i < lines.length && /^\s*([-*+]|\d+[.)])\s+/.test(lines[i])) {
        let it = lines[i++].replace(/^\s*([-*+]|\d+[.)])\s+/, '');
        while (i < lines.length && /^\s{2,}\S/.test(lines[i]) && !/^\s*([-*+]|\d+[.)])\s+/.test(lines[i])) it += ' ' + lines[i++].trim();
        items.push(`<li>${markup(it)}</li>`);
      }
      out.push(ordered ? `<ol>${items.join('')}</ol>` : `<ul>${items.join('')}</ul>`);
      continue;
    }
    const p: string[] = [];
    while (i < lines.length && lines[i].trim() && !/^\s*(```|#{1,6}\s|>|[-*+]\s|\d+[.)]\s)/.test(lines[i])) {
      if (lines[i].includes('|') && i + 1 < lines.length && /^\s*\|?\s*:?-{2,}/.test(lines[i + 1])) break;
      p.push(lines[i++]);
    }
    if (p.length) out.push(`<p>${markup(p.join(' '))}</p>`);
    else i++;
  }
  return out.join('');
}
