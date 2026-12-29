// Work areas: the sidebar's named, coloured groups, as the Mac app shows
// them. The main machine keeps them and where each work is; an "areas"
// event (and the snapshot) brings every change.
import { h } from 'preact';
import { useState, useEffect, useRef } from 'preact/hooks';
import { api, fail, ls, wpath } from './common';

type Work = any;
export type Area = { id: string; name: string; color: string; position: number; collapsed?: boolean };
export type Areas = { areas: Area[]; places: Record<string, { area?: string; position?: number }> };
// The area editor: a new area (moving a work in once made) or one being
// changed.
export type Editing = { id?: string; work?: string };
// Where a dragged work or area would land, for the blue line.
type Spot = { kind: 'work' | 'area' | 'new'; area: string; before?: string } | null;

export const SWATCHES: [string, string][] = [
  ['#f0883e', 'Orange'], ['#4c8dff', 'Blue'], ['#3fb950', 'Green'], ['#b083f0', 'Purple'],
  ['#f778ba', 'Pink'], ['#e3b341', 'Yellow'], ['#39c5cf', 'Teal'], ['#8b8b90', 'Grey'],
];
const GREY = '#8b8b90';

// A value every component using it follows.
function shared<T>(init: T) {
  let v = init;
  const subs = new Set<(v: T) => void>();
  return {
    get: () => v,
    set: (n: T) => { v = n; subs.forEach((f) => f(n)); },
    use: (): T => {
      const [s, set] = useState(v);
      useEffect(() => { subs.add(set); set(v); return () => { subs.delete(set); }; }, []);
      return s;
    },
  };
}

const areasNow = shared<Areas>({ areas: [], places: {} });
const editorNow = shared<Editing | null>(null);
export const useAreas = areasNow.use;
export const useAreaEditor = editorNow.use;
export const openAreaEditor = (e: Editing | null) => editorNow.set(e);
export function setAreas(a: any) {
  if (a) areasNow.set({ areas: a.areas || [], places: a.places || {} });
}

// The area a work is in; "" is Unsorted, as is an area that's gone.
export function areaOf(a: Areas, id: string): string {
  const x = a.places[id]?.area || '';
  return a.areas.some((ar) => ar.id === x) ? x : '';
}

// The area new work starts in: the one last opened.
let newArea = '';
export const noteOpened = (id: string) => { newArea = areaOf(areasNow.get(), id); };
export const newWorkArea = () => (areasNow.get().areas.some((a) => a.id === newArea) ? newArea : undefined);

// The first colour no area uses yet.
export function nextColor(areas: Area[]): string {
  const used = areas.map((a) => a.color);
  return (SWATCHES.find((s) => !used.includes(s[0])) || SWATCHES[areas.length % SWATCHES.length])[0];
}

// Unsorted ("") then each area, with their works in order: by position,
// then in the order given.
export function groups(a: Areas, works: Work[]): { id: string; works: Work[] }[] {
  const by: Record<string, Work[]> = {};
  for (const w of works) (by[areaOf(a, w.id)] ||= []).push(w);
  const pos = (w: Work) => a.places[w.id]?.position || 0;
  const sorted = (ws: Work[] = []) => ws.map((w, i) => [w, i] as const)
    .sort((x, y) => pos(x[0]) - pos(y[0]) || x[1] - y[1]).map((x) => x[0]);
  return [{ id: '', works: sorted(by['']) }, ...a.areas.map((ar) => ({ id: ar.id, works: sorted(by[ar.id]) }))];
}

const call = (path: string, method: string, body?: any) => api(path, { method, body }).then(setAreas).catch(fail);
export const placeWork = (id: string, area: string, before?: string) => call(wpath(id) + '/area', 'PUT', { area, before: before || '' });
const editArea = (id: string, body: any) => call('/areas/' + encodeURIComponent(id), 'PATCH', body);
const deleteArea = (id: string) => call('/areas/' + encodeURIComponent(id), 'DELETE');
async function newAreaFor(name: string, color: string, work?: string) {
  const before = areasNow.get().areas.map((a) => a.id);
  try {
    const a = await api('/areas', { method: 'POST', body: { name, color, work } });
    setAreas(a);
    const made = (a.areas || []).find((x: Area) => !before.includes(x.id));
    if (made) newArea = made.id;
  } catch (e) { fail(e); }
}
function moveArea(id: string, before: string) {
  const ids = areasNow.get().areas.map((a) => a.id).filter((x) => x !== id);
  const i = before ? ids.indexOf(before) : -1;
  ids.splice(i < 0 ? ids.length : i, 0, id);
  call('/areas/order', 'PUT', { ids });
}

// "Move to area" in a work's right-click menu.
export function areaMenuItems(w: Work): any[] {
  const a = areasNow.get(), cur = areaOf(a, w.id);
  return [
    { heading: true, label: 'Move to area' },
    { label: 'Unsorted', run: () => placeWork(w.id, ''), disabled: cur === '' },
    ...a.areas.map((ar) => ({ label: ar.name, run: () => placeWork(w.id, ar.id), disabled: cur === ar.id })),
    { label: 'New area…', run: () => openAreaEditor({ work: w.id }) },
  ];
}

// The sidebar's works below the pinned ones: Unsorted (when it has works),
// each area, and the new area editor or, while a work is dragged, a place
// to drop it for a new area. row draws a work's tile, with the drag
// handlers to put on it.
export function AreaList({ works, waiting, row }: { works: Work[]; waiting: (w: Work) => boolean; row: (w: Work, dnd: any, cls: string) => any }) {
  const a = useAreas();
  const editing = useAreaEditor();
  const [drag, setDrag] = useState<{ work?: string; area?: string } | null>(null);
  const [spot, setSpot] = useState<Spot>(null);
  const [unsortedShut, setUnsortedShut] = useState(ls.get('unsortedCollapsed') === '1');
  const same = (x: Spot, y: Spot) => JSON.stringify(x) === JSON.stringify(y);
  const over = (s: Spot) => (e: DragEvent) => {
    if (!drag || !s) return;
    e.preventDefault(); e.stopPropagation();
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
    if (!same(s, spot)) setSpot(s);
  };
  const end = () => { setDrag(null); setSpot(null); };
  const drop = (e: DragEvent) => {
    e.preventDefault(); e.stopPropagation();
    const s = spot;
    end();
    if (!drag || !s) return;
    if (s.kind === 'area' && drag.area) moveArea(drag.area, s.area);
    else if (s.kind === 'new' && drag.work) openAreaEditor({ work: drag.work });
    else if (s.kind === 'work' && drag.work && s.before !== drag.work) placeWork(drag.work, s.area, s.before);
  };
  const start = (d: { work?: string; area?: string }, text: string) => (e: DragEvent) => {
    e.stopPropagation();
    e.dataTransfer?.setData('text/plain', text);
    if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move';
    setDrag(d);
  };
  // An area dropped on another goes before it; on Unsorted, first.
  const areaSpot = (id: string): Spot => (drag?.area ? { kind: 'area', area: id || a.areas[0]?.id || '' } : null);

  return (
    <div class="areas">
      {groups(a, works).map((g) => {
        const ar = a.areas.find((x) => x.id === g.id);
        if (editing && editing.id && editing.id === g.id) return <AreaEditor editing={editing} areas={a.areas} works={works} />;
        if (!ar && !g.works.length && !drag?.work) return null;
        const color = ar ? ar.color : GREY;
        const shut = ar ? !!ar.collapsed : unsortedShut;
        const needs = shut ? g.works.filter(waiting).length : 0;
        const toggle = () => {
          if (ar) editArea(ar.id, { collapsed: !shut });
          else { ls.set('unsortedCollapsed', shut ? '' : '1'); setUnsortedShut(!shut); }
        };
        const last = { kind: 'work', area: g.id } as Spot;
        const boxSpot = (): Spot => (drag?.area ? areaSpot(g.id) : last);
        return (
          <div key={g.id || 'unsorted'}>
            {spot?.kind === 'area' && spot.area === g.id && g.id && <div class="drop-line" />}
            <section class={'area' + (spot?.kind === 'work' && spot.area === g.id ? ' over' : '') + (ar ? '' : ' unsorted')} style={`--ac:${color}`}
              aria-label={ar ? ar.name : 'Unsorted'} onDragOver={(e: any) => over(boxSpot())(e)} onDrop={drop}>
              <div class="area-h" draggable={!!ar} onDragStart={ar ? start({ area: ar.id }, ar.name) : undefined} onDragEnd={end}>
                <button class="area-t" onClick={toggle} aria-expanded={!shut}>
                  <span class="area-n">{ar ? ar.name : 'Unsorted'}</span>
                  <span class="area-c">{g.works.length}</span>
                  <span class="grow" />
                  {needs > 0 && <span class="area-needs">{needs} {needs === 1 ? 'needs' : 'need'} you</span>}
                  <svg class={'area-chev' + (shut ? ' shut' : '')} width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" aria-hidden="true"><path d="M6 9l6 6 6-6" /></svg>
                </button>
                {ar && <button class="icon area-more" onClick={() => openAreaEditor({ id: ar.id })} title="Edit area" aria-label="Edit area">•••</button>}
              </div>
              {!shut && g.works.map((w, i) => {
                const next = g.works[i + 1]?.id;
                const dnd = {
                  draggable: true,
                  onDragStart: start({ work: w.id }, w.summary || w.id),
                  onDragEnd: end,
                  onDragOver: (e: DragEvent) => {
                    if (drag?.area) return over(areaSpot(g.id))(e);
                    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
                    over({ kind: 'work', area: g.id, before: e.clientY > r.top + r.height / 2 ? next : w.id })(e);
                  },
                  onDrop: drop,
                };
                const cls = (drag?.work === w.id ? ' dragging' : '') + (spot?.kind === 'work' && spot.area === g.id && spot.before === w.id ? ' drop-above' : '');
                return row(w, dnd, cls);
              })}
              {!shut && ar && !g.works.length && (
                <button class="area-empty" onClick={() => { newArea = ar.id; }}>Drag a task here, or start a new task while this area is open</button>
              )}
              {!shut && same(spot, last) && <div class="drop-line end" />}
            </section>
          </div>
        );
      })}
      {spot?.kind === 'area' && spot.area === '' && <div class="drop-line" />}
      {editing && !editing.id ? <AreaEditor editing={editing} areas={a.areas} works={works} />
        : drag && (
          <div class={'area-new-drop' + (spot?.kind === 'new' || (spot?.kind === 'area' && !spot.area) ? ' over' : '')}
            onDragOver={(e: any) => over(drag.area ? { kind: 'area', area: '' } : { kind: 'new', area: '' })(e)} onDrop={drop}>
            ＋ {drag.work ? 'Drop here for a new area' : 'Drop here to move it last'}
          </div>
        )}
    </div>
  );
}

// Makes or changes an area in place: its name, one of eight colours and a
// preview. Return saves, Escape cancels.
function AreaEditor({ editing, areas, works }: { editing: Editing; areas: Area[]; works: Work[] }) {
  const cur = areas.find((a) => a.id === editing.id);
  const [name, setName] = useState(cur ? cur.name : '');
  const [color, setColor] = useState(cur ? cur.color : nextColor(areas));
  const ref = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    ref.current?.scrollIntoView({ block: 'nearest' });
    input.current?.focus();
  }, []);
  const close = () => openAreaEditor(null);
  const save = () => {
    const n = name.trim();
    if (editing.id) editArea(editing.id, { name: n || undefined, color });
    else newAreaFor(n || 'New area', color, editing.work);
    close();
  };
  const moving = editing.work ? works.find((w) => w.id === editing.work) : null;
  return (
    <div class="area-ed" ref={ref} style={`--ac:${color}`} role="group" aria-label={editing.id ? 'Edit area' : 'New area'}>
      <div class="area-ed-top"><span class="area-ed-t">{editing.id ? 'Edit area' : 'New area'}</span><span class="grow" /><span class="area-n">{name.trim() || 'New area'}</span></div>
      <label class="lbl" for="area-name">Name</label>
      <input id="area-name" ref={input} value={name} placeholder="Billing release, Infra, Personal..."
        onInput={(e: any) => setName(e.target.value)}
        onKeyDown={(e: any) => { if (e.key === 'Enter') { e.preventDefault(); save(); } if (e.key === 'Escape') { e.preventDefault(); close(); } }} />
      <span class="lbl">Colour</span>
      <div class="area-sw">
        {SWATCHES.map(([c, label]) => (
          <button key={c} class={'area-dot' + (c === color ? ' on' : '')} style={`--ac:${c}`} onClick={() => setColor(c)} aria-label={label} aria-pressed={c === color} title={label} />
        ))}
      </div>
      {moving && <div class="area-ed-moves">Moves “{moving.summary || moving.id}” into it</div>}
      <div class="area-ed-b">
        {editing.id && <button class="btn quiet c-danger" onClick={() => { close(); deleteArea(editing.id!); }} title="Its tasks go to Unsorted">Delete area</button>}
        <span class="grow" />
        <button class="btn quiet" onClick={close}>Cancel</button>
        <button class="btn primary" onClick={save}>{editing.id ? 'Save' : 'Create area'}</button>
      </div>
    </div>
  );
}
