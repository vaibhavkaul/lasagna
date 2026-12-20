// Settings > Your Lasagna: how this machine's Lasagna is used (Everyday work
// or Developer), what the apps show, and how new works start, from GET /use
// and "use" events. The daemon keeps it, so the Mac app and every browser
// match. Until it answers, everything shows, as before the setting.
import { useState, useEffect } from 'preact/hooks';
import { api } from './common';

export type UseShow = { results: boolean; repos: boolean; changes: boolean; prs: boolean; branches: boolean; terminal: boolean };
export type WorkKind = { label: string; prompt: string };
export type Use = { mode: string; show: UseShow; custom: boolean; folder: string; kinds: WorkKind[] };

let state: Use = {
  mode: 'developer', custom: false, folder: '', kinds: [],
  show: { results: true, repos: true, changes: true, prs: true, branches: true, terminal: true },
};
const listeners = new Set<() => void>();

function take(u: Use) {
  if (!u || !u.show) return;
  state = u;
  listeners.forEach((f) => f());
}

export const title = (mode: string) => (mode === 'everyday' ? 'Everyday work' : 'Developer');

// load asks the daemon; an old daemon has no setting and nothing changes.
export function load() { return api('/use').then(take).catch(() => {}); }
export function onEvent(u: Use | undefined) { if (u) take(u); }
// change picks a mode (resetting its switches), sets the switches, or sets
// the folder.
export async function change(req: { mode?: string; show?: UseShow; folder?: string }) { take(await api('/use', { method: 'PUT', body: req })); }

// useUse re-renders a component when the setting changes.
export function useUse() {
  const [, bump] = useState(0);
  useEffect(() => { const f = () => bump((n) => n + 1); listeners.add(f); return () => { listeners.delete(f); }; }, []);
  return state;
}

// A part that is off still shows on a work that has it.
const hasWorktree = (w: any) => (w.repos || []).some((r: any) => r.worktree);
export const showsChanges = (u: Use, w: any) => u.show.changes || hasWorktree(w);
export const showsShip = (u: Use, w: any) => u.show.prs || hasWorktree(w);
export const showsRepos = (u: Use, w: any) => u.show.repos || (w.repos || []).length > 0;

// startWith puts kind k's start in front of the summary, in place of
// another kind's.
export function startWith(k: WorkKind, summary: string, kinds: WorkKind[]) {
  const o = kinds.find((x) => summary.startsWith(x.prompt));
  return k.prompt + (o ? summary.slice(o.prompt.length) : summary);
}

// folderName is the folder a plain work with this summary gets, as the
// daemon names it (before any number for a name already taken).
export function folderName(summary: string) {
  let s = summary.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
  if (s.length > 40) {
    s = s.slice(0, 40);
    const i = s.lastIndexOf('-');
    if (i > 20) s = s.slice(0, i);
    s = s.replace(/-+$/, '');
  }
  return s || 'new-work';
}
