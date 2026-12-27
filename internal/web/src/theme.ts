// The machine's look: its appearance mode and theme, from GET /appearance and
// "appearance" events, applied as CSS variables on :root plus classes for a
// theme's traits. app.css keeps Lasagna's own values as the fallback, so the
// page draws before sign-in and with a daemon that has no themes; the last
// appearance is cached so a reload paints in it straight away.
import { useState, useEffect } from 'preact/hooks';
import { api, ls } from './common';

export type Mode = { colors: Record<string, string>; ansi: string[] };
export type Theme = { id: string; name: string; about: string; mono?: boolean; font?: string; square?: boolean; bevel?: boolean; light: Mode; dark: Mode };
export type Appearance = { mode: string; theme: string; themes?: Theme[] };

const MONO = '"SF Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace';
const darkQuery = window.matchMedia('(prefers-color-scheme: dark)');

let state: Appearance | null = null;
let themes: Theme[] = [];
const listeners = new Set<() => void>();
// Every CSS variable set inline, to clear them again.
let set: string[] = [];

export const isDark = () => (state?.mode === 'dark' ? true : state?.mode === 'light' ? false : darkQuery.matches);
const currentTheme = () => themes.find((t) => t.id === state?.theme);
export const allThemes = () => themes;

// The theme's colours for the mode in effect, or null before any are known.
function resolved(): (Mode & { theme: Theme }) | null {
  const t = currentTheme();
  return t ? { ...(isDark() ? t.dark : t.light), theme: t } : null;
}

function apply() {
  const root = document.documentElement;
  const st = root.style;
  for (const v of set) st.removeProperty(v);
  set = [];
  const r = resolved();
  const cls = root.classList;
  cls.remove('t-nyc', 't-mono', 't-font', 't-square', 't-bevel', 't-title', 't-sel');
  st.removeProperty('color-scheme');
  const metas = document.querySelectorAll('meta[name="theme-color"]');
  // Lasagna following the system is app.css as it always was.
  if (!r || (r.theme.id === 'lasagna' && state?.mode === 'system')) {
    metas.forEach((m) => m.setAttribute('content', m.getAttribute('media')?.includes('dark') ? '#000000' : '#fcfcfc'));
    return;
  }
  const put = (k: string, v: string) => { st.setProperty(k, v); set.push(k); };
  for (const [k, v] of Object.entries(r.colors)) put('--' + k.replace(/_/g, '-'), v);
  const dark = isDark();
  put('--shadow', dark ? '0 10px 32px rgba(0, 0, 0, .55)' : '0 8px 28px rgba(0, 0, 0, .12)');
  st.setProperty('color-scheme', dark ? 'dark' : 'light');
  const t = r.theme;
  if (t.id === 'nyc') {
    cls.add('t-nyc');
    put('--newsprint', newsprint());
  }
  if (t.font || t.mono) { put('--ui-font', t.font || MONO); cls.add('t-font'); }
  if (t.mono) cls.add('t-mono');
  if (t.square) cls.add('t-square');
  if (t.bevel) cls.add('t-bevel');
  const c = r.colors;
  if (c.title_bg) {
    put('--title-fill', c.title_bg2 ? `linear-gradient(90deg, ${c.title_bg}, ${c.title_bg2})` : c.title_bg);
    cls.add('t-title');
  }
  if (c.sel_bg !== c.selected || c.sel_fg !== c.text) cls.add('t-sel');
  metas.forEach((m) => m.setAttribute('content', c.title_bg || c.canvas));
}

function changed() {
  apply();
  listeners.forEach((f) => f());
}

function save() {
  ls.set('appearance', JSON.stringify({ mode: state?.mode, theme: state?.theme, themes }));
}

function take(a: Appearance) {
  if (a.themes && a.themes.length) themes = a.themes;
  state = { mode: a.mode || 'system', theme: a.theme || 'lasagna' };
  save();
  changed();
}

// load asks the daemon for the machine's look. An old daemon has none, and
// the page stays in Lasagna's.
export function load() {
  return api('/appearance').then((a: Appearance) => { if (a && a.themes) take(a); }).catch(() => {});
}

// onEvent takes an "appearance" event's mode and theme.
export function onEvent(a: Appearance | undefined) {
  if (!a) return;
  if (!themes.length) { load(); return; }
  take({ mode: a.mode, theme: a.theme });
}

// change sets the machine's mode or theme for every UI on it.
export async function change(req: { mode?: string; theme?: string }) {
  take(await api('/appearance', { method: 'PUT', body: req }));
}

// The terminal's colours, for xterm.js; null keeps the page's own.
export function xtermTheme(): Record<string, string> | null {
  const r = resolved();
  if (!r) return null;
  const c = r.colors;
  const out: Record<string, string> = { background: c.term_bg, foreground: c.term_fg, cursor: c.term_cursor, cursorAccent: c.term_bg, selectionBackground: c.term_selection };
  const names = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'];
  (r.ansi || []).forEach((v, i) => { out[(i < 8 ? '' : 'bright') + (i < 8 ? names[i] : names[i - 8][0].toUpperCase() + names[i - 8].slice(1))] = v; });
  return out;
}

export function subscribe(f: () => void) { listeners.add(f); return () => { listeners.delete(f); }; }

// useAppearance re-renders a component when the look changes.
export function useAppearance() {
  const [, bump] = useState(0);
  useEffect(() => subscribe(() => bump((n) => n + 1)), []);
  return state;
}

darkQuery.addEventListener?.('change', () => { if (state?.mode === 'system') changed(); });

// Paint in the last look this browser saw, before anything else draws.
try {
  const c = JSON.parse(ls.get('appearance') || 'null');
  if (c && Array.isArray(c.themes) && c.themes.length) { themes = c.themes; state = { mode: c.mode || 'system', theme: c.theme || 'lasagna' }; apply(); }
} catch { /* nothing cached */ }

// Match the Mac ink tile, including its seed, without a network asset.
let tile: string | undefined;
function newsprint(): string {
  if (tile) return tile;
  const canvas = document.createElement('canvas');
  const size = 320;
  canvas.width = canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (!ctx) return 'none';
  const bitmap = ctx.createImageData(size, size);
  let seed = 873;
  const random = () => ((seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0) / 4294967296);
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const dx = (x + (Math.floor(y / 10) % 2) * 5) % 10 - 4.5;
      const dy = y % 10 - 4.5;
      const wave = Math.sin((x + 2 * y) * 2 * Math.PI / size);
      const edge = 2.2 + wave + random() * 0.7 - Math.hypot(dx, dy);
      const fleck = random(), light = fleck < 0.029;
      const strength = light ? 0.42 : fleck > 0.986 ? 0.55 : Math.min(1, Math.max(0, edge)) * 0.28;
      const i = (y * size + x) * 4;
      if (light) bitmap.data.fill(255, i, i + 3);
      bitmap.data[i + 3] = Math.floor(strength * 255);
    }
  }
  ctx.putImageData(bitmap, 0, 0);
  return (tile = 'url(' + canvas.toDataURL() + ')');
}
