// The web UI's rules that need no page: how tall the app is while a
// phone's keyboard is up, where an @mention goes, how an approval and a
// delivery read, and which pair items Send all takes. Kept free of the DOM
// and of Preact so route_test.go can run them in node.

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

// ---- @mentions -----------------------------------------------------------------

export type Person = { login: string; name?: string; asks?: any[]; style?: any[]; blocks?: any[] };

const displayOf = (t: Person) => (t.name || '').trim() || t.login;
export const firstNameOf = (t: Person) => displayOf(t).split(/\s+/)[0] || t.login;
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
  const found = people.filter(hasProfile).filter((t) => !q || firstNameOf(t).toLowerCase().startsWith(q)
    || t.login.toLowerCase().startsWith(q) || displayOf(t).toLowerCase().startsWith(q));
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
  const matches = people.filter(hasProfile).filter((p) => same(firstNameOf(p), name) || same(p.login, name));
  const who = matches.find((p) => same(p.login, pair)) || matches[0];
  if (!who) return null;
  return { login: who.login, question: t.slice(name.length + 1).trim() };
}

// ---- approvals -----------------------------------------------------------------

export type ApprovalLike = { id: string; work: string; kind: string; summary: string; created?: number; repo?: string; space?: string; title?: string; draft?: boolean };

// "open a PR", "open a draft PR", "create a ticket".
export function approvalVerb(a: ApprovalLike) {
  if (a.kind === 'pr_create') return a.draft ? 'open a draft PR' : 'open a PR';
  if (a.kind === 'ticket_create') return 'create a ticket';
  return 'do something';
}
// " in billing-service" or " in Jira WEB", or "".
export function approvalPlace(a: ApprovalLike) {
  if (a.repo) return ' in ' + a.repo;
  if (a.space) return ' in Jira ' + a.space;
  return '';
}
// The PR's title or the ticket's summary; the whole summary without one.
export const approvalTitle = (a: ApprovalLike) => a.title || a.summary;

// Every waiting approval of every work, oldest first, with whether its
// work's machine is offline.
export function pendingApprovals(works: { id: string; offline?: boolean; approvals?: ApprovalLike[] }[]): { workId: string; offline: boolean; a: ApprovalLike }[] {
  const out = works.flatMap((w) => (w.approvals || []).map((a) => ({ workId: w.id, offline: !!w.offline, a })));
  return out.sort((x, y) => (x.a.created || 0) - (y.a.created || 0) || (x.a.id < y.a.id ? -1 : x.a.id > y.a.id ? 1 : 0));
}

// A work's own Approvals setting, as its details say it.
export function autoApproveText(v?: string) {
  return v === 'on' ? 'Auto-approve on for this work' : v === 'off' ? 'Always ask for this work' : 'As in Settings › Approvals';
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
