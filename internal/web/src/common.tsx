// What the web UI's screens share: the API, formatting, the toast, and a
// few small pieces drawn the same way everywhere.
import { h } from 'preact';
import { useState, useEffect } from 'preact/hooks';

export const ls = {
  get(k: string) { try { return localStorage.getItem('lasagna.' + k) || ''; } catch { return ''; } },
  set(k: string, v: string) { try { localStorage.setItem('lasagna.' + k, v); } catch { /* private mode */ } },
  del(k: string) { try { localStorage.removeItem('lasagna.' + k); } catch { /* private mode */ } },
};

let onSignedOut = () => {};
export const setSignedOut = (f: () => void) => { onSignedOut = f; };

export class HttpError extends Error {
  status: number; json: any;
  constructor(status: number, msg: string, json?: any) { super(msg); this.status = status; this.json = json; }
}

export async function api(path: string, opts: { method?: string; body?: any; raw?: Blob } = {}): Promise<any> {
  const init: RequestInit = { method: opts.method || 'GET', credentials: 'same-origin', headers: {} };
  if (opts.raw !== undefined) init.body = opts.raw;
  else if (opts.body !== undefined) {
    (init.headers as any)['Content-Type'] = 'application/json';
    init.body = JSON.stringify(opts.body);
  }
  const r = await fetch(path, init);
  if (r.status === 401) { onSignedOut(); throw new HttpError(401, 'signed out'); }
  const text = await r.text();
  let json: any;
  try { json = text ? JSON.parse(text) : null; } catch { json = undefined; }
  if (!r.ok) throw new HttpError(r.status, (text || r.statusText).trim(), json);
  return json === undefined ? text : json;
}

export const enc = encodeURIComponent;
export const wpath = (id: string) => '/works/' + enc(id);
export const wsURL = (path: string) => (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + path;
export const isPhone = () => window.matchMedia('(max-width: 699px)').matches;
export const isWide = () => window.matchMedia('(min-width: 1100px)').matches;
export const when = (unix: number) => (unix ? new Date(unix * 1000).toLocaleString() : '');

export function ago(unix: number, now = Date.now()) {
  if (!unix) return '';
  const s = Math.floor(now / 1000 - unix);
  if (s < 60) return 'now';
  if (s < 3600) return Math.floor(s / 60) + 'm';
  if (s < 86400) return Math.floor(s / 3600) + 'h';
  return Math.floor(s / 86400) + 'd';
}

export function took(ms: number) {
  const s = Math.max(0, Math.floor((ms || 0) / 1000));
  if (s < 60) return s + 's';
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}
export const since = (iso?: string, now = Date.now()) => (iso ? now - Date.parse(iso) : 0);

// Ticks once a second while on, so timers move.
export function useNow(on: boolean) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!on) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [on]);
  return now;
}

// ---- toast ---------------------------------------------------------------

let toastTo = (_m: string, _err?: boolean) => {};
export const showToast = (m: string, err?: boolean) => toastTo(m, err);

export function Toast() {
  const [t, setT] = useState<{ m: string; err?: boolean } | null>(null);
  useEffect(() => {
    let timer: any;
    toastTo = (m, err) => { setT({ m, err }); clearTimeout(timer); timer = setTimeout(() => setT(null), 4500); };
  }, []);
  return t ? <div class={'toast' + (t.err ? ' err' : '')} role="status">{t.m}</div> : null;
}

export const fail = (e: any) => { if (!(e instanceof HttpError && e.status === 401)) showToast(e.message || String(e), true); };

// Copies text, with a toast unless quiet (the button says so itself).
// Over plain http on a phone there is no clipboard API: a hidden textarea
// and execCommand do it instead.
export async function copyText(s: string, quiet = false): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(s);
    else {
      const t = document.createElement('textarea');
      t.value = s; t.setAttribute('readonly', ''); t.style.position = 'fixed'; t.style.opacity = '0';
      document.body.appendChild(t); t.select();
      const ok = document.execCommand('copy');
      t.remove();
      if (!ok) throw new Error('copy refused');
    }
    if (!quiet) showToast('Copied');
    return true;
  } catch {
    showToast("Couldn't copy: select it and copy by hand", true);
    return false;
  }
}

// ---- small pieces --------------------------------------------------------

export function Mark() { return <span class="mark" aria-hidden="true"><i /><i /><i /></span>; }

// A repo's two-letter mark, in a colour of its own.
export function initials(name: string) {
  const words = name.split(/[-_. ]/).filter(Boolean);
  return (words.length >= 2 ? words[0][0] + words[1][0] : name.slice(0, 2)).toUpperCase();
}
const HUES = ['#2dd4bf', '#818cf8', '#f472b6', '#fbbf24', '#60a5fa', '#a3e635', '#fb923c'];
function hue(name: string) { let s = 0; for (const c of name) s += c.codePointAt(0) || 0; return HUES[s % HUES.length]; }
export function Badge({ name }: { name: string }) {
  const c = hue(name);
  return <span class="badge" style={`color:${c};background:${c}29`}>{initials(name)}</span>;
}

// A status dot: ok green, warn amber, danger red, unknown grey.
export type DotKind = 'ok' | 'warn' | 'danger' | 'unknown';
export const dotVar = (k: DotKind) => (k === 'ok' ? 'var(--success)' : k === 'warn' ? 'var(--warning)' : k === 'danger' ? 'var(--danger)' : 'var(--faint)');
export function Dot({ kind, size = 6 }: { kind: DotKind; size?: number }) {
  return <span class="dot" style={`background:${dotVar(kind)};width:${size}px;height:${size}px`} />;
}

export function Sheet({ title, onClose, wide, cls, children }: any) {
  useEffect(() => {
    const k = (e: KeyboardEvent) => e.key === 'Escape' && onClose();
    window.addEventListener('keydown', k);
    return () => window.removeEventListener('keydown', k);
  }, []);
  return (
    <div class="backdrop" onClick={(e: any) => e.target === e.currentTarget && onClose()}>
      <div class={'sheet' + (wide ? ' wide' : '') + (cls ? ' ' + cls : '')} role="dialog" aria-modal="true" aria-label={title}>{children}</div>
    </div>
  );
}

// A switch, as a checkbox styled like the Mac's.
export function Switch({ on, disabled, label, onChange }: { on: boolean; disabled?: boolean; label: string; onChange: (on: boolean) => void }) {
  return (
    <label class={'switch' + (disabled ? ' off' : '')}>
      <input type="checkbox" role="switch" checked={on} disabled={disabled} aria-label={label} onChange={(e: any) => onChange(e.target.checked)} />
      <span aria-hidden="true" />
    </label>
  );
}

// SentLine says honestly how a card's message to the agent went: on its
// way, in (the agent's transcript shows it), or not, with why on hover.
// Send again sends the same text; a card from before deliveries were kept
// (no d) sends again what it holds, rebuilt by the daemon.
export function SentLine({ workId, card, d, fallback, ro }: { workId: string; card: string; d?: any; fallback?: string; ro?: boolean }) {
  const [busy, setBusy] = useState(false);
  const again = async () => {
    setBusy(true);
    try { await api(wpath(workId) + '/deliveries/' + enc(d?.id || card) + '/resend', { method: 'POST' }); }
    catch (e) { fail(e); } finally { setBusy(false); }
  };
  if (d?.state === 'sending') return <div class="small muted sent-line"><span class="spin" /> Sending to the agent…</div>;
  if (d?.state === 'failed') {
    return (
      <div class="small sent-line">
        <span class="c-danger" title={d.error || undefined}>Didn't reach the agent</span>
        <button class="btn" disabled={busy || ro} title={d.error || undefined} onClick={again}>{busy ? 'Sending…' : 'Send again'}</button>
      </div>
    );
  }
  const text = d?.state === 'delivered' ? '✓ Sent to the agent' : fallback;
  if (text === undefined) return null;
  return (
    <div class="small sent-line">
      {text && <span class="c-success">{text}</span>}
      <button class="btn quiet sent-again" disabled={busy || ro} onClick={again}>{busy ? 'Sending…' : 'Send again'}</button>
    </div>
  );
}
