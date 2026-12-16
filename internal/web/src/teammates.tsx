// Teammates: profiles of how the people the user works with review and
// write code. The page lists them, adds one (a GitHub lookup, the repos to
// learn from, how far back), shows a profile with the user's own edits,
// and gets a teammate's take on a work. In a work: the "Get a teammate's
// take" menu, the take's chat card, and "Who will review this".
import { h, Fragment } from 'preact';
import { useState, useEffect, useRef } from 'preact/hooks';
import { api, enc, wpath, fail, showToast, Sheet, SentLine } from './common';

type Teammate = any;

const tpath = (login: string) => '/teammates/' + enc(login);
export const firstName = (t: any) => ((t?.name || '').trim().split(/\s+/)[0] || t?.login || '');
export const display = (t: any) => (t?.name || '').trim() || t?.login || '';

function personInitials(t: any) {
  const words = display(t).split(/[\s_-]+/).filter(Boolean);
  return (words.length >= 2 ? words[0][0] + words[1][0] : display(t).slice(0, 2)).toUpperCase();
}
const AV_HUES = ['#a78bfa', '#34d399', '#fbbf24', '#60a5fa', '#f472b6', '#2dd4bf', '#fb923c'];
function avHue(s: string) { let n = 0; for (const c of s) n += c.codePointAt(0) || 0; return AV_HUES[n % AV_HUES.length]; }

// "Dana's", or "James'" for a name ending in s.
export const possessive = (n: string) => (n.endsWith('s') ? n + "'" : n + "'s");
// "Dana's profile": a review profile's short name. Never the person.
export const profileOf = (n: string) => possessive(n) + ' profile';
// "Dana's and Priya's profiles".
export const profilesOf = (names: string[]) => {
  const p = names.map(possessive);
  const joined = p.length < 2 ? (p[0] || '') : p.slice(0, -1).join(', ') + ' and ' + p[p.length - 1];
  return joined + (names.length === 1 ? ' profile' : ' profiles');
};
// "Dana Ortiz's review profile (simulated)": what an avatar says aloud.
export const profileLabel = (t: any) => possessive(display(t)) + ' review profile (simulated)';

// The robot badge's size for an avatar's: about 60% of a small one, a
// third of a large one, never under 10px.
export const badgeSize = (size: number) => Math.round(Math.max(10, Math.min(size * 0.6, 8 + size * 0.24)));

// A review profile's avatar: the person's GitHub picture as kept on this
// Mac, or their initials, with a robot badge on its top-right so it never
// reads as the person themselves. simulated is false only for the real
// GitHub account found while adding someone.
export function Avatar({ t, size = 36, simulated = true }: { t: any; size?: number; simulated?: boolean }) {
  const face = <AvatarFace t={t} size={size} />;
  if (!simulated) return face;
  const d = badgeSize(size);
  const ring = Math.max(1, Math.round(d * 0.1));
  return (
    <span class="tm-face" role="img" aria-label={profileLabel(t)} title={profileLabel(t)} style={`width:${size}px;height:${size}px`}>
      {face}
      <span class="tm-bot" aria-hidden="true" style={`width:${d}px;height:${d}px;font-size:${Math.round(d * 0.74)}px;top:${-Math.round(d * 0.28)}px;right:${-Math.round(d * 0.28)}px;box-shadow:0 0 0 ${ring}px var(--canvas, var(--card))`}>🤖</span>
    </span>
  );
}

function AvatarFace({ t, size }: { t: any; size: number }) {
  const [broken, setBroken] = useState(false);
  const login = t?.login || '';
  const st = `width:${size}px;height:${size}px;font-size:${Math.round(size * 0.36)}px`;
  if (t?.avatar && !broken) {
    return <img class="tm-av" style={st} src={tpath(login) + '/avatar'} alt="" onError={() => setBroken(true)} />;
  }
  // Someone not saved yet (the lookup when adding them): GitHub's own copy.
  const url = typeof t?.avatar_url === 'string' && t.avatar_url.startsWith('https://') ? t.avatar_url : '';
  if (url && !broken) {
    return <img class="tm-av" style={st} src={url} alt="" referrerpolicy="no-referrer" onError={() => setBroken(true)} />;
  }
  const c = avHue(login);
  return <span class="tm-av" style={`${st};color:${c};background:${c}29`} aria-hidden="true">{personInitials(t)}</span>;
}

function agoText(unix: number) {
  if (!unix) return '';
  const s = Math.floor(Date.now() / 1000 - unix);
  if (s < 60) return 'just now';
  if (s < 3600) return Math.floor(s / 60) + ' min ago';
  if (s < 86400) return Math.floor(s / 3600) + 'h ago';
  const d = Math.floor(s / 86400);
  if (d < 7) return d === 1 ? 'yesterday' : d + ' days ago';
  const w = Math.floor(d / 7);
  return w < 5 ? (w === 1 ? '1 week ago' : w + ' weeks ago') : new Date(unix * 1000).toLocaleDateString();
}
const plural = (n: number, one: string, many: string) => (n === 1 ? '1 ' + one : n + ' ' + many);
export const counts = (t: any) => plural(t.read_comments || 0, 'review comment', 'review comments') + ' and ' + plural(t.read_prs || 0, 'PR', 'PRs');
const repoShort = (r: string) => r.split('/').pop() || r;
const SINCE: Record<string, string> = { '3m': 'the last 3 months', '6m': 'the last 6 months', '1y': 'the last year', '2y': 'the last 2 years' };
const SINCE_OPTS: [string, string][] = [['3m', '3 months'], ['6m', '6 months'], ['1y', '1 year'], ['2y', '2 years']];
const SINCE_SHORT: Record<string, string> = { '3m': 'last 3 months', '6m': 'last 6 months', '1y': 'last 12 months', '2y': 'last 2 years' };
// "last 12 months · appian-server, api": what a profile learns from.
export const settingsText = (t: any) => [SINCE_SHORT[t.since] || SINCE_SHORT['6m'], (t.repos || []).map(repoShort).join(', ')].filter(Boolean).join(' · ')
  + (t.comments === false ? ' · PRs only' : t.prs === false ? ' · review comments only' : '');
const built = (t: any) => (t.asks || []).length + (t.style || []).length + (t.blocks || []).length > 0;

// The teammates' list, kept fresh from "teammates" events by the app.
export function useTeammates(live: boolean, fromEvent: any) {
  const [list, setList] = useState<Teammate[] | null>(null);
  useEffect(() => { if (live) api('/teammates').then((l: any) => setList(l?.teammates || [])).catch(() => {}); }, [live]);
  useEffect(() => { if (fromEvent) setList(fromEvent.teammates || []); }, [fromEvent]);
  return list;
}

// ---- the page --------------------------------------------------------------

export function TeammatesSheet({ list, works, open: openLogin, onClose }: { list: Teammate[] | null; works: any[]; open?: string; onClose: () => void }) {
  const [view, setView] = useState<{ kind: 'list' } | { kind: 'add' } | { kind: 'profile'; login: string } | { kind: 'refresh'; login: string; back: 'list' | 'profile' }>(
    openLogin ? { kind: 'profile', login: openLogin } : { kind: 'list' });
  const tms = list || [];
  const cur = view.kind === 'profile' || view.kind === 'refresh' ? tms.find((t) => t.login.toLowerCase() === view.login.toLowerCase()) : null;
  const refreshing = (login: string, back: 'list' | 'profile') => setView({ kind: 'refresh', login, back });
  return (
    <Sheet title="Teammates" onClose={onClose} cls="wf-sheet tm-sheet">
      {view.kind === 'refresh' && cur ? (
        <RefreshTeammate t={cur} onDone={() => setView(view.back === 'profile' ? { kind: 'profile', login: cur.login } : { kind: 'list' })} />
      ) : view.kind === 'profile' && cur ? (
        <Profile t={cur} works={works} onBack={() => setView({ kind: 'list' })} onClose={onClose} onRefresh={() => refreshing(cur.login, 'profile')} />
      ) : view.kind === 'add' ? (
        <AddTeammate onCancel={() => setView({ kind: 'list' })} onDone={() => setView({ kind: 'list' })} />
      ) : (
        <Fragment>
          <div class="wf-pagehead">
            <div style="flex:1;min-width:240px">
              <h2 class="wf-h">Review profiles</h2>
              <div class="muted small">Simulations of how the people you work with review and write code, built from their GitHub history. Lasagna uses them when your agents plan, and for a take on your work based on how they usually review. What a profile says is never posted anywhere as the person.</div>
            </div>
            <button class="btn primary" onClick={() => setView({ kind: 'add' })}>＋ Add review profile</button>
            <button class="btn quiet" onClick={onClose}>Done</button>
          </div>
          {list === null ? <div class="empty"><span class="spin" /></div>
            : tms.length === 0 ? (
              <div class="surface tm-empty">
                <b>No review profiles yet</b>
                <span class="muted small">Add the people who review your PRs. Lasagna reads how they review and write code on GitHub and sums it up as a review profile you can edit. What it says later is simulated, never them.</span>
                <button class="btn primary" style="align-self:flex-start" onClick={() => setView({ kind: 'add' })}>Add review profile</button>
              </div>
            ) : (
              <div class="tm-grid">
                {tms.map((t) => <Card key={t.login} t={t} onOpen={() => setView({ kind: 'profile', login: t.login })} onRefresh={() => refreshing(t.login, 'list')} />)}
              </div>
            )}
          <p class="small muted" style="margin:0">Built only from what your GitHub login can already see, and kept on this Mac. Profiles describe how someone reviews and writes code; they don't rate anyone.</p>
        </Fragment>
      )}
    </Sheet>
  );
}

function Card({ t, onOpen, onRefresh }: { t: Teammate; onOpen: () => void; onRefresh: () => void }) {
  const b = t.build;
  const pct = b && b.total > 0 ? Math.round((b.done / b.total) * 100) : b?.stage === 'claude' ? 95 : 8;
  const stop = (e: any) => { e.stopPropagation(); api(tpath(t.login) + '/stop', { method: 'POST' }).catch(fail); };
  const retry = (e: any) => { e.stopPropagation(); onRefresh(); };
  return (
    <div class="surface tm-card" role="button" tabIndex={0} onClick={onOpen} onKeyDown={(e: any) => e.key === 'Enter' && onOpen()}>
      <div class="tm-card-head">
        <Avatar t={t} />
        <div style="flex:1;min-width:0">
          <div class="tm-name">{profileOf(display(t))}</div>
          <div class="small muted tm-sub">@{t.login}{(t.repos || []).length ? ' · ' + t.repos.map(repoShort).join(', ') : ''}</div>
        </div>
        {!b && t.updated > 0 && <span class="small faint">{agoText(t.updated)}</span>}
      </div>
      {b ? (
        <Fragment>
          <div class="small c-warning">Building profile: {b.message}</div>
          <div class="tm-bar"><div style={`width:${pct}%`} /></div>
          <button class="btn" style="align-self:flex-start;height:28px" onClick={stop}>Stop</button>
        </Fragment>
      ) : (
        <Fragment>
          {t.updated > 0 && <div class="small muted">From {counts(t)}</div>}
          {t.error && <div class="small c-danger">{t.error}</div>}
          {t.error && <button class="btn" style="align-self:flex-start;height:28px" onClick={retry}>Refresh…</button>}
          {(t.asks || []).length > 0 && <div class="tm-chips">{t.asks.slice(0, 3).map((a: any) => <span key={a.id}>{a.text}</span>)}</div>}
        </Fragment>
      )}
    </div>
  );
}

// ---- adding one --------------------------------------------------------------

function AddTeammate({ onCancel, onDone }: { onCancel: () => void; onDone: () => void }) {
  const [login, setLogin] = useState('');
  const [since, setSince] = useState('6m');
  const [look, setLook] = useState<any>(null);
  const [looking, setLooking] = useState(false);
  const [lookErr, setLookErr] = useState('');
  const [picked, setPicked] = useState<Record<string, boolean>>({});
  const [other, setOther] = useState<string[]>([]);
  const [otherText, setOtherText] = useState('');
  const [addingOther, setAddingOther] = useState(false);
  const [comments, setComments] = useState(true);
  const [prs, setPrs] = useState(true);
  const [busy, setBusy] = useState(false);
  const seq = useRef(0);
  useEffect(() => {
    const l = login.trim().replace(/^@/, '');
    setLookErr('');
    if (!l) { setLook(null); return; }
    const n = ++seq.current;
    const t = setTimeout(async () => {
      setLooking(true);
      try {
        const r = await api('/teammates/lookup?login=' + enc(l) + '&since=' + enc(since));
        if (n !== seq.current) return;
        setLook(r);
        const p: Record<string, boolean> = {};
        // Tick only the five most active repos; the rest stay offered.
        const active = (r.repos || []).filter((x: any) => x.repo && (x.reviewed || 0) + (x.authored || 0) > 0)
          .sort((a: any, b: any) => (b.reviewed || 0) + (b.authored || 0) - (a.reviewed || 0) - (a.authored || 0));
        for (const x of active.slice(0, 5)) p[x.repo] = true;
        setPicked(p);
      } catch (e: any) {
        if (n === seq.current) { setLook(null); setLookErr(e?.message || String(e)); }
      } finally { if (n === seq.current) setLooking(false); }
    }, 500);
    return () => clearTimeout(t);
  }, [login, since]);
  const repos = [...Object.keys(picked).filter((k) => picked[k]), ...other];
  const build = async () => {
    setBusy(true);
    try {
      await api('/teammates', { method: 'POST', body: { login: look?.login || login.trim(), repos, since, comments, prs } });
      showToast('Building ' + (look?.name || look?.login || login) + "'s profile");
      onDone();
    } catch (e) { fail(e); } finally { setBusy(false); }
  };
  const addOther = () => {
    const v = otherText.trim().replace(/^https:\/\/github\.com\//, '');
    if (/^[\w.-]+\/[\w.-]+$/.test(v) && !other.includes(v)) setOther([...other, v]);
    setOtherText(''); setAddingOther(false);
  };
  return (
    <Fragment>
      <div>
        <h2 class="wf-h">Add a review profile</h2>
        <div class="muted small">Lasagna reads how they review and write code on GitHub and sums it up as a profile you can edit.</div>
      </div>
      <label class="tm-field"><span class="small" style="font-weight:600">GitHub username</span>
        <input class="tm-in" value={login} autoFocus placeholder="dortiz" onInput={(e: any) => setLogin(e.target.value)} /></label>
      {looking && <div class="small muted"><span class="spin" /> Looking them up…</div>}
      {lookErr && <div class="small c-danger">{lookErr}</div>}
      {look && !looking && (
        <div class="surface tm-found">
          <Avatar t={{ login: look.login, name: look.name, avatar_url: look.avatar_url }} size={32} simulated={false} />
          <div style="flex:1;min-width:0">
            <div style="font-weight:600">{look.name || look.login}</div>
            <div class="small muted">Reviewed {look.reviewed} PRs and opened {look.authored} in {SINCE[look.since] || SINCE['6m']}, in repos you share</div>
          </div>
          <span class="tag c-success" style="margin-left:0">Found</span>
        </div>
      )}
      <div class="tm-field"><span class="small" style="font-weight:600">Learn from these repos</span>
        <div class="chips">
          {(look?.repos || []).filter((r: any) => r.repo).map((r: any) => (
            <button key={r.repo} class={picked[r.repo] ? 'on' : ''} aria-pressed={!!picked[r.repo]} title={r.repo + (r.error ? ': ' + r.error : ` · reviewed ${r.reviewed}, opened ${r.authored}`)}
              onClick={() => setPicked({ ...picked, [r.repo]: !picked[r.repo] })}>{picked[r.repo] ? '✓ ' : ''}{r.name}</button>
          ))}
          {other.map((r) => <button key={r} class="on" aria-pressed="true" onClick={() => setOther(other.filter((x) => x !== r))}>✓ {r}</button>)}
          {addingOther ? (
            <input class="tm-in" style="width:200px;height:30px" autoFocus value={otherText} placeholder="owner/name" onInput={(e: any) => setOtherText(e.target.value)}
              onKeyDown={(e: any) => { if (e.key === 'Enter') addOther(); if (e.key === 'Escape') setAddingOther(false); }} onBlur={addOther} />
          ) : <button onClick={() => setAddingOther(true)}>Other repo…</button>}
        </div>
      </div>
      <div class="tm-row2">
        <div class="tm-field"><span class="small" style="font-weight:600">Learn from</span>
          <label class="small"><input type="checkbox" checked={comments} onChange={(e: any) => setComments(e.target.checked)} /> Their review comments</label>
          <label class="small"><input type="checkbox" checked={prs} onChange={(e: any) => setPrs(e.target.checked)} /> Their own PRs</label>
        </div>
        <label class="tm-field"><span class="small" style="font-weight:600">Going back</span>
          <select class="tm-in" value={since} onChange={(e: any) => setSince(e.target.value)}>
            {SINCE_OPTS.map(([v, l]) => <option key={v} value={v}>Last {l}</option>)}
          </select></label>
      </div>
      <div class="small muted tm-note">Uses your <b>gh</b> login, so only what you can already see. The profile stays on this Mac.</div>
      <div class="acts" style="display:flex;justify-content:flex-end;gap:8px">
        <button class="btn" onClick={onCancel}>Cancel</button>
        <button class="btn primary" disabled={busy || !login.trim() || !repos.length || (!comments && !prs)} onClick={build}>{busy ? 'Starting…' : 'Build profile'}</button>
      </div>
    </Fragment>
  );
}

// ---- refreshing one, maybe going back further or over other repos -------------

function RefreshTeammate({ t, onDone }: { t: Teammate; onDone: () => void }) {
  const [since, setSince] = useState(t.since || '6m');
  const [hits, setHits] = useState<any[] | null>(null);
  const [picked, setPicked] = useState<Record<string, boolean>>(() => Object.fromEntries((t.repos || []).map((r: string) => [r, true])));
  const [other, setOther] = useState<string[]>([]);
  const [otherText, setOtherText] = useState('');
  const [addingOther, setAddingOther] = useState(false);
  const [comments, setComments] = useState(t.comments !== false);
  const [prs, setPrs] = useState(t.prs !== false);
  const [busy, setBusy] = useState(false);
  const seq = useRef(0);
  // The same lookup as adding: the repos Lasagna knows, with their counts
  // over the range picked.
  useEffect(() => {
    const n = ++seq.current;
    api('/teammates/lookup?login=' + enc(t.login) + '&since=' + enc(since))
      .then((r: any) => { if (n === seq.current) setHits((r.repos || []).filter((x: any) => x.repo)); })
      .catch(() => { if (n === seq.current) setHits([]); });
  }, [since]);
  const known = (hits || []).map((h: any) => h.repo.toLowerCase());
  const saved = (t.repos || []).filter((r: string) => !known.includes(r.toLowerCase()));
  const repos = [...Object.keys(picked).filter((k) => picked[k]), ...other];
  const go = async () => {
    setBusy(true);
    try {
      await api(tpath(t.login) + '/refresh', { method: 'POST', body: { repos, since, comments, prs } });
      showToast('Building ' + display(t) + "'s profile again");
      onDone();
    } catch (e) { fail(e); } finally { setBusy(false); }
  };
  const addOther = () => {
    const v = otherText.trim().replace(/^https:\/\/github\.com\//, '');
    if (/^[\w.-]+\/[\w.-]+$/.test(v) && !other.includes(v) && !picked[v]) setOther([...other, v]);
    setOtherText(''); setAddingOther(false);
  };
  const chip = (repo: string, label: string, title: string) => (
    <button key={repo} class={picked[repo] ? 'on' : ''} aria-pressed={!!picked[repo]} title={title}
      onClick={() => setPicked({ ...picked, [repo]: !picked[repo] })}>{picked[repo] ? '✓ ' : ''}{label}</button>
  );
  return (
    <Fragment>
      <div>
        <h2 class="wf-h">Refresh {profileOf(firstName(t))}</h2>
        <div class="muted small">Lasagna reads their reviews and PRs again with these settings, and keeps them for the next refresh. Your edits stay.</div>
      </div>
      <label class="tm-field"><span class="small" style="font-weight:600">Going back</span>
        <select class="tm-in" style="max-width:200px" value={since} onChange={(e: any) => setSince(e.target.value)}>
          {SINCE_OPTS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
        </select></label>
      <div class="tm-field"><span class="small" style="font-weight:600">Learn from these repos</span>
        <div class="chips">
          {(hits || []).map((r: any) => chip(r.repo, r.name, r.repo + (r.error ? ': ' + r.error : ` · reviewed ${r.reviewed || 0}, opened ${r.authored || 0} in ${SINCE[since]}`)))}
          {saved.map((r: string) => chip(r, repoShort(r), r))}
          {other.map((r) => <button key={r} class="on" aria-pressed="true" onClick={() => setOther(other.filter((x) => x !== r))}>✓ {r}</button>)}
          {hits === null && <span class="small muted"><span class="spin" /> Counting…</span>}
          {addingOther ? (
            <input class="tm-in" style="width:200px;height:30px" autoFocus value={otherText} placeholder="owner/name" onInput={(e: any) => setOtherText(e.target.value)}
              onKeyDown={(e: any) => { if (e.key === 'Enter') addOther(); if (e.key === 'Escape') setAddingOther(false); }} onBlur={addOther} />
          ) : <button onClick={() => setAddingOther(true)}>Other repo…</button>}
        </div>
      </div>
      <div class="tm-field"><span class="small" style="font-weight:600">Learn from</span>
        <label class="small"><input type="checkbox" checked={comments} onChange={(e: any) => setComments(e.target.checked)} /> Their review comments</label>
        <label class="small"><input type="checkbox" checked={prs} onChange={(e: any) => setPrs(e.target.checked)} /> Their own PRs</label>
      </div>
      <div class="small muted tm-note">However far back it goes, it reads at most the 400 most recent review comments and 60 PRs.</div>
      <div class="acts" style="display:flex;justify-content:flex-end;gap:8px">
        <button class="btn" onClick={onDone}>Cancel</button>
        <button class="btn primary" disabled={busy || !!t.build || !repos.length || (!comments && !prs)} onClick={go}>{busy ? 'Starting…' : 'Refresh profile'}</button>
      </div>
    </Fragment>
  );
}

// ---- a profile ---------------------------------------------------------------

function Profile({ t, works, onBack, onClose, onRefresh }: { t: Teammate; works: any[]; onBack: () => void; onClose: () => void; onRefresh: () => void }) {
  const first = firstName(t);
  const [more, setMore] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [picking, setPicking] = useState(false);
  // Alt-click, or "Refresh now" in the … menu: build again as it was.
  const refreshNow = () => api(tpath(t.login) + '/refresh', { method: 'POST', body: {} }).catch(fail);
  const refresh = (e?: any) => (e?.altKey ? refreshNow() : onRefresh());
  const remove = async () => {
    try { await api(tpath(t.login), { method: 'DELETE' }); onBack(); } catch (e) { fail(e); }
  };
  const open = works.filter((w) => w.status !== 'completed');
  const nodes = useNodes(open.some((w) => w.node));
  const take = async (w: any) => {
    setPicking(false);
    try {
      await api(wpath(w.id) + '/prereview', { method: 'POST', body: { login: t.login } });
      showToast(`Getting a take from ${profileOf(first)} on ${w.summary}`);
      window.dispatchEvent(new CustomEvent('lasagna:open-work', { detail: w.id }));
      onClose();
    } catch (e) { fail(e); }
  };
  return (
    <Fragment>
      <button class="btn quiet" style="align-self:flex-start;padding:0 4px" onClick={onBack}>‹ Review profiles</button>
      <div class="tm-phead">
        <Avatar t={t} size={48} />
        <div style="flex:1;min-width:200px">
          <h2 class="wf-h" style="margin:0">{possessive(display(t))} review profile</h2>
          <div class="small muted">Simulated from @{t.login}'s GitHub history
            {t.updated > 0 && ` · from ${counts(t)} in ${(t.repos || []).map(repoShort).join(' and ')} · updated ${agoText(t.updated)}`}
            {t.capped && ` · read ${t.capped}`}</div>
          <div class="small faint">{settingsText(t)}</div>
        </div>
        <button class="btn" onClick={refresh} disabled={!!t.build} title="Change how far back and which repos, then build again (alt-click: build again as it is)">{t.build ? 'Building…' : 'Refresh…'}</button>
        <span style="position:relative">
          <button class="btn primary" disabled={!built(t)} onClick={() => setPicking(!picking)}>Get a take on a work…</button>
          {picking && (
            <div class="pop tm-pop" style="right:0;top:36px">
              {open.length === 0 && <div class="small muted" style="padding:8px">No open works.</div>}
              {open.map((w) => {
                const why = takeBlocker(w, nodes);
                return (
                  <button key={w.id} class="tm-pop-i" disabled={!!why} title={why || undefined} onClick={() => take(w)}>
                    {w.summary || w.id}{w.node && <span class="small faint">&nbsp;· {why || w.node}</span>}
                  </button>
                );
              })}
            </div>
          )}
        </span>
        <span style="position:relative">
          <button class="btn quiet" aria-label="More" onClick={() => setMore(!more)}>…</button>
          {more && (
            <div class="pop tm-pop" style="right:0;top:36px">
              <button class="tm-pop-i" disabled={!!t.build} onClick={() => { setMore(false); refreshNow(); }}>Refresh now</button>
              <button class="tm-pop-i c-danger" onClick={() => { setMore(false); setConfirm(true); }}>Remove review profile…</button>
            </div>
          )}
        </span>
      </div>
      {confirm && (
        <div class="surface tm-confirm">
          <span>Remove {possessive(display(t))} review profile? The profile, your edits and the avatar are deleted from this Mac.</span>
          <span class="grow" />
          <button class="btn" onClick={() => setConfirm(false)}>Cancel</button>
          <button class="btn danger" onClick={remove}>Remove</button>
        </div>
      )}
      {t.build && <div class="small c-warning">Building profile: {t.build.message}</div>}
      {t.error && !t.build && <div class="small c-danger">{t.error} <button class="btn" style="height:26px;margin-left:8px" onClick={refresh}>Refresh…</button></div>}
      <div class="tm-cols">
        <Section t={t} section="asks" title={`What ${first} asks for in reviews`} lines={t.asks || []} ranked />
        <div style="display:flex;flex-direction:column;gap:14px">
          <Section t={t} section="style" title={`How ${first} writes code`} lines={t.style || []} />
          <Section t={t} section="blocks" title="Has blocked a PR for" lines={t.blocks || []} counted />
          <p class="small muted" style="margin:0">Your edits stay when the profile refreshes. Lines link to the comments they came from.</p>
        </div>
      </div>
    </Fragment>
  );
}

function Section({ t, section, title, lines, ranked, counted }: any) {
  const [editing, setEditing] = useState<string | null>(null);
  const [text, setText] = useState('');
  const save = async (id: string | null, del = false) => {
    const body: any = { section };
    if (id && id !== '+') body.id = id;
    if (del) body.delete = true; else body.text = text.trim();
    if (!del && !body.text) { setEditing(null); return; }
    try { await api(tpath(t.login) + '/edits', { method: 'POST', body }); setEditing(null); setText(''); } catch (e) { fail(e); }
  };
  const editor = (id: string) => (
    <div class="tm-edit">
      <input class="tm-in" autoFocus value={text} onInput={(e: any) => setText(e.target.value)}
        onKeyDown={(e: any) => { if (e.key === 'Enter') save(id); if (e.key === 'Escape') setEditing(null); }} />
      <button class="btn primary" style="height:28px" onClick={() => save(id)}>Save</button>
      <button class="btn quiet" style="height:28px" onClick={() => setEditing(null)}>Cancel</button>
    </div>
  );
  return (
    <section class="surface tm-sec">
      <h3>{title}</h3>
      {lines.length === 0 && editing !== '+' && <div class="small faint">Nothing yet.</div>}
      {lines.map((l: any) => editing === l.id ? <div key={l.id}>{editor(l.id)}</div> : (
        <div key={l.id} class="tm-line">
          {ranked && <span class="tm-count">{l.count || '·'}</span>}
          <div style="flex:1;min-width:0">
            <div>{l.text}{counted && l.count > 0 && <span class="faint"> ({l.count} times)</span>}{l.mine && <span class="tm-mine">YOUR EDIT</span>}</div>
            {(l.evidence || []).length > 0 && <div class="small muted">e.g. {l.evidence.map((u: string, i: number) => (
              <Fragment key={u}>{i > 0 && ', '}<a href={u} target="_blank" rel="noopener">{evLabel(u)}</a></Fragment>))}</div>}
          </div>
          <button class="icon tm-ic" aria-label="Edit this line" title="Edit" onClick={() => { setEditing(l.id); setText(l.text); }}>✎</button>
          <button class="icon tm-ic" aria-label="Delete this line" title="Delete" onClick={() => save(l.id, true)}>×</button>
        </div>
      ))}
      {editing === '+' ? editor('+') : <button class="btn quiet tm-addline" onClick={() => { setEditing('+'); setText(''); }}>＋ Add a line</button>}
    </section>
  );
}

// "api #815" for a comment link.
function evLabel(u: string) {
  const m = /github\.com\/[^/]+\/([^/]+)\/pull\/(\d+)/.exec(u);
  return m ? `${m[1]} #${m[2]}` : 'comment';
}

// ---- in a work ---------------------------------------------------------------

async function helperNames(): Promise<string[]> {
  try {
    const hh = await api('/helpers');
    if (!hh?.enabled) return [];
    const roster = (hh.roster || []).map((a: any) => a.name);
    const allowed = hh.allowed || [];
    return allowed.length ? roster.filter((n: string) => allowed.includes(n)).concat(allowed.filter((n: string) => !roster.includes(n))) : roster;
  } catch { return []; }
}

// Why a work can't get a teammate's take now, or '' when it can. A joined
// machine's work can while it is online and runs a Lasagna with takes.
export function takeBlocker(w: any, nodes: any[] | null): string {
  if (!w?.node) return '';
  if (w.offline) return `${w.node} is offline`;
  const n = (nodes || []).find((x: any) => x.name === w.node);
  if (n && !n.connected) return `${w.node} is offline`;
  if (n && !(n.features || []).includes('takes')) return `Update ${w.node} to use review profiles' takes on its works`;
  return '';
}

// The joined machines, read once when on: what takeBlocker needs.
function useNodes(on: boolean): any[] | null {
  const [nodes, setNodes] = useState<any[] | null>(null);
  useEffect(() => { if (on) api('/nodes').then((n: any) => setNodes(n || [])).catch(() => setNodes([])); }, [on]);
  return nodes;
}

export async function startTake(w: any, t: any, extra: any = {}) {
  try {
    await api(wpath(w.id) + '/prereview', { method: 'POST', body: { login: t.login, ...extra } });
  } catch (e) { fail(e); }
}

// Teammates in the order a work's menus offer them: its reviewers, then
// everyone else.
export async function likelyFor(w: any, tms: Teammate[]): Promise<{ likely: Teammate[]; rest: Teammate[] }> {
  const usable = tms.filter(built);
  let logins: string[] = [];
  try { logins = ((await api(wpath(w.id) + '/reviewers')).reviewers || []).map((r: any) => r.login.toLowerCase()); } catch { /* none */ }
  const likely = logins.map((l) => usable.find((t) => t.login.toLowerCase() === l)).filter(Boolean);
  return { likely, rest: usable.filter((t) => !logins.includes(t.login.toLowerCase())) };
}

// The work header's "Get a teammate's take" menu.
export function TakeMenu({ w, tms }: { w: any; tms: Teammate[] | null }) {
  const [open, setOpen] = useState(false);
  const [got, setGot] = useState<{ likely: Teammate[]; rest: Teammate[]; helpers: string[] } | null>(null);
  const ref = useRef<HTMLSpanElement>(null);
  const why = takeBlocker(w, useNodes(!!w.node));
  useEffect(() => {
    if (!open) return;
    likelyFor(w, tms || []).then(async (l) => setGot({ ...l, helpers: await helperNames() }));
    const off = (e: any) => { if (ref.current && !ref.current.contains(e.target)) setOpen(false); };
    window.addEventListener('mousedown', off);
    return () => window.removeEventListener('mousedown', off);
  }, [open, w.id]);
  if (!tms || tms.filter(built).length === 0 || w.status === 'completed') return null;
  const go = (t: any, helper?: string) => { setOpen(false); startTake(w, t, helper ? { helper } : {}); };
  const first = got ? (got.likely[0] || got.rest[0]) : null;
  const row = (t: any) => <button key={t.login} class="tm-pop-i" role="menuitem" onClick={() => go(t)}><Avatar t={t} size={20} />{profileOf(display(t))}</button>;
  return (
    <span ref={ref} style="position:relative">
      <button class="btn quiet take-btn" onClick={() => setOpen(!open)} aria-haspopup="menu" aria-expanded={open} disabled={!!why}
        title={why || "Read this work's plan, changes or PR against how someone usually reviews (simulated)"}>✦ <span class="ship-label">Get a review profile's take</span> ▾</button>
      {open && (
        <div class="pop tm-pop" role="menu" style="right:0;top:34px;min-width:240px">
          {!got ? <div style="padding:8px"><span class="spin" /></div> : (
            <Fragment>
              {got.likely.length > 0 && <div class="tm-pop-h">LIKELY REVIEWERS</div>}
              {got.likely.map(row)}
              {got.likely.length > 0 && got.rest.length > 0 && <hr />}
              {got.rest.length > 0 && got.likely.length > 0 && <div class="tm-pop-h">EVERYONE ELSE</div>}
              {got.rest.map(row)}
              {first && got.helpers.length > 0 && <hr />}
              {first && got.helpers.map((hn) => (
                <button key={hn} class="tm-pop-i" role="menuitem" onClick={() => go(first, hn)}>Run the take from {profileOf(firstName(first))} with {hn} instead of the agent</button>
              ))}
            </Fragment>
          )}
        </div>
      )}
    </span>
  );
}

// The per-message action on an assistant message: "Get <name>'s take on
// this", which reviews exactly that message.
export function MessageTake({ w, it, tms }: { w: any; it: any; tms: Teammate[] | null }) {
  const [open, setOpen] = useState(false);
  const [got, setGot] = useState<Teammate[] | null>(null);
  const why = takeBlocker(w, useNodes(!!w.node));
  useEffect(() => { if (open) likelyFor(w, tms || []).then((l) => setGot([...l.likely, ...l.rest])); }, [open]);
  if (!tms || tms.filter(built).length === 0 || w.status === 'completed') return null;
  return (
    <span class="msg-take">
      <button class="copy" onClick={() => setOpen(!open)} disabled={!!why} title={why || "Get a review profile's take on this message"}>✦ Take</button>
      {open && (
        <div class="pop tm-pop" style="left:0;top:24px;min-width:220px" onMouseLeave={() => setOpen(false)}>
          {!got ? <div style="padding:8px"><span class="spin" /></div> : got.map((t) => (
            <button key={t.login} class="tm-pop-i" onClick={() => { setOpen(false); startTake(w, t, { message: it.markdown || it.text || '', message_id: it.id }); }}>
              <Avatar t={t} size={20} />Get a take from {profileOf(firstName(t))} on this</button>
          ))}
        </div>
      )}
    </span>
  );
}

const stageText = (p: any) => (p.stage === 'plan' ? 'on the plan' : p.stage === 'pr' ? `on PR #${p.pr}` : p.stage === 'message' ? 'on a message' : p.stage === 'changes' ? 'on the changes' : '');
const codeStage = (s: string) => s === 'changes' || s === 'pr';

// A teammate's take as a chat card.
export function TakeCard({ it, w }: { it: any; w: any }) {
  const p = it.prereview || {};
  const [checked, setChecked] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState(false);
  useEffect(() => { const c: Record<string, boolean> = {}; for (const f of p.findings || []) c[f.id] = true; setChecked(c); }, [p.id, (p.findings || []).length]);
  const who = { login: p.login, name: p.name, avatar: p.avatar };
  const name = display(who);
  const first = firstName(who);
  const ro = !!w?.offline;
  const roWhy = ro ? `${w.node || 'That machine'} is offline` : '';
  const post = async (what: string, body?: any) => {
    setBusy(true);
    try { await api(wpath(w.id) + '/prereviews/' + enc(p.id) + '/' + what, { method: 'POST', body }); } catch (e) { fail(e); } finally { setBusy(false); }
  };
  if (p.state === 'dismissed') {
    return <div class="small faint tm-dismissed"><Avatar t={who} size={16} /> Take from {profileOf(first)} {stageText(p)}, dismissed</div>;
  }
  const findings = p.findings || [];
  const ids = findings.filter((f: any) => checked[f.id]).map((f: any) => f.id);
  return (
    <div class="surface take-card">
      <div class="take-head">
        <Avatar t={who} size={24} />
        <b>From {possessive(name)} review profile</b>
        <span class="small muted">{p.state === 'running' ? `reading ${stageText(p) ? stageText(p).replace(/^on /, 'the ') : 'the work'}…`
          : p.state === 'failed' ? '' : `${plural(findings.length, 'thing', 'things')} ${stageText(p)}${p.helper ? ', with ' + p.helper : ''}`}</span>
      </div>
      {p.excerpt && p.state !== 'running' && <div class="small faint take-ex">“{p.excerpt}”</div>}
      {p.state === 'running' && <div class="small muted"><span class="spin" /> Reading the work against {first}'s profile…</div>}
      {p.state === 'failed' && <div class="small c-danger">{p.error || "Couldn't get the take."}</div>}
      {(p.state === 'done' || p.state === 'fixing') && findings.length === 0 && (p.explains || []).length === 0 && <div class="small muted">Nothing stood out against {first}'s profile.</div>}
      {findings.map((f: any) => (
        <label key={f.id} class="take-f">
          <input type="checkbox" checked={!!checked[f.id]} disabled={p.state !== 'done' || ro} onChange={(e: any) => setChecked({ ...checked, [f.id]: e.target.checked })} />
          <span>
            {f.file && <span class="mono small take-where">{f.file}{f.line ? ':' + f.line : ''}</span>}
            <span class="take-say">{f.say}</span>
            <span class="small faint">Profile line: “{f.from_text}”</span>
          </span>
        </label>
      ))}
      {(p.explains || []).length > 0 && (
        <div class="take-ex-list">
          <div class="small" style="font-weight:600">What {possessive(first)} PR comments likely mean</div>
          {p.explains.map((e: any) => (
            <div key={e.url} class="small">
              <a href={e.url} target="_blank" rel="noopener">“{e.comment}”</a>{e.file && <span class="faint mono"> {e.file}</span>}
              <div class="muted">{e.means}</div>
            </div>
          ))}
        </div>
      )}
      {p.state === 'fixing' && <SentLine workId={w.id} card={p.id} d={p.delivery} ro={ro}
        fallback={'Sent ' + plural((p.fixed || []).length, 'finding', 'findings') + ' to the agent'} />}
      {(p.state === 'done' || p.state === 'failed') && (
        <div class="wf-foot">
          {p.state === 'done' && findings.length > 0 && (
            <button class="btn primary" disabled={busy || ro || ids.length === 0} onClick={() => post('fix', { ids })}
              title={roWhy || (ids.length === 0 ? 'Check at least one finding' : undefined)}>
              {codeStage(p.stage) ? 'Fix the checked ones' : 'Send to the agent'}</button>
          )}
          <button class="btn" disabled={busy || ro} title={roWhy || undefined} onClick={() => post('dismiss')}>Dismiss</button>
          <span class="grow" />
          <button class="btn quiet" onClick={() => window.dispatchEvent(new CustomEvent('lasagna:open-teammate', { detail: p.login }))}>{profileOf(first)}</button>
        </div>
      )}
    </div>
  );
}

// "Who will review this" in a work's details.
export function WhoReviews({ w, tms }: { w: any; tms: Teammate[] | null }) {
  const [rv, setRv] = useState<any>(null);
  const [adding, setAdding] = useState(false);
  const load = () => api(wpath(w.id) + '/reviewers').then(setRv).catch(() => setRv(null));
  useEffect(() => { if (tms && tms.length) load(); }, [w.id, w.offline, (tms || []).length, (tms || []).map((t) => t.updated).join()]);
  if (!tms || tms.length === 0) return null;
  const set = async (login: string, remove: boolean) => {
    try { setRv(await api(wpath(w.id) + '/reviewers', { method: 'POST', body: { login, remove } })); setAdding(false); } catch (e) { fail(e); }
  };
  const have = new Set((rv?.reviewers || []).map((r: any) => r.login.toLowerCase()));
  const others = tms.filter((t) => !have.has(t.login.toLowerCase()));
  const done = w.status === 'completed' || !!rv?.note;
  return (
    <div class="group"><h4>Who will review this</h4><div class="surface">
      {rv === null && <span class="faint">…</span>}
      {rv?.note && <span class="faint small">{rv.note}</span>}
      {rv && !rv.note && rv.reviewers.length === 0 && <span class="faint small">No one yet. People with a review profile whose areas this work changes show here.</span>}
      {(rv?.reviewers || []).map((r: any) => {
        const t = tms.find((x) => x.login.toLowerCase() === r.login.toLowerCase()) || r;
        return (
          <div class="line" key={r.login}>
            <Avatar t={t} size={20} />
            <a href="#" class="t" style="color:var(--text);font-weight:500" onClick={(e: any) => { e.preventDefault(); window.dispatchEvent(new CustomEvent('lasagna:open-teammate', { detail: r.login })); }}>{display(t)}</a>
            <span class="small faint grow">{r.why}</span>
            {!done && <button class="icon rm" style="width:20px;height:20px" aria-label={'Take ' + display(t) + ' off'} title="Take off this work" onClick={() => set(r.login, true)}>×</button>}
          </div>
        );
      })}
      {!done && others.length > 0 && (adding ? (
        <select class="tm-in" autoFocus onChange={(e: any) => e.target.value && set(e.target.value, false)} onBlur={() => setAdding(false)}>
          <option value="">Choose a review profile</option>
          {others.map((t) => <option key={t.login} value={t.login}>{display(t)} (@{t.login})</option>)}
        </select>
      ) : <button class="line" style="border:0;background:none;cursor:pointer;color:var(--muted);padding:0" onClick={() => setAdding(true)}><span style="width:12px">+</span>Add reviewer</button>)}
      <div class="small faint">Their review profiles (simulated) are in the agent's instructions, so it plans and writes with them in mind. It is told never to @mention them or speak for them.</div>
    </div></div>
  );
}
