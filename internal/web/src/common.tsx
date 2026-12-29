// What the web UI's screens share: the API, formatting, the toast, and a
// few small pieces drawn the same way everywhere.
import { h, Component } from 'preact';
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { deliveryLine } from './logic';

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

export async function api(path: string, opts: { method?: string; body?: any; raw?: Blob; signal?: AbortSignal } = {}): Promise<any> {
  const method = opts.method || 'GET';
  const init: RequestInit = { method, credentials: 'same-origin', headers: {}, signal: opts.signal };
  // The daemon takes a change from a signed-in browser only with a JSON
  // (or, for an upload, image) Content-Type, even when there is no body.
  if (opts.raw !== undefined) {
    (init.headers as any)['Content-Type'] = opts.raw.type || 'application/octet-stream';
    init.body = opts.raw;
  } else if (opts.body !== undefined || (method !== 'GET' && method !== 'HEAD')) {
    (init.headers as any)['Content-Type'] = 'application/json';
    if (opts.body !== undefined) init.body = JSON.stringify(opts.body);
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

// A link the daemon gave, for an href: only an http(s) one, so a
// javascript: or data: URL in a ticket, PR or doc can't run in the page.
export function safeHref(u?: string): string | undefined {
  if (!u) return undefined;
  try { const p = new URL(u, location.href).protocol; return p === 'http:' || p === 'https:' ? u : undefined; } catch { return undefined; }
}
export const wpath = (id: string) => '/works/' + enc(id);
export const wsURL = (path: string) => (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + path;
const PHONE = '(max-width: 699px)';
export const isPhone = () => window.matchMedia(PHONE).matches;
// isPhone, kept current: the component draws again when it changes.
export function usePhone() {
  const [on, setOn] = useState(isPhone);
  useEffect(() => {
    const m = window.matchMedia(PHONE);
    const f = () => setOn(m.matches);
    m.addEventListener('change', f);
    return () => m.removeEventListener('change', f);
  }, []);
  return on;
}
export const isWide = () => window.matchMedia('(min-width: 1100px)').matches;
export const when = (unix: number) => (unix ? new Date(unix * 1000).toLocaleString() : '');

// How long ago a unix time was, '' for none. Short, for the sidebar: now,
// 5m, 3h, 2d. Long, in sentences: just now, 5 min ago, 3h ago, yesterday,
// 4 days ago, 2 weeks ago, then the date.
export function ago(unix: number | undefined, { style = 'short', now = Date.now() }: { style?: 'short' | 'long'; now?: number } = {}) {
  if (!unix) return '';
  const s = Math.floor(now / 1000 - unix);
  const short = style === 'short';
  if (s < 60) return short ? 'now' : 'just now';
  if (s < 3600) return Math.floor(s / 60) + (short ? 'm' : ' min ago');
  if (s < 86400) return Math.floor(s / 3600) + (short ? 'h' : 'h ago');
  const d = Math.floor(s / 86400);
  if (short) return d + 'd';
  if (d < 7) return d === 1 ? 'yesterday' : d + ' days ago';
  const w = Math.floor(d / 7);
  return w < 5 ? plural(w, 'week', 'weeks') + ' ago' : new Date(unix * 1000).toLocaleDateString();
}

// "1 file", "3 files".
export const plural = (n: number, one: string, many: string) => n + ' ' + (n === 1 ? one : many);

export function took(ms: number) {
  const s = Math.max(0, Math.floor((ms || 0) / 1000));
  if (s < 60) return s + 's';
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}
export const since = (iso?: string, now = Date.now()) => (iso ? now - Date.parse(iso) : 0);

// Ticks every ms (a second by default) while on, so timers move.
export function useNow(on: boolean, ms = 1000) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!on) return;
    const t = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(t);
  }, [on, ms]);
  return now;
}

// A component that draws again only when one of its props changed (by
// ===), as preact/compat's memo.
export function memo<P extends object>(C: (props: P) => any) {
  return class Memo extends Component<P> {
    shouldComponentUpdate(next: P) {
      const a = this.props as any, b = next as any;
      for (const k in b) if (a[k] !== b[k]) return true;
      for (const k in a) if (!(k in b)) return true;
      return false;
    }
    render() { return h(C, this.props); }
  };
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

// A button's action: busy while it runs, a press while busy ignored, and
// an error shown as a toast.
export function useAction(): [boolean, (f: () => Promise<unknown>) => Promise<void>] {
  const [busy, setBusy] = useState(false);
  const going = useRef(false);
  const run = async (f: () => Promise<unknown>) => {
    if (going.current) return;
    going.current = true; setBusy(true);
    try { await f(); } catch (e) { fail(e); } finally { going.current = false; setBusy(false); }
  };
  return [busy, run];
}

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

// A two-letter mark for a repo or a person ("billing-service" is BS, "Dana
// Quill" DQ), and a colour of its own from a palette, the same every time.
export function initials(name: string) {
  const words = name.split(/[\s._-]+/).filter(Boolean);
  return (words.length >= 2 ? words[0][0] + words[1][0] : name.slice(0, 2)).toUpperCase();
}
const HUES = ['#2dd4bf', '#818cf8', '#f472b6', '#fbbf24', '#60a5fa', '#a3e635', '#fb923c'];
export function hue(name: string, palette = HUES) { let s = 0; for (const c of name) s += c.codePointAt(0) || 0; return palette[s % palette.length]; }

// A repo's mark, in its colour.
export function Badge({ name }: { name: string }) {
  const c = hue(name);
  return <span class="badge" style={`color:${c};background:${c}29`}>{initials(name)}</span>;
}

// Catches an error drawing what's inside it and shows fallback instead, so
// one bad piece (a chat item, say) can't take the whole page down.
export class Boundary extends Component<{ fallback?: any; children?: any }, { failed: boolean }> {
  state = { failed: false };
  componentDidCatch(e: any) { console.error(e); this.setState({ failed: true }); }
  render() { return this.state.failed ? (this.props.fallback ?? null) : this.props.children; }
}

// Closes a popover (a menu under a button) on a press outside ref's element,
// which holds the button and the menu, or on Escape. That Escape goes no
// further, so a sheet the popover is in stays open.
export function usePopover(ref: { current: HTMLElement | null }, open: boolean, setOpen: (on: boolean) => void) {
  useLayoutEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => { if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false); };
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape' && !composing(e)) { e.stopPropagation(); setOpen(false); } };
    document.addEventListener('pointerdown', away);
    document.addEventListener('keydown', esc);
    return () => { document.removeEventListener('pointerdown', away); document.removeEventListener('keydown', esc); };
  }, [open]);
}

// A status dot: ok green, warn amber, danger red, unknown grey.
export type DotKind = 'ok' | 'warn' | 'danger' | 'unknown';
const dotVar = (k: DotKind) => (k === 'ok' ? 'var(--success)' : k === 'warn' ? 'var(--warning)' : k === 'danger' ? 'var(--danger)' : 'var(--faint)');
export function Dot({ kind, size = 6 }: { kind: DotKind; size?: number }) {
  return <span class="dot" style={`background:${dotVar(kind)};width:${size}px;height:${size}px`} />;
}

type PageProps = {
  title: string; onClose: () => void; backLabel?: string; cls?: string; children: any;
  search?: { placeholder: string; value: string; change: (value: string) => void; submit?: () => void };
};

export function WorkspacePage({ title, onClose, backLabel, cls, children, search }: PageProps) {
  useLayoutEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented || e.isComposing || document.querySelector('.backdrop, .menu, .pop')) return;
      if (search?.value) search.change('');
      else onClose();
    };
    window.addEventListener('keydown', key);
    return () => window.removeEventListener('keydown', key);
  }, [onClose, search]);
  return <main class="workspace-page" aria-label={title}>
    <header class="set-head">
      <button class="btn quiet" onClick={onClose} title="Go back (Esc)">‹ {backLabel || 'Back to tasks'}</button>
      <h2>{title}</h2>
      {search && <input type="search" class="field" placeholder={search.placeholder} aria-label={search.placeholder}
        value={search.value} onInput={(e: any) => search.change(e.currentTarget.value)}
        onKeyDown={(e: KeyboardEvent) => { if (e.key === 'Enter' && !e.isComposing) search.submit?.(); }} />}
    </header>
    <div class={'sheet ' + (cls || '')}>{children}</div>
  </main>;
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
// way, in (the agent's transcript shows it), or not, with why on hover and
// Send again. A delivered message has a quiet Send again too. Send again
// names the card (wr-, pr-, pi-), as the Mac app does: the daemon sends its
// latest message, or makes it again for a card from before deliveries were
// kept (no d), which says what fallback gives.
export function SentLine({ workId, card, d, fallback, ro }: { workId: string; card: string; d?: any; fallback?: string; ro?: boolean }) {
  const [busy, run] = useAction();
  const again = () => run(() => api(wpath(workId) + '/deliveries/' + enc(card || d?.id) + '/resend', { method: 'POST' }));
  const l = deliveryLine(d, fallback);
  if (l.kind === 'none') return null;
  if (l.kind === 'sending') return <div class="small muted sent-line" role="status"><span class="spin" /> {l.text}</div>;
  if (l.kind === 'failed') {
    return (
      <div class="small sent-line" role="alert">
        <span class="c-danger" title={l.why}>⚠ {l.text}</span>
        {l.why && <span class="small muted sent-why">{l.why}</span>}
        <button class="btn" disabled={busy || ro} title={l.why} onClick={again}>{busy ? 'Sending…' : 'Send again'}</button>
      </div>
    );
  }
  return (
    <div class="small sent-line">
      {l.text && <span class="c-success">{l.text}</span>}
      <button class="btn quiet sent-again" disabled={busy || ro} title="Send the same message to the agent again" onClick={again}>{busy ? 'Sending…' : 'Send again'}</button>
    </div>
  );
}

// Whether a key press is part of an IME composition (Japanese, Chinese,
// Korean input, or accents on some keyboards): its Enter picks a candidate
// and must not send. Safari reports such presses as keyCode 229.
export const composing = (e: KeyboardEvent) => e.isComposing || e.keyCode === 229;

// Focusing a field with a tap without scrolling the page: iOS scrolls the
// whole document to bring a field above the keyboard, which pushes the app
// off screen. The first tap on a field not focused yet focuses it with
// preventScroll (the app then fits itself above the keyboard); a drag that
// starts on it still scrolls, and later taps place the caret as usual.
export function tapFocus(get: () => HTMLTextAreaElement | HTMLInputElement | null) {
  let x = 0, y = 0;
  return {
    onTouchStart: (e: TouchEvent) => { const t = e.touches[0]; if (t) { x = t.clientX; y = t.clientY; } },
    onTouchEnd: (e: TouchEvent) => {
      const el = get();
      const t = e.changedTouches[0];
      if (!el || el.disabled || document.activeElement === el || !t) return;
      if (Math.abs(t.clientX - x) > 10 || Math.abs(t.clientY - y) > 10) return;
      if (e.cancelable) e.preventDefault();
      el.focus({ preventScroll: true });
    },
  };
}
