// Pairing: a teammate, simulated from their reviews, watches a work and
// chimes in. The details panel gets a tab for them (Details | Dana) with
// what they said, Send all and Auto-send, and a box to ask them; the chat
// shows questions put to them from the composer (@Dana …) or by the agent.
// As the Mac app's PairViews.
import { h, Fragment } from 'preact';
import { useState, useEffect, useRef } from 'preact/hooks';
import { api, enc, wpath, fail, ls, Sheet, Switch, SentLine } from './common';
import { Avatar, firstName, display, possessive, profileOf } from './teammates';
import {
  pairSendable, pairLabel, pairPlace, pairReading, CHATTINESS, shortLink, mergePairItem, pairNewest, pairUnread,
  hasProfile, mentionCandidates,
} from './logic';

export type Pairing = { work: string; login?: string; name?: string; avatar?: boolean; chattiness?: string; watching?: string; auto_send?: boolean; items?: any[]; why?: string };
type SetPair = (p: Pairing) => void;

const ppath = (id: string) => wpath(id) + '/pair';
const remote = (w: any) => !!w?.node || (w?.id || '').includes(':');

// Why a work can't have a pair, or '' when it can. Pairing runs where the
// teammates are, this machine.
export function pairBlocker(w: any, tms: any[] | null): string {
  if (remote(w)) return 'Pairing runs on this Mac only for now';
  if (!(tms || []).some(hasProfile)) return (tms || []).length ? 'No review profile is built yet' : 'Add a review profile first';
  return '';
}

// The teammates who can pair, those who know the work's repos first, each
// with a "knows billing/" hint when they do.
export function pairPeople(tms: any[] | null, repos: string[]): { t: any; hint: string }[] {
  const short = new Set(repos.map((r) => (r.split('/').pop() || r).toLowerCase()));
  const all = (tms || []).filter(hasProfile).map((t) => {
    const a = (t.areas || []).find((x: any) => short.has((String(x.repo).split('/').pop() || '').toLowerCase()));
    return { t, hint: a ? 'knows ' + a.path : '' };
  });
  return [...all.filter((x) => x.hint), ...all.filter((x) => !x.hint)];
}

export async function startPair(id: string, login: string, onPair: SetPair, chattiness?: string) {
  try { onPair(await api(ppath(id), { method: 'POST', body: { login, chattiness } })); } catch (e) { fail(e); }
}
export async function endPair(id: string, onPair: SetPair) {
  try { onPair(await api(ppath(id), { method: 'DELETE' })); } catch (e) { fail(e); }
}
// Puts a question to the pair (from the tab) or, from the composer, to any
// teammate. The answer fills in on events.
export async function askPair(id: string, question: string, via: string, login?: string): Promise<any> {
  return api(ppath(id) + '/ask', { method: 'POST', body: { login: login || undefined, question, via } });
}

// How far the user has seen a work's pair thread, kept in this browser.
const seenKey = (id: string) => 'pairSeen.' + id;
export const pairSeen = (id: string) => Number(ls.get(seenKey(id))) || 0;
export function markPairSeen(id: string, items: any[]) {
  const n = pairNewest(items);
  if (n > pairSeen(id)) ls.set(seenKey(id), String(n));
}
export const unreadFor = (id: string, p?: Pairing | null) => pairUnread(p?.items || [], pairSeen(id));

// The pair's avatar, at a size.
export const PairFace = ({ p, size = 16 }: { p: any; size?: number }) => <Avatar t={{ login: p.login, name: p.name, avatar: p.avatar }} size={size} />;

// The details panel's tab bar while someone pairs: Details | <Name>, with
// how much they said since the user last looked, and the pairing's menu.
export function PairTabs({ w, tab, setTab, unread, onPair, tms }: any) {
  const [menu, setMenu] = useState(false);
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!menu) return;
    const off = (e: any) => { if (ref.current && !ref.current.contains(e.target)) setMenu(false); };
    window.addEventListener('pointerdown', off);
    return () => window.removeEventListener('pointerdown', off);
  }, [menu]);
  const pair = w.pair;
  const others = pairPeople(tms, (w.repos || []).map((r: any) => r.name)).filter((x) => x.t.login.toLowerCase() !== pair.login.toLowerCase());
  return (
    <div class="pair-tabs" role="tablist" aria-label="Details or pair">
      <button role="tab" aria-selected={tab === 'details'} class={'tabb' + (tab === 'details' ? ' on' : '')} onClick={() => setTab('details')}>Details</button>
      <button role="tab" aria-selected={tab === 'pair'} class={'tabb' + (tab === 'pair' ? ' on' : '')} onClick={() => setTab('pair')}>
        <PairFace p={pair} size={16} /> {profileOf(firstName(pair))}
        {unread > 0 && <span class="unread" aria-label={unread + ' new'}>{unread}</span>}
      </button>
      <span class="grow" />
      <span ref={ref} style="position:relative">
        <button class="icon" aria-label="Pairing options" aria-haspopup="menu" aria-expanded={menu} onClick={() => setMenu(!menu)}>⋯</button>
        {menu && (
          <div class="pop" role="menu" style="right:0;top:calc(100% + 4px);min-width:220px">
            {others.length > 0 && <div class="pop-h">Pair with</div>}
            {others.map(({ t, hint }) => (
              <button key={t.login} role="menuitem" onClick={() => { setMenu(false); startPair(w.id, t.login, onPair); }}>
                <Avatar t={t} size={18} />{profileOf(display(t))}{hint && <span class="faint small">· {hint}</span>}</button>
            ))}
            {others.length > 0 && <hr />}
            <button role="menuitem" onClick={() => { setMenu(false); endPair(w.id, onPair); setTab('details'); }}>End pairing with {profileOf(firstName(pair))}</button>
            <button role="menuitem" onClick={() => { setMenu(false); window.dispatchEvent(new CustomEvent('lasagna:open-teammate', { detail: pair.login })); }}>Open {possessive(firstName(pair))} review profile</button>
          </div>
        )}
      </span>
    </div>
  );
}

// The pair's tab: what they chimed in with and the questions put to them,
// oldest first like a chat, Send all and Auto-send, and a box to ask them.
export function PairTab({ w, p, onPair }: { w: any; p: Pairing | null | undefined; onPair: SetPair }) {
  const pair = w.pair;
  const items = p?.items || [];
  const [q, setQ] = useState('');
  const [offer, setOffer] = useState(0);
  const [busy, setBusy] = useState(false);
  const list = useRef<HTMLDivElement>(null);
  const ro = !!w.offline;
  const who = firstName(pair);
  const chat = p?.chattiness || pair.chattiness || 'normal';
  const waiting = items.filter(pairSendable).length;
  const newest = [...items].reverse().find((x) => x.kind !== 'answer')?.id;
  useEffect(() => { markPairSeen(w.id, items); }, [w.id, pairNewest(items)]);
  useEffect(() => { const el = list.current; if (el) el.scrollTop = el.scrollHeight; }, [w.id, items.length, p?.watching]);
  const sendAll = async () => {
    setBusy(true);
    try { onPair(await api(ppath(w.id) + '/send-all', { method: 'POST' })); } catch (e) { fail(e); } finally { setBusy(false); }
  };
  const setAuto = async (on: boolean) => {
    if (p) onPair({ ...p, auto_send: on });
    try {
      onPair(await api(ppath(w.id), { method: 'PATCH', body: { auto_send: on } }));
      if (on && waiting > 0) setOffer(waiting);
    } catch (e) { fail(e); }
  };
  const ask = async (e: Event) => {
    e.preventDefault();
    const t = q.trim();
    if (!t) return;
    setQ('');
    try { const it = await askPair(w.id, t, 'tab'); onPair(mergePairItem(p, it) as Pairing); } catch (err) { fail(err); setQ(t); }
  };
  return (
    <div class="pair-tab">
      <div class="pair-head">
        <span class="small muted" title={`A simulation from ${possessive(who)} GitHub reviews, not ${who}. Nothing is posted anywhere as them.`}>Pairing · {possessive(who)} review profile (simulated)</span>
        <span class="seg pair-chat" role="radiogroup" aria-label="How much they say">
          {CHATTINESS.map(([k, l, help]) => (
            <button key={k} role="radio" aria-checked={chat === k} class={'tabb' + (chat === k ? ' on' : '')} title={help} disabled={ro}
              onClick={() => chat !== k && startPair(w.id, pair.login, onPair, k)}>{l}</button>
          ))}
        </span>
      </div>
      <div class="pair-send">
        <span class="row small muted" style="flex-wrap:nowrap" title="Send each new concern or question to the agent on its own, together as one checklist at its next prompt. Nice points are never sent on their own.">
          <Switch on={!!p?.auto_send} disabled={ro || !p} label="Auto-send" onChange={setAuto} /> Auto-send
        </span>
        <span class="grow" />
        <button class={'btn' + (waiting ? ' primary' : '')} disabled={!waiting || ro || busy} onClick={sendAll}
          title="Send every concern and question not sent yet to the agent as one checklist">{waiting ? `Send all (${waiting})` : 'Send all'}</button>
      </div>
      <div class="pair-list" ref={list}>
        {!p && <div class="empty"><span class="spin" /></div>}
        {p && items.length === 0 && <div class="small faint">{possessive(who)} review profile watches the work as it goes and notes what {who} usually raises: on the plan, as code lands, before commits and PRs, and when the agent looks stuck. Ask it anything below.</div>}
        {items.map((it) => it.kind !== 'answer' ? <PairNoteCard key={it.id} it={it} w={w} newest={it.id === newest} onPair={onPair} p={p} />
          : it.via === 'agent' ? <PairAgentCard key={it.id} it={it} /> : <PairQA key={it.id} it={it} w={w} pair={pair} />)}
        {p?.watching && <div class="row small muted"><PairFace p={pair} size={22} /> {profileOf(who)} is {pairReading(p.watching)}…</div>}
      </div>
      <form class="pair-ask" onSubmit={ask}>
        <label for="pair-q" class="sr">Ask {profileOf(who)}</label>
        <input id="pair-q" class="field" value={q} disabled={ro} placeholder={`Ask ${profileOf(who)}…`} enterkeyhint="send" onInput={(e: any) => setQ(e.target.value)} />
        <button class="btn" type="submit" disabled={!q.trim() || ro}>Ask</button>
      </form>
      {offer > 0 && (
        <Sheet title="Send the waiting too?" onClose={() => setOffer(0)}>
          <h2>{offer === 1 ? 'Send the 1 waiting too?' : `Send the ${offer} waiting too?`}</h2>
          <p class="muted" style="margin:0">Auto-send takes what {who} raises from now on. What already waits can go now, as one checklist.</p>
          <div class="acts">
            <button class="btn" onClick={() => setOffer(0)}>Not now</button>
            <button class="btn primary" onClick={() => { setOffer(0); sendAll(); }}>Send them</button>
          </div>
        </Sheet>
      )}
    </div>
  );
}

function itemAgo(at: number) {
  const s = Math.floor(Date.now() / 1000 - (at || 0));
  if (s < 60) return 'just now';
  if (s < 3600) return Math.floor(s / 60) + ' min ago';
  if (s < 86400) return Math.floor(s / 3600) + 'h ago';
  return new Date(at * 1000).toLocaleDateString();
}

const Evidence = ({ list }: { list?: string[] }) => (list || []).length ? (
  <div class="small row" style="gap:6px"><span class="faint">e.g.</span>
    {(list || []).map((u) => <a key={u} href={u} target="_blank" rel="noopener" title={u}>{shortLink(u)}</a>)}</div>
) : null;

async function itemAction(it: any, action: string, p: Pairing | null | undefined, onPair: SetPair) {
  try {
    const next = await api(wpath(it.work) + '/pair/items/' + enc(it.id) + '/' + action, { method: 'POST' });
    if (p) onPair(mergePairItem(p, next) as Pairing);
  } catch (e) { fail(e); }
}

// Send to agent, or once sent, how that went.
export function SendToAgent({ it, w, p, onPair }: { it: any; w: any; p?: Pairing | null; onPair?: SetPair }) {
  const [busy, setBusy] = useState(false);
  if (it.sent) return <SentLine workId={w.id} card={it.id} d={it.delivery} ro={!!w.offline} fallback="✓ Sent to the agent" />;
  if (it.queued) return <span class="small muted" title="Auto-send is on: this goes with the others as one checklist once the agent is at its prompt">◷ Queued for the agent's next prompt</span>;
  return (
    <button class="btn primary" disabled={busy || !!w.offline || !it.say}
      onClick={async () => { setBusy(true); await itemAction(it, 'send', p, onPair || (() => {})); setBusy(false); }}>Send to agent</button>
  );
}

// A chime-in: CONCERN · sender.go:88 · just now, what they say, the
// profile line it's based on, and Send to agent, Ask why and Ignore.
function PairNoteCard({ it, w, newest, p, onPair }: any) {
  const place = pairPlace(it);
  const color = it.kind === 'concern' ? 'c-warning' : it.kind === 'nice' ? 'c-success' : 'c-primary';
  const who = firstName(it);
  return (
    <div class={'surface pair-note' + (newest && !it.sent ? ' newest' : '')}>
      <div class="small ell"><b class={color}>{pairLabel(it)}</b>
        {place && <span class="muted" title={it.file}> · {place}</span>}<span class="muted"> · {itemAgo(it.at)}</span></div>
      <div class="pair-say">{it.say}</div>
      {it.from_text && <div class="small faint">From {profileOf(who)}: “{it.from_text}”</div>}
      {it.why_state === 'thinking' ? <div class="small muted"><span class="spin" /> {profileOf(who)} is thinking…</div>
        : it.why ? <div class="pair-why small"><div>{it.why}</div><Evidence list={it.evidence} /></div>
          : it.why_state === 'failed' ? <div class="small c-danger">Couldn't get an answer. Try again.</div> : null}
      <div class="row">
        <SendToAgent it={it} w={w} p={p} onPair={onPair} />
        {!it.why && <button class="btn" disabled={it.why_state === 'thinking' || !!w.offline} onClick={() => itemAction(it, 'why', p, onPair)}>Ask why</button>}
        <button class="btn quiet" disabled={!!w.offline} onClick={() => itemAction(it, 'ignore', p, onPair)}>Ignore</button>
      </div>
    </div>
  );
}

// A question asked in the tab, and the answer.
function PairQA({ it, w, pair }: any) {
  const who = firstName(it);
  return (
    <div class="pair-qa">
      <div class="bubble-row"><div class="bubble">{it.question}</div></div>
      {it.state === 'thinking' ? <div class="row small muted"><PairFace p={{ ...it, avatar: pair.avatar }} size={22} /> {profileOf(who)} is thinking…</div> : (
        <div class="row" style="align-items:flex-start;flex-wrap:nowrap">
          <PairFace p={{ ...it, avatar: pair.avatar }} size={22} />
          <div class="grow" style="display:flex;flex-direction:column;gap:6px">
            {it.state === 'failed' ? <div class="small c-danger">{it.error || 'No answer came.'}</div> : (
              <Fragment>
                <div class="pair-bubble">{it.say}<Evidence list={it.evidence} /></div>
                <div><SendToAgent it={it} w={w} /></div>
              </Fragment>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

// The agent asked the pair (ask_teammate): ANSWERED THE AGENT, the
// question and the answer.
function PairAgentCard({ it }: any) {
  const who = firstName(it);
  return (
    <div class="surface pair-note">
      <div class="small"><b class="c-primary">{pairLabel(it)}</b><span class="muted"> · {itemAgo(it.at)}</span></div>
      <div class="small muted">Asked: “{it.question}”</div>
      {it.state === 'thinking' ? <div class="small muted">{profileOf(who)} is thinking…</div>
        : it.state === 'failed' ? <div class="small c-danger">{it.error || 'No answer came.'}</div>
          : <div class="pair-say" style="color:var(--text2)">“{it.say}”</div>}
    </div>
  );
}

// A question to a teammate in the main chat. From the composer: the user's
// @-message, then the teammate's card with Send to agent and Reply. From the
// agent (ask_teammate): "Asked Dana: …" and her answer.
export function PairChatCard({ it, w, tms, onReply }: { it: any; w: any; tms: any[] | null; onReply: (text: string) => void }) {
  const q = it.pair || {};
  const who = firstName(q);
  const t = (tms || []).find((x) => x.login.toLowerCase() === (q.login || '').toLowerCase());
  const face = { login: q.login, name: q.name, avatar: t ? t.avatar : w.pair?.avatar };
  const answer = q.state === 'thinking' ? <span class="muted">{profileOf(who)} is thinking…</span>
    : q.state === 'failed' ? <span class="c-danger">{q.error || 'No answer came.'}</span> : null;
  if (q.via === 'agent') {
    return (
      <div class="pair-agent" title={`A simulation from ${possessive(who)} GitHub reviews, not ${who}`}>
        <div class="row muted" style="flex-wrap:nowrap;align-items:flex-start"><PairFace p={face} size={18} /><span>Asked {profileOf(who)}: “{q.question}”</span></div>
        <div class="pair-agent-a">{answer || <span style="color:var(--text2)">{profileOf(who)}: “{q.say}”</span>}</div>
      </div>
    );
  }
  return (
    <Fragment>
      <div class="bubble-row"><div class="bubble"><b class="pair-at">@{who}</b> {q.question}</div></div>
      <div class="pair-card">
        <div class="row" style="flex-wrap:nowrap"><PairFace p={face} size={22} /><b>{profileOf(who)}</b>
          <span class="small muted" title={`A simulation from ${possessive(who)} GitHub reviews. Nothing is posted anywhere as them.`}>simulated</span></div>
        {answer || (
          <Fragment>
            <div class="pair-say">{q.say}</div>
            <Evidence list={q.evidence} />
            <div class="row">
              <SendToAgent it={q} w={w} />
              <button class="btn" disabled={!!w.offline} onClick={() => onReply('@' + who + ' ')}>Reply to {profileOf(who)}</button>
            </div>
          </Fragment>
        )}
      </div>
    </Fragment>
  );
}

// The @ list above the composer: the pair first, then anyone else with a
// profile, for one question.
export function MentionList({ people, pair, pick, onPick }: { people: any[]; pair?: string; pick: number; onPick: (t: any) => void }) {
  return (
    <div class="pop slash mention" role="listbox" aria-label="Mentions">
      {people.map((t, i) => (
        <button key={t.login} role="option" aria-selected={i === pick} class={i === pick ? 'on' : ''} onMouseDown={(e: any) => { e.preventDefault(); onPick(t); }}>
          <Avatar t={t} size={18} /><span class="grow">{profileOf(display(t))}</span>
          <span class="small muted">{t.login.toLowerCase() === (pair || '').toLowerCase() ? 'pairing' : 'one question'}</span>
        </button>
      ))}
    </div>
  );
}

// The people the composer's @ list shows for what's typed.
export const mentionsFor = (q: string | null, w: any, tms: any[] | null) => {
  if (q === null || remote(w)) return [];
  const found = mentionCandidates(q, w.pair?.login, tms || []);
  if (found.length === 1 && firstName(found[0]).toLowerCase() === q.toLowerCase()) return [];
  return found.slice(0, 8);
};

// New work's "Pair with": no one, or a teammate (with a "knows" hint for
// the repo the summary names), and a note on what pairing does.
export function PairPicker({ tms, repo, login, setLogin }: { tms: any[] | null; repo: string; login: string; setLogin: (l: string) => void }) {
  const people = pairPeople(tms, repo ? [repo] : []);
  const picked = people.find((x) => x.t.login === login)?.t;
  return (
    <div style="display:flex;flex-direction:column;gap:8px">
      <label class="lbl" for="nw-pair">Pair with</label>
      <select id="nw-pair" class="field" value={login} onChange={(e: any) => setLogin(e.target.value)}>
        <option value="">No one</option>
        {people.map(({ t, hint }) => <option key={t.login} value={t.login}>{profileOf(display(t))}{hint ? ' · ' + hint : ''}</option>)}
      </select>
      {picked && <div class="small muted helpers-t" style="display:block">{possessive(firstName(picked))} review profile watches the work as it goes and notes what {firstName(picked)} usually raises: on the plan, as code lands, before commits and PRs. You and the agent can ask it anything. Simulated from {possessive(firstName(picked))} GitHub reviews; nothing is posted anywhere as them.</div>}
    </div>
  );
}
