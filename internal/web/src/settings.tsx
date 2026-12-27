// Workspace, agents, appearance, voice and connection settings, plus the
// independent Machines view for joined machines and build boxes.
import { h, Fragment } from 'preact';
import { useState, useEffect, useRef } from 'preact/hooks';
import { ls, api, enc, fail, Badge, Sheet, WorkspacePage, Switch, Dot, DotKind, copyText, useNow, ago, safeHref, usePhone } from './common';
import * as Look from './theme';
import * as Use from './use';
import { AgentSettings } from './agents';
import { settingsSection, type SettingsSection } from './route';

// ---- formatting ------------------------------------------------------------

const money = (n: number) => '$' + (n || 0).toFixed(2);
const Cloud = {
  hourly: (p: number) => money(p) + '/h',
  soFar: (c: number) => (c < 0.005 ? '' : money(c) + ' so far'),
  size: (b: any) => `${b.vcpu} vCPU · ${b.memory_gib} GiB · ${b.disk_gib} GiB disk`,
  monthly: (perHour: number) => '~' + money(perHour * 730) + '/mo',
  // What a stopped machine costs an hour (its disk past the free part), or
  // null when the provider's disk price is unknown.
  stoppedPrice(p: any, diskGib: number): number | null {
    const per = p?.price_per_gib_disk;
    if (!per || per <= 0) return null;
    return Math.max(diskGib - (p?.free_disk_gib || 0), 0) * per;
  },
  whileStopped(p: any, diskGib: number) {
    const s = Cloud.stoppedPrice(p, diskGib);
    if (s === null) return 'storage is billed while stopped';
    return `about ${money(s * 730)}/month while stopped (${diskGib} GiB disk)`;
  },
  both(b: any) {
    if (!b.stopped_per_hour && b.stopped_per_hour !== 0) return Cloud.hourly(b.price_per_hour) + ' running · storage billed while stopped';
    return Cloud.hourly(b.price_per_hour) + ' running · ' + Cloud.monthly(b.stopped_per_hour) + ' stopped';
  },
  price: (p: any, vcpu: number, mem: number) => (p ? vcpu * (p.price_per_vcpu || 0) + mem * (p.price_per_gib_mem || 0) : 0),
};

// What a build box is doing, in one place, so the sidebar row and the
// detail agree: an action under way first, then setting up, then the
// provider's own state.
const BoxStatus = {
  // A resize under way: a new box takes this one's place.
  resizing(b: any): string | null {
    const r = b.resize;
    if (!r || r.state === 'failed') return null;
    const name = r.new_name || 'the new box';
    switch (r.state) {
      case 'creating': return `Making ${name}…`;
      case 'installing': return r.step ? `Installing ${name}: ${r.step}` : `Installing ${name}…`;
      case 'moving': return 'Moving works…';
      case 'deleting': return 'Deleting the old box…';
    }
    return 'Resizing…';
  },
  busy(b: any): string | null {
    const resizing = BoxStatus.resizing(b);
    if (resizing) return resizing;
    switch (b.pending) {
      case 'deleting': return 'Deleting…';
      case 'stopping': return 'Stopping…';
      case 'starting': return 'Starting…';
    }
    if (b.state === 'starting') return 'Starting…';
    if (b.state === 'stopping') return 'Stopping…';
    if (b.state === 'deleting') return 'Deleting…';
    if (b.state === 'running') {
      if (b.phase === 'creating') return 'Creating…';
      if (b.phase === 'installing tools') return b.setup_step ? `Installing tools: ${b.setup_step}` : 'Installing tools…';
    }
    return null;
  },
  settled(b: any): string {
    switch (b.state) {
      case 'running':
        if (b.phase === 'failed') return 'Setup failed';
        if (b.phase === 'setup not confirmed') return 'Setup not confirmed';
        return 'Ready';
      case 'stopped': return 'Stopped';
      case 'failed': return 'Failed';
    }
    const s = b.state || '';
    return s ? s[0].toUpperCase() + s.slice(1) : '';
  },
  short(b: any): string {
    if (BoxStatus.resizing(b)) return 'Resizing…';
    const busy = BoxStatus.busy(b);
    if (!busy) return BoxStatus.settled(b);
    return busy.startsWith('Installing') ? 'Installing…' : busy;
  },
  dot(b: any): DotKind {
    if (BoxStatus.busy(b)) return 'warn';
    if (b.state === 'running') return b.phase === 'failed' || b.phase === 'setup not confirmed' ? 'warn' : 'ok';
    if (b.state === 'failed') return 'warn';
    return 'unknown';
  },
  // "still working…" once an action or setup has run past two minutes.
  slow(b: any, now = Date.now()): boolean {
    if (!BoxStatus.busy(b)) return false;
    const since = (BoxStatus.resizing(b) && b.resize.started) || b.pending_since || b.started_at || b.created_at || 0;
    return since > 0 && now / 1000 - since > 120;
  },
};

const gb = (b: number) => { const g = (b || 0) / 1073741824; return g < 10 ? g.toFixed(1) + ' GB' : g.toFixed(0) + ' GB'; };
const roomText = (st: any) => (st.room <= 0 ? 'No room for more agents' : `Room for about ${st.room} more agent${st.room === 1 ? '' : 's'}`);
const roomColor = (st: any) => (!st ? 'var(--faint)' : st.room <= 0 ? 'var(--danger)' : st.room <= 2 ? 'var(--warning)' : 'var(--success)');
function seen(at?: number) {
  const a = ago(at);
  return !a ? 'Never connected' : a === 'now' ? 'Seen just now' : `Seen ${a} ago`;
}

// ---- the frame -------------------------------------------------------------

const SECTIONS: [SettingsSection, string, string][] = [
  ['workspace', 'Workspace', '▱'], ['agents', 'Agents', '⌘'], ['appearance', 'Appearance', '◐'],
  ['voice', 'Voice', '♩'], ['connections', 'Connections', '↔'],
];

const SETTINGS_SUMMARIES: Record<SettingsSection, string> = {
  workspace: 'Choose how you work, where new work is saved, and which features you see.',
  agents: 'Choose the default agent and check which agents are available on this machine.',
  appearance: 'Choose a theme and set when Lasagna uses light or dark mode.',
  voice: 'Manage the Whisper speech recognition engine and models for Mac dictation.',
  connections: 'Connect other devices to Lasagna and manage access from this browser.',
};

export function Settings({ section: asked, host, onLogout, onClose }: { section?: SettingsSection; host: string; onLogout: () => void; onClose: () => void }) {
  const [section, setSection] = useState<SettingsSection>(asked || settingsSection(ls.get('settingsTab')) || 'workspace');
  const [showMain, setShowMain] = useState(!!asked);
  const phone = usePhone();
  useEffect(() => { ls.set('settingsTab', section); }, [section]);
  useEffect(() => { if (asked) { setSection(asked); setShowMain(true); } }, [asked]);
  useEffect(() => {
    if (phone && showMain) document.getElementById('settings-section-title')?.focus();
  }, [phone, showMain, section]);
  const choose = (id: SettingsSection) => { setSection(id); setShowMain(true); };
  const [query, setQuery] = useState('');
  const sections = SECTIONS.filter(([id, label]) => (label + ' ' + SETTINGS_SUMMARIES[id]).toLowerCase().includes(query.trim().toLowerCase()));
  const title = SECTIONS.find(([id]) => id === section)?.[1];
  return (
    <WorkspacePage title="Settings" onClose={onClose} cls="wide settings"
      search={phone && showMain ? undefined : { placeholder: 'Search settings', value: query, change: setQuery,
        submit: () => { if (sections.length) choose(sections[0][0]); } }}>
      <div class={'set-body pref-body' + (showMain ? ' detail' : '')}>
        <nav class="set-side" aria-label="Settings sections">
          {!sections.length && <div class="empty">No matching settings</div>}
          {sections.map(([id, label, icon]) => <button key={id} class={'set-row' + (!phone && section === id ? ' on' : '')}
            aria-current={!phone && section === id ? 'true' : undefined} onClick={() => choose(id)}>
            <span class="set-dot muted" aria-hidden="true">{icon}</span><span class="grow">{label}</span><span class="pref-chevron muted" aria-hidden="true">›</span>
          </button>)}
        </nav>
        <section class="set-main pref-detail" aria-labelledby="settings-section-title">
          {(!phone || showMain) && <Fragment>
            <div class="pref-heading">
              {phone && <button class="btn quiet" onClick={() => setShowMain(false)}>‹ Settings</button>}
              <h3 id="settings-section-title" tabIndex={-1}>{title}</h3>
              <p>{SETTINGS_SUMMARIES[section]}</p>
            </div>
            {section === 'workspace' && <WorkspaceSettings />}
            {section === 'agents' && <div class="set-pad set-stack"><AgentSettings host={host} /><HelperSettings /></div>}
            {section === 'connections' && <ConnectionsSettings onLogout={onLogout} />}
            {section === 'voice' && <VoiceSettings />}
            {section === 'appearance' && <AppearanceSettings />}
          </Fragment>}
        </section>
      </div>
    </WorkspacePage>
  );
}

// ---- Workspace -------------------------------------------------------------

const MODES: [string, string, string][] = [
  ['everyday', '▤', 'Research, docs, tickets and answers. Code tools stay out of the way.'],
  ['developer', '⌘', 'Everything: repos, code changes, pull requests, branches and the terminal.'],
];
const SWITCHES: [keyof Use.UseShow, string, string][] = [
  ['results', 'Results and sources panel', 'Docs, sources and linked items beside a work.'],
  ['repos', 'Repos in New work', 'Off: works start without repos and save what they make in your folder.'],
  ['changes', 'Code changes', 'The diff and changed files on a work.'],
  ['prs', 'Pull requests', 'The PR button and PR card on a work.'],
  ['branches', 'Branches and worktrees', 'The branch on a work and in the list of works.'],
  ['terminal', 'Terminal', 'The Chat and Terminal switch on a work.'],
];

// The way Lasagna is used: a mode sets every switch to its preset, and each
// switch can then be changed. Kept by the daemon, so every app matches.
function WorkspaceSettings() {
  const u = Use.useUse();
  const [folder, setFolder] = useState(u.folder);
  useEffect(() => { Use.load(); }, []);
  useEffect(() => { setFolder(u.folder); }, [u.folder]);
  const set = (req: any) => Use.change(req).catch(fail);
  return (
    <div class="set-pad set-stack">
      <div class="set-sub">
        <div class="set-sh">How do you use Lasagna?</div>
        <div class="themes" role="radiogroup" aria-label="Mode">
          {MODES.map(([k, icon, about]) => (
            <button key={k} role="radio" aria-checked={u.mode === k} class={'theme-opt' + (u.mode === k ? ' on' : '')} onClick={() => set({ mode: k })}>
              <span aria-hidden="true">{icon}</span>
              <span class="grow"><b>{Use.title(k)}</b><small class="muted">{about}</small></span>
            </button>
          ))}
        </div>
        <div class="small muted">Switching only changes what you see and how new works start. Nothing is uninstalled and running works keep going. A hidden part still shows on a work that has it, such as a pull request.</div>
      </div>
      <div class="set-sub">
        <div class="row" style="justify-content:space-between">
          <div class="set-sh">What you see</div>
          {u.custom && <span class="small muted">Custom · <button class="btn quiet" onClick={() => set({ mode: u.mode })}>Reset to {Use.title(u.mode)}</button></span>}
        </div>
        {SWITCHES.map(([k, t, about]) => (
          <div class="helpers-t" key={k}>
            <span class="grow"><div style="font-weight:500;font-size:13px">{t}</div><div class="small muted">{about}</div></span>
            <Switch on={u.show[k]} label={t} onChange={(on: boolean) => set({ show: { ...u.show, [k]: on } })} />
          </div>
        ))}
      </div>
      <div class="set-sub">
        <div class="set-sh">{u.show.repos ? 'New works start in' : 'New works save in'}</div>
        {u.show.repos ? <div class="small muted">Your repos: each work picks the repo it needs and gets a worktree of its own.</div> : (
          <form class="row" onSubmit={(e: Event) => { e.preventDefault(); set({ folder }); }}>
            <input class="field grow mono" value={folder} onInput={(e: any) => setFolder(e.target.value)} aria-label="Folder for new works" />
            <button class="btn" type="submit" disabled={folder === u.folder}>Save</button>
          </form>
        )}
        {!u.show.repos && <div class="small muted">Each work gets a folder here, named for it, the first time it saves something.</div>}
      </div>
      {u.mode === 'developer' && <CodeFolder u={u} />}
      <div class="set-sub">
        <div class="set-sh">New work suggests</div>
        <div class="small muted">{u.kinds?.length ? u.kinds.map((k) => k.label).join(' · ') : 'Nothing: you describe each work yourself.'}</div>
      </div>
    </div>
  );
}

// Where your code lives: a folder on the daemon's machine, typed, since a
// browser can't pick one there. Lasagna clones repos into it and agents
// can read it; it isn't scanned.
function CodeFolder({ u, onSaved }: { u: Use.Use; onSaved?: () => void }) {
  const [code, setCode] = useState(u.code_folder || u.code_suggest || '');
  const [err, setErr] = useState('');
  useEffect(() => { setCode(u.code_folder || u.code_suggest || ''); }, [u.code_folder]);
  const save = async (e: Event) => {
    e.preventDefault(); setErr('');
    try { await Use.change({ mode: 'developer', code_folder: code }); onSaved?.(); } catch (x: any) { setErr(x.message || String(x)); }
  };
  return (
    <div class="set-sub">
      <div class="set-sh">Where your code lives</div>
      <form class="row" onSubmit={save}>
        <input class="field grow mono" value={code} placeholder="~/code" onInput={(e: any) => setCode(e.target.value)} aria-label="Where your code lives" />
        <button class="btn primary" type="submit" disabled={!code.trim() || code === u.code_folder}>Save</button>
      </form>
      {err ? <div class="small c-danger">{err}</div>
        : <div class="small muted">A folder on the machine Lasagna runs on. Repos a work needs are cloned here, and agents can read it. Lasagna learns each repo the first time a work edits in it.</div>}
    </div>
  );
}

// Welcome is the first-run question, independent of where Lasagna was
// started: Everyday work starts at once; Developer asks where the code
// lives. Developer without a code folder is asked that again on opening.
export function Welcome() {
  const u = Use.useUse();
  const [later, setLater] = useState(false);
  const [dev, setDev] = useState(false);
  if (!u.ask || later) return null;
  const askCode = dev || u.ask === 'code';
  return (
    <Sheet title="Welcome to Lasagna" onClose={() => setLater(true)}>
      <div class="set-pad set-stack">
        {askCode ? (
          <Fragment>
            <div class="set-sh" style="font-size:17px">Where does your code live?</div>
            <CodeFolder u={u} />
            <div class="row" style="justify-content:flex-end">
              {u.ask === 'mode' && <button class="btn quiet" onClick={() => setDev(false)}>Back</button>}
              <button class="btn quiet" onClick={() => setLater(true)}>Later</button>
            </div>
          </Fragment>
        ) : (
          <Fragment>
            <div class="set-sh" style="font-size:17px">How will you use Lasagna?</div>
            <div class="themes" role="radiogroup" aria-label="Mode">
              {MODES.map(([k, icon, about]) => (
                <button key={k} role="radio" aria-checked={false} class="theme-opt"
                  onClick={() => (k === 'developer' ? setDev(true) : Use.change({ mode: k }).catch(fail))}>
                  <span aria-hidden="true">{icon}</span>
                  <span class="grow"><b>{Use.title(k)}</b><small class="muted">{about}</small></span>
                </button>
              ))}
            </div>
            <div class="small muted">You can change this later in Settings › Workspace.</div>
          </Fragment>
        )}
      </div>
    </Sheet>
  );
}

// ---- Appearance ------------------------------------------------------------

// The machine's look, for every Lasagna UI on it: follow the system or
// always light or dark, and one of the built-in themes, applied on click.
// ---- Voice -------------------------------------------------------------------

// The machine's speech-to-text: Whisper running on this Mac. Setup and
// removal run on the daemon, so they work from here; trying it needs the
// Mac app's microphone. A "voice" event carries every change.
let voiceState: any = null;
const voiceListeners = new Set<() => void>();
function takeVoice(v: any) { if (v) { voiceState = v; voiceListeners.forEach((f) => f()); } }
export const onVoiceEvent = takeVoice;

const mb = (b: number) => (b >= 1e9 ? (b / 1e9).toFixed(1) + ' GB' : Math.round(b / 1e6) + ' MB');

function VoiceSettings() {
  const [, bump] = useState(0);
  const [pick, setPick] = useState('');
  useEffect(() => {
    const f = () => bump((n) => n + 1);
    voiceListeners.add(f);
    api('/voice').then(takeVoice).catch(fail);
    return () => { voiceListeners.delete(f); };
  }, []);
  const v = voiceState;
  if (!v) return <div class="set-pad"><div class="small muted">Loading…</div></div>;
  const chosen = pick || v.model;
  const model = (v.models || []).find((m: any) => m.name === chosen) || {};
  const setup = v.setup;
  const run = (p: Promise<any>) => p.then(takeVoice).catch(fail);
  const choose = (name: string) => {
    setPick(name);
    const m = (v.models || []).find((x: any) => x.name === name);
    if (m?.installed) run(api('/voice/model', { method: 'PUT', body: { model: name } }));
  };
  const remove = () => {
    if (!confirm(`Remove ${model.label}? It frees ${mb(model.size)}.`)) return;
    run(api('/voice/models/' + enc(model.name), { method: 'DELETE' }));
  };
  const ready = !!v.engine && model.installed && v.model === model.name;
  return (
    <div class="set-pad set-stack">
      <div class="set-sub">
        <div class="set-sh">Speech recognition</div>
        <div class="small muted">Talk instead of typing. Whisper runs on this Mac, so nothing you say leaves it.</div>
        <div class="helpers-t">
          <Dot kind={ready ? 'ok' : 'unknown'} />
          <span class="grow">{ready ? 'Ready' : 'Not set up'}</span>
        </div>
        <div class="small muted">Engine: {v.engine ? <span class="mono">{v.engine}</span> : v.brew ? 'not installed yet. Set up installs whisper.cpp with Homebrew.' : 'not installed. Install whisper.cpp, then click Set up.'}</div>
      </div>
      <div class="set-sub">
        <div class="set-sh">Model</div>
        <div class="themes" role="radiogroup" aria-label="Model">
          {(v.models || []).map((m: any) => (
            <button key={m.name} role="radio" aria-checked={chosen === m.name} class={'theme-opt' + (chosen === m.name ? ' on' : '')} disabled={!!setup} onClick={() => choose(m.name)}>
              <span class="grow"><b>{m.label}{m.recommended ? ' (recommended)' : ''}</b><small class="muted">{mb(m.size)}{m.installed ? ' on disk' : ' download'}</small></span>
            </button>
          ))}
        </div>
        {setup ? (
          <div class="meter">
            <div class="small muted">{setup.phase === 'engine' ? (setup.line || 'Installing whisper.cpp…') : `Downloading ${mb(setup.done || 0)} of ${mb(setup.total || 0)}`}</div>
            {setup.phase === 'model' && <div class="bar" role="progressbar" aria-label="Download" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(100 * (setup.done || 0) / (setup.total || 1))}>
              <i style={`width:max(4px, ${100 * (setup.done || 0) / (setup.total || 1)}%);background:var(--primary)`} /></div>}
          </div>
        ) : (
          <div class="row">
            {!(v.engine && model.installed) && <button class="btn primary" onClick={() => run(api('/voice/setup', { method: 'POST', body: { model: chosen } }))}>Set up</button>}
            {model.installed && <button class="btn" onClick={remove}>Remove</button>}
          </div>
        )}
        {v.error && <div class="small" style="color:var(--danger)">{v.error}</div>}
        <div class="small muted">Try it from Settings › Voice in the Mac app.</div>
      </div>
    </div>
  );
}

function AppearanceSettings() {
  const a = Look.useAppearance();
  useEffect(() => { Look.load(); }, []);
  const themes = Look.allThemes();
  const dark = Look.isDark();
  const pick = (req: { mode?: string; theme?: string }) => Look.change(req).catch(fail);
  if (!a || !themes.length) {
    return <div class="set-pad"><div class="empty"><b>Themes need a newer daemon</b>Update Lasagna on this machine to pick one.</div></div>;
  }
  return (
    <div class="set-pad set-stack">
      <div class="set-sub">
        <div class="set-sh">Color mode</div>
        <div class="seg" role="radiogroup" aria-label="Appearance" style="align-self:flex-start">
          {[['system', 'System'], ['light', 'Light'], ['dark', 'Dark']].map(([k, l]) =>
            <button key={k} role="radio" aria-checked={a.mode === k} class={'tabb' + (a.mode === k ? ' on' : '')} onClick={() => pick({ mode: k })}>{l}</button>)}
        </div>
      </div>
      <div class="set-sub">
        <div class="set-sh">Theme</div>
        <div class="themes" role="radiogroup" aria-label="Theme">
          {themes.map((t) => {
            const c = (dark ? t.dark : t.light).colors;
            return (
              <button key={t.id} role="radio" aria-checked={a.theme === t.id} class={'theme-opt' + (a.theme === t.id ? ' on' : '')} onClick={() => pick({ theme: t.id })}>
                <span class="sw" aria-hidden="true">
                  {['canvas', 'card', 'text', 'primary', 'success', 'warning', 'danger', 'box'].map((k) => <i key={k} style={`background:${c[k]}`} />)}
                </span>
                <span class="grow"><b>{t.name}</b><small class="muted">{t.about}</small></span>
              </button>
            );
          })}
        </div>
        <div class="small muted">Every Lasagna app on this machine uses it: the Mac app and this web UI on any device.</div>
      </div>
    </div>
  );
}

// A sidebar and the chosen row's detail. On a phone the sidebar shows
// first and a row opens its detail, with a way back.
function Split({ side, main, showMain, onBack, backLabel }: any) {
  return (
    <div class={'set-body' + (showMain ? ' detail' : '')}>
      <div class="set-side">{side}</div>
      <div class="set-main">
        <button class="btn quiet set-back" onClick={onBack}>‹ {backLabel}</button>
        {main}
      </div>
    </div>
  );
}

function SideHeading({ text }: { text: string }) { return <div class="set-hd">{text}</div>; }

function SideRow({ dot, busy, icon, title, hint, selected, onClick }: any) {
  return (
    <button class={'set-row' + (selected ? ' on' : '')} onClick={onClick} aria-current={selected ? 'true' : undefined}>
      <span class="set-dot">{busy ? <span class="spin" /> : <Dot kind={dot} size={7} />}</span>
      {icon && <span class="faint" aria-hidden="true" style="width:14px;text-align:center">{icon}</span>}
      <span class="grow ell">{title}</span>
      {hint && <span class="small muted ell" style="max-width:45%">{hint}</span>}
    </button>
  );
}

// ---- Machines --------------------------------------------------------------

export function Machines({ machines, nodes, works, host, onRefresh, onPick, onClose }: any) {
  const [query, setQuery] = useState('');
  return (
    <WorkspacePage title="Machines" onClose={onClose} cls="wide settings"
      search={{ placeholder: 'Search machines', value: query, change: setQuery }}>
      <MachinesSettings query={query} machines={machines} nodes={nodes} works={works} host={host} onRefresh={onRefresh} onPick={onPick} />
    </WorkspacePage>
  );
}

const selID = (m: any) => (m.this ? 'this' : m.cloud ? 'cloud:' + m.cloud.id : 'node:' + m.name);
const isBuild = (m: any) => m.kind === 'build' || !!m.cloud;
const machineDot = (m: any): DotKind => (m.cloud ? BoxStatus.dot(m.cloud) : !m.online ? 'unknown' : m.stats && m.stats.room <= 0 ? 'warn' : 'ok');
function machineHint(m: any, host: string) {
  if (m.this) return host.toLowerCase();
  if (m.cloud) {
    if (BoxStatus.busy(m.cloud)) return BoxStatus.short(m.cloud).toLowerCase();
    return m.cloud.state === 'running' && m.cloud.phase === 'ready' ? Cloud.hourly(m.cloud.price_per_hour) : BoxStatus.settled(m.cloud).toLowerCase();
  }
  if (!m.online) return 'offline';
  return m.stats ? `room for ${m.stats.room}` : '';
}
const providerDot = (p: any): DotKind => (p.configured ? (p.ok ? 'ok' : 'warn') : 'unknown');

function MachinesSettings({ query, machines, nodes, works, host, onRefresh, onPick }: any) {
  const [stored, setStored] = useState(ls.get('machinesSelection') || 'this');
  const [showMain, setShowMain] = useState(false);
  const [providers, setProviders] = useState<any[]>([]);
  const [wizard, setWizard] = useState(false);
  const loadProviders = () => api('/providers').then((p: any) => setProviders(p || [])).catch(() => {});
  useEffect(() => { loadProviders(); onRefresh(); }, []);
  const choose = (id: string) => { setStored(id); ls.set('machinesSelection', id); setShowMain(true); };
  const order = (m: any) => (m.this ? 0 : isBuild(m) ? 2 : 1);
  const rows = machines.map((m: any, i: number) => ({ m, i })).sort((a: any, b: any) => order(a.m) - order(b.m) || a.i - b.i).map((x: any) => x.m);
  const ids = rows.map(selID);
  const chosen = ids.includes(stored) || stored === 'commands' || (stored.startsWith('provider:') && providers.some((p) => 'provider:' + p.name === stored)) ? stored : ids[0] || 'this';
  const updateAll = () => api('/nodes/update-all', { method: 'POST' }).then(onRefresh).catch(fail);

  if (wizard) {
    return <div class="set-pad"><NewBoxWizard providers={providers} reloadProviders={loadProviders}
      done={(box: any) => { setWizard(false); if (box) { onRefresh(); choose('cloud:' + box.id); } }} /></div>;
  }

  const row = (m: any) => (
    <SideRow key={selID(m)} dot={machineDot(m)} busy={!!(m.cloud && BoxStatus.busy(m.cloud))} icon={isBuild(m) ? '▤' : m.this ? '▭' : '▣'}
      title={m.name} hint={machineHint(m, host)} selected={selID(m) === chosen} onClick={() => choose(selID(m))} />
  );
  const matches = (text: string) => text.toLowerCase().includes(query.trim().toLowerCase());
  const filtered = rows.filter((m: any) => matches(m.name + (m.this ? ' ' + host : '')));
  const boxes = filtered.filter(isBuild);
  const hosts = filtered.filter((m: any) => !isBuild(m));
  const sources = providers.filter(p => matches(p.title + ' ' + p.name));
  const side = (
    <Fragment>
      {!filtered.length && !sources.length && query.trim() && <div class="empty">No matching machines or providers</div>}
      {hosts.length > 0 && <SideHeading text="Lasagna machines" />}
      {hosts.map(row)}
      {updatable(nodes).length > 0 && <button class="set-row add" onClick={updateAll}
        title="Run lasagna update on every joined machine that is behind">
        <span class="set-dot">↑</span><span class="grow">Update all ({updatable(nodes).length})</span></button>}
      <SideHeading text="Build boxes" />
      {boxes.map(row)}
      <button class="set-row add" onClick={() => setWizard(true)} title="Make a build box at a cloud provider: compute for builds, no Claude on it">
        <span class="set-dot">+</span><span class="grow">New build box…</span></button>
      <SideRow dot="unknown" icon="⌘" title="Commands that run on the box" selected={chosen === 'commands'} onClick={() => choose('commands')} />
      {sources.length > 0 && <SideHeading text="Providers" />}
      {sources.map((p) => <SideRow key={p.name} dot={providerDot(p)} title={p.title} hint={p.configured ? (p.ok ? 'set up' : 'key refused') : 'not set up'}
        selected={chosen === 'provider:' + p.name} onClick={() => choose('provider:' + p.name)} />)}
    </Fragment>
  );
  let main;
  const provider = chosen.startsWith('provider:') ? providers.find((p) => 'provider:' + p.name === chosen) : null;
  const machine = machines.find((m: any) => selID(m) === chosen);
  if (chosen === 'commands') {
    main = <BoxCommandsSection />;
  } else if (provider) {
    main = (
      <Fragment>
        <p class="muted" style="margin:0;font-size:13px">Build boxes run your builds: commands only, no Claude or Lasagna on them. Lasagna makes them at {provider.title} with your own account.</p>
        <ProviderSetup provider={provider} reload={loadProviders} />
      </Fragment>
    );
  } else if (machine) {
    main = (
      <Fragment>
        {machine.cloud ? <CloudBoxCard m={machine} box={machine.cloud} works={works} providers={providers} onRefresh={onRefresh} onPick={onPick} />
          : <Fragment>
            <MachineCard m={machine} host={host} main={machines.find((x: any) => x.this)?.version} />
            {machine.this ? <InviteSection /> : <JoinedSection m={machine} nodes={nodes} onRefresh={onRefresh} onRemoved={() => { choose('this'); setShowMain(false); onRefresh(); }} />}
          </Fragment>}
        <p class="small faint" style="margin:0">Room is an estimate from free memory, CPU load and disk.</p>
      </Fragment>
    );
  } else {
    main = <div class="empty"><b>Reading the machines…</b>An older daemon can't say; update it with lasagna update.</div>;
  }
  return <Split side={side} main={<div class="set-stack">{main}</div>} showMain={showMain} onBack={() => setShowMain(false)} backLabel="Machines" />;
}

function Meter({ label, value, detail }: { label: string; value: number; detail: string }) {
  const v = Math.min(Math.max(value || 0, 0), 1);
  const color = v >= 0.9 ? 'var(--danger)' : v >= 0.75 ? 'var(--warning)' : 'var(--primary)';
  return (
    <div class="meter">
      <div class="small muted" style="font-weight:500">{label}</div>
      <div class="bar" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(v * 100)}>
        <i style={`width:max(4px, ${v * 100}%);background:${color}`} /></div>
      <div class="small faint ell">{detail}</div>
    </div>
  );
}

function MachineCard({ m, host, main }: any) {
  const st = m.stats;
  const mismatch = !m.this && m.version && main && m.version !== main;
  return (
    <div class="set-card" style={m.online ? '' : 'opacity:.7'}>
      <div class="row" style="flex-wrap:nowrap">
        <span class={m.this ? 'muted' : 'c-node'} aria-hidden="true">{m.this ? '▭' : '▣'}</span>
        <b class="ell">{m.name}</b>
        {m.this && <span class="tag" style="margin:0">{host.toLowerCase()}</span>}
        <span class="grow" />
        <span class="small muted nowrap"><span class="dot" style={`background:${m.online ? 'var(--success)' : 'var(--faint)'}`} /> {m.online ? 'Online' : seen(m.last_seen)}</span>
        {m.version && <span class={'mono ' + (mismatch ? 'c-warning' : 'faint')} title={mismatch ? `Runs ${m.version}, this machine runs ${main}` : ''}>{m.version}</span>}
      </div>
      {st ? (
        <Fragment>
          <div class="meters">
            <Meter label="CPU" value={st.load1 / Math.max(st.cores || 1, 1)} detail={`${(st.load1 || 0).toFixed(1)} load · ${st.cores} cores`} />
            <Meter label="Memory" value={st.mem_total > 0 ? st.mem_used / st.mem_total : 0} detail={`${gb(st.mem_used)} of ${gb(st.mem_total)}`} />
            <Meter label="Disk" value={st.disk_total > 0 ? 1 - st.disk_free / st.disk_total : 0} detail={`${gb(st.disk_free)} free`} />
          </div>
          <div class="row small muted">
            <span>▦ {st.works || 0} works · {st.working || 0} working · {st.waiting || 0} waiting</span>
            {st.battery && <span>{st.battery.on_battery ? '▯' : '⚡'} {st.battery.percent}%{st.battery.on_battery ? ' on battery' : ''}</span>}
          </div>
          <div class="row" style="font-size:13px">
            <span class="dot" style={`background:${roomColor(st)};width:8px;height:8px`} />
            <span style="font-weight:500">{roomText(st)}</span>
            {st.room_reason && <span class="small muted">{st.room_reason}</span>}
          </div>
        </Fragment>
      ) : (
        <div class="small muted">{m.online ? "This machine runs an older Lasagna that can't say how busy it is." : 'Offline: its stats come back when it reconnects.'}</div>
      )}
    </div>
  );
}

// For this machine: how to join another machine to it.
function InviteSection() {
  const [invite, setInvite] = useState<any>(null);
  const make = () => api('/nodes/invite', { method: 'POST', body: {} }).then(setInvite).catch(fail);
  return (
    <div class="set-card">
      <b style="font-size:13px">Invite a machine</b>
      <div class="small muted">Install Lasagna on another Mac and run setup there, then run the command this gives you on it. It works once, for 10 minutes.</div>
      {invite ? (
        <Fragment>
          <div class="row" style="flex-wrap:nowrap"><code class="mono grow" style="overflow-wrap:anywhere;user-select:all">{invite.command}</code>
            <button class="btn" onClick={() => copyText(invite.command)}>Copy</button></div>
          {invite.warning && <div class="small c-warning">{invite.warning}</div>}
        </Fragment>
      ) : <button class="btn" style="align-self:flex-start" onClick={make}>Invite a machine</button>}
    </div>
  );
}

// For a joined machine: its login warnings, and Remove.
function JoinedSection({ m, nodes, onRemoved, onRefresh }: any) {
  const node = nodes.find((n: any) => n.name === m.name);
  const [asking, setAsking] = useState(false);
  if (!node) return null;
  const remove = () => api('/nodes/' + enc(node.id), { method: 'DELETE' }).then(onRemoved).catch(fail);
  return (
    <div class="set-stack">
      <NodeUpdateSection node={node} onRefresh={onRefresh} />
      {(node.logins || []).length > 0 && <Fragment>
        <div class="small c-warning">⚠ {node.logins.join(', ')}</div>
        <div class="small muted">Its agents use its own logins. Type /login in one of its works, or sign in on that Mac.</div>
      </Fragment>}
      {node.warning && <div class="small c-warning">{node.warning}</div>}
      {asking ? (
        <div class="confirm">
          <b>Remove {node.name}?</b>
          <span class="small muted">Its works leave this Mac's list, and it can no longer connect until it joins again.</span>
          <div class="row"><button class="btn" onClick={() => setAsking(false)}>Cancel</button><button class="btn danger" onClick={remove}>Remove</button></div>
        </div>
      ) : <button class="btn danger" style="align-self:flex-start" onClick={() => setAsking(true)}>Remove…</button>}
    </div>
  );
}

// Joined machines that are behind and can be updated from here.
const updating = (n: any) => ['updating', 'restarting'].includes(n.update?.state);
const updatable = (nodes: any[]) => nodes.filter((n: any) => n.connected && n.behind && (n.features || []).includes('update') && !updating(n));

// A joined machine's update: Update when it's behind (it runs its own
// lasagna update and reconnects on the new version), what the last one
// did, or, for a machine too old to be asked, where to update it.
function NodeUpdateSection({ node, onRefresh }: any) {
  const [asking, setAsking] = useState(false);
  const u = node.update;
  const can = (node.features || []).includes('update');
  const update = async () => {
    setAsking(true);
    try { await api('/nodes/' + enc(node.id) + '/update', { method: 'POST' }); onRefresh(); } catch (e) { fail(e); }
    setAsking(false);
  };
  let state = null;
  if (u?.state === 'updating') state = <div class="busybar"><span class="spin" /> <span style="color:var(--text2)">Updating {node.name}…</span></div>;
  else if (u?.state === 'restarting') state = <div class="busybar"><span class="spin" /> <span style="color:var(--text2)">Restarting on the new version, waiting for it to reconnect…</span></div>;
  else if (u?.state === 'updated') state = <Fragment>
    <div class="small c-success">{u.to && u.to !== u.from ? `Updated to ${u.to}.` : `Already up to date (${u.to || node.version}).`}</div>
    {u.note && <pre class="logbox">{u.note}</pre>}
  </Fragment>;
  else if (u?.state === 'failed' || u?.state === 'unsupported') state = <div class="small c-danger" style="overflow-wrap:anywhere">{u.error || 'The update failed.'}</div>;
  const show = node.behind || u;
  if (!show) return null;
  return (
    <div class="set-card">
      <div class="row" style="flex-wrap:nowrap">
        <b class="grow" style="font-size:13px">{node.behind ? 'A newer Lasagna is available' : 'Update'}</b>
        {node.behind && can && node.connected && <button class="btn" disabled={asking || updating(node)} onClick={update}>Update</button>}
      </div>
      {node.behind && !can && <div class="small muted">{node.connected ? 'It runs an older Lasagna that can\'t be updated from here: update it on that machine with lasagna update.' : 'It\'s offline: update it on that machine with lasagna update.'}</div>}
      {node.behind && can && !u && <div class="small muted">It runs {node.version}. Update runs lasagna update there, which restarts its daemon; its agents keep running.</div>}
      {state}
    </div>
  );
}

// Machines > Build boxes > Commands that run on the box:
// Lasagna's own heavy commands, each with a switch, the ones added, and
// the Mac-only ones for context. Each change is saved at once, and the
// next command a work runs follows it.
function BoxCommandsSection() {
  const [cmds, setCmds] = useState<any>(null);
  const [adding, setAdding] = useState('');
  const [error, setError] = useState('');
  useEffect(() => { api('/build-box/commands').then(setCmds).catch((e: any) => setError(e.message || String(e))); }, []);
  const save = async (off: string[], extra: string[]) => {
    setError('');
    try { setCmds(await api('/build-box/commands', { method: 'POST', body: { off, extra } })); } catch (e: any) { setError(e.message || String(e)); }
  };
  if (!cmds) return error ? <div class="small c-danger">{error}</div> : <span class="spin" />;
  const off = cmds.defaults.filter((d: any) => !d.on).map((d: any) => d.name);
  const extra: string[] = cmds.extra || [];
  const toggle = (name: string, on: boolean) => save(on ? off.filter((x: string) => x !== name) : [...off, name], extra);
  const add = (e: any) => {
    e.preventDefault();
    const name = adding.trim();
    if (!name) return;
    setAdding('');
    if (cmds.defaults.some((d: any) => d.name === name)) save(off.filter((x: string) => x !== name), extra);
    else save(off, [...extra, name]);
  };
  const changed = off.length > 0 || extra.length > 0;
  return (
    <Fragment>
      <p class="muted" style="margin:0;font-size:13px">A work that builds on a box sends these commands there. A line that also needs this Mac stays here whole. Changes apply to the next command.</p>
      <div class="set-card">
        <div class="row" style="flex-wrap:nowrap"><b class="grow" style="font-size:13px">Lasagna's list</b>
          <button class="btn quiet" disabled={!changed} onClick={() => save([], [])}>Reset to defaults</button></div>
        {cmds.defaults.map((d: any) => (
          <div key={d.name} class="row" style="flex-wrap:nowrap">
            <span class="mono">{d.name}</span>
            <span class="small faint ell grow">{(d.subcommands || []).length ? (d.subcommands || []).join(', ') : 'every use'}</span>
            <Switch on={d.on} label={'Run ' + d.name + ' on the box'} onChange={(on) => toggle(d.name, on)} />
          </div>
        ))}
      </div>
      <div class="set-card">
        <b style="font-size:13px">Added</b>
        {extra.length === 0 && <div class="small muted">None yet. Every use of a command you add runs on the box.</div>}
        {extra.map((n) => (
          <div key={n} class="row" style="flex-wrap:nowrap">
            <span class="mono grow">{n}</span>
            <button class="btn quiet" aria-label={'Remove ' + n} onClick={() => save(off, extra.filter((x) => x !== n))}>Remove</button>
          </div>
        ))}
        <form class="row" style="flex-wrap:nowrap" onSubmit={add}>
          <input class="field" value={adding} placeholder="Add command (e.g. just)" aria-label="Add command" onInput={(e: any) => setAdding(e.target.value)} />
          <button class="btn" type="submit" disabled={!adding.trim()}>Add</button>
        </form>
      </div>
      <div class="set-card">
        <b style="font-size:13px">Always on this Mac</b>
        <div class="small muted">These need this Mac's logins, apps or files, so a line using one stays here. docker and docker compose go to a box set up with Docker.</div>
        <div class="row">{(cmds.mac_only || []).map((n: string) => <span key={n} class="tag mono" style="margin:0">{n}</span>)}</div>
      </div>
      {error && <div class="small c-danger">{error}</div>}
    </Fragment>
  );
}

// "web" from "lasagna-w-cac8-web".
const syncRepo = (s: string) => { const p = s.split('-'); return p.length >= 4 ? p.slice(3).join('-') : s; };
function syncState(hh: any) {
  if (hh.error) return hh.error;
  if (hh.paused) return 'Paused';
  const c = hh.conflicts || 0;
  return hh.status + (c > 0 ? ` · ${c} conflict${c === 1 ? '' : 's'} (this Mac's copy kept)` : '');
}
const syncColor = (hh: any) => (hh.error ? 'var(--danger)' : hh.paused ? 'var(--faint)' : (hh.conflicts || 0) > 0 ? 'var(--warning)' : 'var(--success)');

// A build box's works, each sync session's health, and its forwarded ports.
function BoxSyncSection({ sync, works, onPick }: any) {
  return (
    <Fragment>
      {(sync.works || []).length > 0 && <div class="set-sub">
        <div class="set-sh">Works building here{(sync.busy || 0) > 0 ? ` · ${sync.busy} running` : ''}</div>
        {sync.works.map((id: string) => {
          const w = works.find((x: any) => x.id === id);
          const r = w ? ((w.repos || [])[0]?.name) : '';
          return <button key={id} class="linkrow" onClick={() => onPick(id)}>{r && <Badge name={r} />}<span class="ell">{w?.summary || id}</span></button>;
        })}
      </div>}
      {(sync.health || []).length > 0 && <div class="set-sub">
        <div class="set-sh">Sync</div>
        {sync.health.map((hh: any) => <div key={hh.name} class="row small" style="flex-wrap:nowrap"><span class="dot" style={`background:${syncColor(hh)}`} />
          <span style="color:var(--text2)">{syncRepo(hh.name)}</span><span class="muted ell">{syncState(hh)}</span></div>)}
      </div>}
      {(sync.ports || []).length > 0 && <div class="set-sub">
        <div class="set-sh">Forwarded ports</div>
        <div class="row">{sync.ports.map((p: any) => <a key={p.remote} class="tag mono" style="margin:0;color:var(--primary)" href={`http://localhost:${p.local}`} target="_blank" rel="noopener" title={`Port ${p.remote} on the box`}>localhost:{p.local}</a>)}</div>
      </div>}
    </Fragment>
  );
}

// destroyWorks is what the Destroy confirmation says about the works
// building on a box: they move back to this Mac.
const destroyWorks = (n: number) => n === 1 ? " 1 work builds here; it'll move back to this Mac." :
  n > 1 ? ` ${n} works build here; they'll move back to this Mac.` : '';

// A build box: provider, size, both prices, what it was made for, what it's
// doing (a spinner while anything is under way), what it installed, and
// Start, Stop, Re-run setup and Destroy.
function CloudBoxCard({ m, box, works, providers, onRefresh, onPick }: any) {
  const [confirm, setConfirm] = useState(false);
  const [resizing, setResizing] = useState(false);
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState('');
  const now = useNow(!!BoxStatus.busy(box));
  const busy = BoxStatus.busy(box);
  const prov = box.provider ? box.provider[0].toUpperCase() + box.provider.slice(1) : '';
  // The daemon answers at once and keeps the action pending until the
  // provider settles; the refresh shows it.
  const act = async (action: string) => {
    setAsking(true); setError(''); setConfirm(false);
    const path = `/machines/cloud/${enc(box.provider)}/${enc(box.id)}`;
    try {
      await api(action === 'delete' ? path : path + '/' + action, { method: action === 'delete' ? 'DELETE' : 'POST' });
      onRefresh();
    } catch (e: any) { setError(e.message || String(e)); }
    setAsking(false);
  };
  const can = !asking && !busy;
  const running = (box.sync?.busy || 0) > 0;
  return (
    <div class="set-card">
      <div class="row" style="flex-wrap:nowrap">
        <span class="c-primary" aria-hidden="true">▤</span><b class="ell" style="font-size:15px">{m.name}</b>
        <span class="tag" style="margin:0">Build box · {prov}</span>
        <span class="grow" />
        <span class="small nowrap" style="color:var(--text2)">{busy ? <span class="spin" /> : <Dot kind={BoxStatus.dot(box)} size={7} />} {BoxStatus.short(box)}</span>
      </div>
      {(box.repos || []).length > 0 && <div class="row small" style="color:var(--text2)"><span class="muted">For</span>
        {box.repos.map((r: string) => <span key={r} class="row" style="gap:5px"><Badge name={r} />{r}</span>)}</div>}
      <div class="small muted" style="display:flex;flex-direction:column;gap:4px">
        <span>▦ {Cloud.size(box)}</span>
        <span>$ {Cloud.both(box)}</span>
        <span class="faint">{[Cloud.soFar(box.cost_so_far), box.auto_stop_minutes ? `Stops itself after ${box.auto_stop_minutes < 60 ? box.auto_stop_minutes + ' min' : box.auto_stop_minutes / 60 + ' h'} idle` : ''].filter(Boolean).join('   ')}</span>
      </div>
      {box.sync && <BoxSyncSection sync={box.sync} works={works} onPick={onPick} />}
      {busy && <div class="busybar"><span class="spin" /> <span style="color:var(--text2)">{busy}</span>{BoxStatus.slow(box, now) && <span class="small muted">still working…</span>}</div>}
      {box.phase === 'setup not confirmed' && !busy && <div class="small c-warning">Lasagna can't confirm this box's tools were installed. Re-run setup to install and check them.</div>}
      {(box.phase === 'failed' || box.state === 'failed') && !busy && <Fragment>
        <div class="small c-danger">{box.error || "It didn't come up."}</div>
        {box.log_tail && <pre class="logbox">{box.log_tail}</pre>}
      </Fragment>}
      {box.phase === 'ready' && box.versions && !busy && <Fragment><div class="set-sh">Installed</div><pre class="logbox">{box.versions}</pre></Fragment>}
      {box.action_error && !busy && <div class="small c-danger">{box.action_error}</div>}
      {box.resize?.state === 'failed' && !busy && <div class="small c-danger" style="overflow-wrap:anywhere">Resizing to {box.resize.vcpu} vCPU · {box.resize.memory_gib} GiB failed: {box.resize.error}</div>}
      {resizing ? <ResizePanel m={m} box={box} p={(providers || []).find((x: any) => x.name === box.provider)}
        done={(ok: boolean) => { setResizing(false); if (ok) onRefresh(); }} /> : confirm ? (
        <div class="confirm">
          <b>Destroy {m.name}?</b>
          <span class="small muted">The box and everything on its disk are deleted at {prov}. Your repos on this Mac aren't touched.{destroyWorks((box.sync?.works || []).length)}</span>
          <div class="row"><button class="btn" onClick={() => setConfirm(false)}>Cancel</button><button class="btn danger" onClick={() => act('delete')}>Destroy</button></div>
        </div>
      ) : (
        <div class="row">
          {box.state === 'stopped' && <button class="btn" disabled={!can} onClick={() => act('start')}>Start</button>}
          {box.state === 'running' && <button class="btn" disabled={!can || running} title={running ? 'A command is running on it; stop it once that finishes' : ''} onClick={() => act('stop')}>Stop</button>}
          {box.state === 'running' && ['ready', 'failed', 'setup not confirmed'].includes(box.phase || '') && <button class="btn" disabled={!can} onClick={() => act('setup')}>Re-run setup</button>}
          {['running', 'stopped'].includes(box.state) && <button class="btn" disabled={!can || running} title={running ? 'A command is running on it; resize it once that finishes' : 'Replace it with a box of another size'} onClick={() => setResizing(true)}>Resize…</button>}
          <button class="btn danger" disabled={!can} onClick={() => setConfirm(true)}>Destroy…</button>
          {asking && <span class="spin" />}
        </div>
      )}
      {error && <div class="small c-danger">{error}</div>}
    </div>
  );
}

// Setting up a provider: a link to get a key, a field to paste it, Save
// (the daemon checks it before keeping it), and once connected, Replace key
// and Remove.
function ProviderSetup({ provider: p, reload }: any) {
  const [key, setKey] = useState('');
  const [replacing, setReplacing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const save = async (e?: Event) => {
    e?.preventDefault();
    const k = key.trim();
    if (!k || busy) return;
    setBusy(true); setError('');
    try { await api('/providers/' + enc(p.name), { method: 'POST', body: { key: k } }); setKey(''); setReplacing(false); await reload(); }
    catch (err: any) { setError(err.message || String(err)); }
    setBusy(false);
  };
  const remove = async () => {
    try { await api('/providers/' + enc(p.name), { method: 'DELETE' }); await reload(); } catch (err: any) { setError(err.message || String(err)); }
  };
  return (
    <div class="set-card">
      <div class="row"><Dot kind={providerDot(p)} size={8} /><b>{p.title}</b><span class="small muted">{!p.configured ? 'Not set up' : p.ok ? 'Connected' : 'Key not accepted'}</span></div>
      {p.configured && !replacing ? (
        <Fragment>
          {p.account && <div class="small muted">Connected as {p.account}</div>}
          {p.max_vcpu > 0 && <div class="small faint">Largest machine allowed: {p.max_vcpu} vCPU, {p.max_memory_gib || 0} GiB memory</div>}
          {!p.ok && p.error && <div class="small c-danger">{p.error}</div>}
          {p.source === 'env' ? <div class="small muted">Using the key in {p.name.toUpperCase()}_API_KEY. Unset it to use a saved key instead.</div>
            : <div class="row"><button class="btn" onClick={() => setReplacing(true)}>Replace key</button><button class="btn danger" onClick={remove}>Remove</button></div>}
        </Fragment>
      ) : (
        <form class="set-stack" style="gap:8px" onSubmit={save}>
          <div class="small muted">Paste an API key. Lasagna checks it with {p.title}, then keeps it in ~/.lasagna, readable only by you.</div>
          <div class="row" style="flex-wrap:nowrap">
            <input class="field" type="password" autocomplete="off" placeholder="API key" aria-label={p.title + ' API key'} value={key} onInput={(e: any) => setKey(e.target.value)} />
            <button class="btn primary" type="submit" disabled={busy || !key.trim()}>{busy ? 'Checking…' : 'Save'}</button>
            {replacing && <button type="button" class="btn" onClick={() => { setReplacing(false); setKey(''); }}>Cancel</button>}
          </div>
          {p.key_url && <a class="small" href={safeHref(p.key_url)} target="_blank" rel="noopener">Get a key from the {p.title} dashboard</a>}
        </form>
      )}
      {error && <div class="small c-danger">{error}</div>}
    </div>
  );
}

// ---- the New build box wizard ------------------------------------------------

const STEPS = ['Where', 'Repos', 'Needs', 'Size', 'Review'];
const SIZES: [string, number, number][] = [['Small', 2, 4], ['Medium', 4, 8], ['Large', 8, 16]];
const DISK_GIB = 20;
const maxVCPU = (p: any) => Math.max(p?.max_vcpu || 16, 1);
const maxMem = (p: any) => Math.max(p?.max_memory_gib || 64, 1);
const needID = (n: any) => n.kind + '/' + n.name;

function NewBoxWizard({ providers, reloadProviders, done }: any) {
  const [step, setStep] = useState(0);
  const [prov, setProv] = useState<string>('');
  const [repoList, setRepoList] = useState<any[] | null>(null);
  const [repos, setRepos] = useState<string[]>([]);
  const [needs, setNeeds] = useState<any[]>([]);
  const [skipped, setSkipped] = useState<string[]>([]);
  const [scanned, setScanned] = useState<any>(null);
  const [vcpu, setVcpu] = useState(2);
  const [mem, setMem] = useState(4);
  const [name, setName] = useState('');
  const [autoStop, setAutoStop] = useState(60);
  const [scanning, setScanning] = useState(false);
  const [creating, setCreating] = useState(false);
  const [error, setError] = useState('');
  const ready = providers.filter((p: any) => p.configured && p.ok);
  const p = providers.find((x: any) => x.name === prov);
  useEffect(() => { api('/repos').then((r: any) => setRepoList(r || [])).catch(() => setRepoList([])); }, []);
  useEffect(() => { if (!prov && ready.length) setProv(ready[0].name); }, [ready.length]);
  // Reaching Review with no name: suggest one.
  const shuffle = () => api('/machines/name').then((n: any) => n?.name && setName(n.name)).catch(() => {});
  useEffect(() => { if (step === 4 && !name) shuffle(); }, [step]);
  const setSize = (c: number, m: number) => { setVcpu(Math.min(Math.max(c, 1), maxVCPU(p))); setMem(Math.min(Math.max(m, 1), maxMem(p))); };
  const canGo = [!!(p && p.configured && p.ok), repos.length > 0, true, vcpu >= 1 && mem >= 1, true][step];
  const picked = needs.filter((n) => !skipped.includes(needID(n)));
  const price = Cloud.price(p, vcpu, mem);

  const next = async () => {
    setError('');
    if (step === 1) {
      setScanning(true);
      try {
        const scan = await api('/machines/scan?repos=' + enc([...repos].sort().join(',')));
        setScanned(scan); setNeeds(scan.needs || []); setSkipped([]); setSize(scan.vcpu, scan.memory_gib); setStep(2);
      } catch (e: any) { setError(e.message || String(e)); }
      setScanning(false);
      return;
    }
    setStep(step + 1);
  };
  const create = async () => {
    setCreating(true); setError('');
    try {
      const box = await api('/machines/new', { method: 'POST', body: {
        provider: prov, name: name.trim(), repos: [...repos].sort(), needs: picked, vcpu, memory_gib: mem, auto_stop_minutes: autoStop,
      } });
      done(box);
    } catch (e: any) { setError(e.message || String(e)); }
    setCreating(false);
  };
  const reviewRow = (k: string, v: string) => <div class="rv"><span class="muted">{k}</span><span>{v || 'None'}</span></div>;

  return (
    <div class="wizard">
      <div class="row" style="flex-wrap:nowrap">
        <h3 style="margin:0;font-size:17px">New build box</h3><span class="grow" />
        <span class="steps" aria-label={`Step ${step + 1} of ${STEPS.length}: ${STEPS[step]}`}>
          {STEPS.map((s, i) => <span key={s} class={i === step ? 'on' : ''}><i style={`background:${i <= step ? 'var(--primary)' : 'var(--raised)'}`} /><span class="step-t">{s}</span></span>)}
        </span>
      </div>
      <div class="wz-body">
        {step === 0 && <Fragment>
          <div class="wz-q">Where should it run?</div>
          {ready.length === 0 ? <Fragment>
            <div class="small muted">Set up a provider first. Your key stays on the daemon's machine.</div>
            {providers.map((x: any) => <ProviderSetup key={x.name} provider={x} reload={reloadProviders} />)}
          </Fragment> : <Fragment>
            <div class="chips">{ready.map((x: any) => <button key={x.name} type="button" class={prov === x.name ? 'on' : ''} onClick={() => setProv(x.name)}>☁ {x.title}</button>)}</div>
            {p?.account && <div class="small faint">Using {p.title} as {p.account}.</div>}
          </Fragment>}
        </Fragment>}
        {step === 1 && <Fragment>
          <div class="wz-q">Which repos will you build there?</div>
          {repoList === null ? <span class="spin" /> : repoList.length === 0
            ? <div class="small muted">No repos yet. Lasagna learns each repo the first time a work edits in it.</div>
            : <div class="checks">{repoList.map((r: any) => (
              <label key={r.name} class="check-row"><input type="checkbox" checked={repos.includes(r.name)}
                onChange={(e: any) => setRepos(e.target.checked ? [...repos, r.name] : repos.filter((x) => x !== r.name))} /><Badge name={r.name} />{r.name}</label>
            ))}</div>}
        </Fragment>}
        {step === 2 && <Fragment>
          <div class="wz-q">It will install these at first boot</div>
          <div class="small muted">Read from the repos' version files, package.json, Gradle, compose files and Dockerfiles. Untick what you don't want.</div>
          <div class="checks">
            {needs.map((n) => (
              <label key={needID(n)} class="check-row"><input type="checkbox" checked={!skipped.includes(needID(n))}
                onChange={(e: any) => setSkipped(e.target.checked ? skipped.filter((x) => x !== needID(n)) : [...skipped, needID(n)])} />
                <span class="faint" aria-hidden="true">{n.kind === 'service' ? '▤' : n.kind === 'docker' ? '▣' : '⚒'}</span>
                <span>{n.kind === 'docker' ? 'Docker (for compose, Testcontainers and image builds)' : n.name + (n.version ? ' ' + n.version : '')}</span>
                <span class="faint ell small">{(n.from || []).join(', ')}</span></label>
            ))}
            {needs.length === 0 && <div class="small muted">Nothing to install beyond the base image.</div>}
          </div>
        </Fragment>}
        {step === 3 && <Fragment>
          <div class="wz-q">How big?</div>
          {scanned?.why && <div class="small muted">Suggested from the repos: {scanned.why}.</div>}
          <div class="chips">{SIZES.map(([t, c, m]) => <button key={t} type="button" class={vcpu === c && mem === m ? 'on' : ''} onClick={() => setSize(c, m)}>{t} · {c} vCPU / {m} GiB</button>)}</div>
          <div class="set-card">
            <SizeRow label="CPU" unit="vCPU" value={vcpu} max={maxVCPU(p)} set={(v: number) => setSize(v, mem)} />
            <SizeRow label="Memory" unit="GiB" value={mem} max={maxMem(p)} set={(v: number) => setSize(vcpu, v)} />
          </div>
          <div class="row" style="align-items:flex-start;flex-wrap:nowrap">
            <div class="grow"><div style="font-weight:600">About {Cloud.hourly(price)} while it runs</div>
              <div class="small muted">and {Cloud.whileStopped(p, DISK_GIB)}</div></div>
            <span class="small faint nowrap">Disk: {DISK_GIB} GiB</span>
          </div>
        </Fragment>}
        {step === 4 && <Fragment>
          <label class="lbl" for="wz-name">Name</label>
          <div class="row" style="flex-wrap:nowrap">
            <input id="wz-name" class="field" value={name} placeholder="crispy-rigatoni" onInput={(e: any) => setName(e.target.value)} />
            <button type="button" class="icon" style="width:38px;height:38px;border:1px solid var(--input)" title="Another name" aria-label="Another name" onClick={shuffle}>⚄</button>
          </div>
          <div class="small muted">For {[...repos].sort().join(', ')}</div>
          <div class="set-card">
            {reviewRow('Where', p?.title || '')}
            {reviewRow('Installs', picked.map((n) => n.name + (n.version ? ' ' + n.version : '')).join(', '))}
            {reviewRow('Size', `${vcpu} vCPU · ${mem} GiB memory · ${DISK_GIB} GiB disk`)}
            {reviewRow('Cost', `about ${Cloud.hourly(price)} while it runs, ${Cloud.whileStopped(p, DISK_GIB)}`)}
            <div class="rv"><label class="muted" for="wz-stop">Stops itself after</label>
              <select id="wz-stop" class="field" style="width:auto;padding:5px 8px" value={String(autoStop)} onChange={(e: any) => setAutoStop(+e.target.value)}>
                {[[15, '15 minutes idle'], [30, '30 minutes idle'], [60, '1 hour idle'], [120, '2 hours idle'], [240, '4 hours idle']].map(([v, l]) => <option key={v} value={String(v)}>{l}</option>)}
              </select></div>
          </div>
          <div class="small faint">No agent and no secrets go to the machine. Its tools install at first boot, which takes a few minutes.</div>
        </Fragment>}
      </div>
      {error && <div class="small c-danger" style="overflow-wrap:anywhere">{error}</div>}
      <div class="row" style="flex-wrap:nowrap">
        <button class="btn quiet" onClick={() => done(null)}>Cancel</button>
        <span class="grow" />
        {step > 0 && <button class="btn" onClick={() => { setError(''); setStep(step - 1); }}>Back</button>}
        {step === 4 ? <button class="btn primary" disabled={creating || !canGo} onClick={create}>{creating ? 'Creating…' : 'Create build box'}</button>
          : <button class="btn primary" disabled={scanning || !canGo} onClick={next}>{scanning ? 'Scanning…' : 'Continue'}</button>}
      </div>
    </div>
  );
}

// Resize: providers can't change a box's size, so a new box of the new size
// takes this one's place: same repos, tools, Docker and auto-stop, then its
// works move over and this one is deleted.
function ResizePanel({ m, box, p, done }: any) {
  const [vcpu, setVcpu] = useState(box.vcpu || 2);
  const [mem, setMem] = useState(box.memory_gib || 4);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const setSize = (c: number, g: number) => { setVcpu(Math.min(Math.max(c, 1), maxVCPU(p))); setMem(Math.min(Math.max(g, 1), maxMem(p))); };
  const price = p ? Cloud.price(p, vcpu, mem) : 0;
  const same = vcpu === box.vcpu && mem === box.memory_gib;
  const go = async () => {
    setBusy(true); setError('');
    try {
      await api(`/machines/cloud/${enc(box.provider)}/${enc(box.id)}/resize`, { method: 'POST', body: { vcpu, memory_gib: mem } });
      done(true);
    } catch (e: any) { setError(e.message || String(e)); }
    setBusy(false);
  };
  const n = (box.sync?.works || []).length;
  return (
    <div class="confirm">
      <b>Resize {m.name}</b>
      <span class="small muted">{box.provider ? box.provider[0].toUpperCase() + box.provider.slice(1) : 'The provider'} can't resize a box, so a new one of this size replaces it: same repos, tools, Docker and auto-stop, under a new name. Once it's set up, {n === 1 ? 'the work building here moves' : n > 1 ? `the ${n} works building here move` : 'any works building here move'} to it and this box is deleted. If anything fails, this box and its works stay as they are.</span>
      <div class="chips">{SIZES.map(([t, c, g]) => <button key={t} type="button" class={vcpu === c && mem === g ? 'on' : ''} onClick={() => setSize(c, g)}>{t} · {c} vCPU / {g} GiB</button>)}</div>
      <SizeRow label="CPU" unit="vCPU" value={vcpu} max={maxVCPU(p)} set={(v: number) => setSize(v, mem)} />
      <SizeRow label="Memory" unit="GiB" value={mem} max={maxMem(p)} set={(v: number) => setSize(vcpu, v)} />
      {p && <div class="small"><span style="font-weight:600">About {Cloud.hourly(price)} while it runs</span> <span class="muted">(now {Cloud.hourly(box.price_per_hour)})</span></div>}
      {error && <div class="small c-danger" style="overflow-wrap:anywhere">{error}</div>}
      <div class="row"><button class="btn" onClick={() => done(false)}>Cancel</button>
        <button class="btn primary" disabled={busy || same} onClick={go}>{busy ? 'Starting…' : 'Resize'}</button></div>
    </div>
  );
}

// A labelled slider with − and + and the value, for CPU or memory.
function SizeRow({ label, unit, value, max, set }: any) {
  return (
    <div class="sizerow">
      <span style="font-weight:500;width:64px">{label}</span>
      <input type="range" min={1} max={Math.max(max, 2)} step={1} value={value} aria-label={label} onInput={(e: any) => set(+e.target.value)} class="grow" />
      <button type="button" class="icon" aria-label={'Less ' + label} disabled={value <= 1} onClick={() => set(value - 1)}>−</button>
      <button type="button" class="icon" aria-label={'More ' + label} disabled={value >= max} onClick={() => set(value + 1)}>+</button>
      <span class="nowrap" style="font-weight:600;width:72px;text-align:right">{value} {unit}</span>
    </div>
  );
}

// ---- Models ------------------------------------------------------------------

// What it takes to set up each CLI helpers use, as their docs give it.
const GUIDES: Record<string, { what: string; steps: [string, string][]; docs: string }> = {
  brigade: { what: 'Runs a task on another model in its own CLI and hands back the reply.', steps: [['Install', 'mise use -g github:sddamico/brigade@latest']], docs: 'https://github.com/sddamico/brigade' },
  codex: { what: "OpenAI's CLI, for sol, astra and terra.", steps: [['Install', 'brew install --cask codex'], ['Sign in', 'codex login']], docs: 'https://github.com/openai/codex' },
  agy: { what: "Google's Antigravity CLI, for neon, hydrogen and carbon.", steps: [['Install', 'brew install --cask antigravity-cli'], ['Sign in', 'agy login']], docs: 'https://antigravity.google/product/antigravity-cli' },
};
const Helper = {
  // The steps still to do: installing while it isn't (or brigade is too
  // old), signing in once it is.
  todo(t: any): [string, string][] {
    const g = GUIDES[t.name];
    if (!g) return [];
    if (!t.installed || t.outdated) return g.steps.filter(([l]) => l === 'Install');
    return g.steps.filter(([l]) => l !== 'Install');
  },
  state(t: any): string {
    if (!t.installed) return 'Not installed';
    if (t.outdated) return `Version ${t.version || '?'} is too old: update it`;
    if (t.name === 'brigade') return t.version ? `Installed, ${t.version}` : 'Installed';
    if (t.logged_in === true) return 'Signed in';
    if (t.logged_in === false) return 'Not signed in';
    return 'Installed, sign-in not checked';
  },
  ok: (t: any) => !!t.installed && !t.outdated && (t.name === 'brigade' || t.logged_in === true),
  warn: (t: any) => !t.installed || !!t.outdated || t.logged_in === false,
};
const KNOWN: [string, string, string | null][] = [['claude', 'Claude', null], ['codex', 'Codex (OpenAI)', 'codex'], ['agy', 'Antigravity (Google)', 'agy']];
const allowedName = (n: string, list?: string[]) => !(list || []).length || (list || []).includes(n);
const tool = (hh: any, n: string) => (hh.tools || []).find((t: any) => t.name === n);

// brigade's roster grouped by the harness each model runs in. Claude,
// Codex and Antigravity always show; any other harness groups under its
// own product name.
function groups(hh: any) {
  const out = KNOWN.map(([id, title, t]) => ({ id, title, tool: t, models: [] as any[] }));
  for (const a of hh.roster || []) {
    const key = (a.harness || a.product || 'other').toLowerCase();
    const g = out.find((x) => x.id === key || (x.id === 'agy' && key === 'antigravity'));
    if (g) g.models.push(a); else out.push({ id: key, title: a.product || a.harness || 'Other', tool: null, models: [a] });
  }
  return out;
}
function groupDot(g: any, hh: any): DotKind {
  if (!g.tool) return 'unknown';
  const t = tool(hh, g.tool);
  if (!t) return 'unknown';
  return Helper.ok(t) ? 'ok' : Helper.warn(t) ? 'warn' : 'unknown';
}
const brigadeDot = (hh: any): DotKind => { const t = tool(hh, 'brigade'); return !t ? 'unknown' : Helper.ok(t) ? 'ok' : 'warn'; };
const onCount = (g: any, allowed?: string[]) => (g.models.length ? `${g.models.filter((a: any) => allowedName(a.name, allowed)).length}/${g.models.length} on` : undefined);

const Status = {
  label(a: any) {
    switch (a.status) {
      case 'ready': return a.detail ? `Ready · ${a.detail}` : 'Ready';
      case 'busy': return 'Busy';
      case 'limited': return a.detail ? `Limited · ${a.detail}` : 'Limited';
      case 'not_installed': return 'Not installed';
      case 'not_signed_in': return 'Not signed in';
    }
    if (a.free) return 'Ready';
    const s = a.state;
    if (s === 'free') return 'Free';
    if (s === 'full') return 'Full';
    if (s === 'unset_var') return 'Needs setup';
    return s ? s.replace(/_/g, ' ').replace(/\b\w/g, (c: string) => c.toUpperCase()) : 'Status unavailable';
  },
  color(a: any) {
    const s = a.status || (a.free ? 'ready' : 'limited');
    return s === 'ready' ? 'var(--success)' : ['busy', 'limited', 'not_signed_in'].includes(s) ? 'var(--warning)' : 'var(--faint)';
  },
  cost: (a: any) => (a.cost_per_task > 0 ? '$' + a.cost_per_task.toFixed(2) + '/task' : '–'),
};

// brigade's version, and the newer one when out.
const brigadeHint = (t: any) => (t?.version && t.latest?.newer ? `${t.version} → ${t.latest.version}` : t?.version);

let helperSnapshot: any = null;

function HelperSettings() {
  const [hh, setHh] = useState(() => helperSnapshot);
  const [error, setError] = useState('');
  const [checking, setChecking] = useState(true);
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const [stored, setStored] = useState(ls.get('modelsProvider'));
  const [phase, setPhase] = useState<any>(null);
  const remember = (snapshot: any) => {
    if (!snapshot || typeof snapshot.enabled !== 'boolean') throw new Error('Helper status unavailable.');
    if (snapshot.error && helperSnapshot && tool(snapshot, 'brigade')?.installed) {
      snapshot = { ...snapshot, roster: helperSnapshot.roster };
    }
    helperSnapshot = snapshot;
    setHh(snapshot);
  };
  const request = async (action: () => Promise<void>, check = false) => {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    setChecking(check);
    setError('');
    try { await action(); }
    catch (e) { setError(e instanceof Error ? e.message : String(e)); }
    finally {
      pending.current = false;
      setChecking(false);
      setBusy(false);
    }
  };
  const load = () => request(async () => { remember(await api('/helpers')); }, true);
  // Check again on brigade also looks up its newest release.
  const checkBrigade = () => request(async () => {
    remember(await api('/helpers/brigade/check', { method: 'POST' }));
    setPhase(null);
  }, true);
  const changeBrigade = (operation: 'install' | 'update') => request(async () => {
    // A successful install changes the default provider. Keep the result visible.
    choose('brigade');
    setPhase({ kind: 'running', operation });
    try {
      const r: any = await api('/helpers/brigade/' + operation, { method: 'POST' });
      if (r.helpers) remember(r.helpers);
      setPhase(r.error ? { kind: 'failed', operation, error: r.error, output: r.output, command: r.command }
        : r.ran ? { kind: 'done', operation, version: r.version } : null);
    } catch (e: any) {
      setPhase({ kind: 'failed', operation, error: e.message || String(e), command: operation === 'update' ? tool(hh, 'brigade')?.latest?.command : '' });
    }
  });
  useEffect(() => { load(); }, []);
  const save = (enabled: boolean, allowed: string[]) => request(async () => {
    remember(await api('/helpers', { method: 'POST', body: { enabled, allowed } }));
  });
  const gs = groups(hh || {});
  const brigade = hh && tool(hh, 'brigade');
  // The remembered provider while listed, else brigade when it needs
  // attention, else the first with a problem, else Claude.
  const chosen = stored === 'brigade' || gs.some((g) => g.id === stored) ? stored
    : hh && brigadeDot(hh) !== 'warn' ? gs.find((g) => groupDot(g, hh) === 'warn')?.id || 'claude' : 'brigade';
  const choose = (id: string) => { setStored(id); ls.set('modelsProvider', id); };
  // The allowed list after one helper is switched; all on is empty.
  const toggle = (name: string, on: boolean) => {
    const set = new Set<string>((hh.allowed || []).length ? hh.allowed : (hh.roster || []).map((a: any) => a.name));
    if (on) set.add(name); else set.delete(name);
    save(hh.enabled, set.size === (hh.roster || []).length ? [] : [...set].sort());
  };
  const g = gs.find((x) => x.id === chosen);
  const main = !hh ? (chosen === 'brigade' && checking && <div>
    <b style="font-size:17px">Brigade</b>
    <div class="small muted">{GUIDES.brigade.what}</div>
  </div>) : chosen === 'brigade' ? <BrigadeDetail t={brigade} check={checkBrigade} change={changeBrigade} phase={phase} busy={busy || checking} />
    : g ? <ProviderDetail g={g} hh={hh} enabled={hh.enabled && brigade?.installed && !busy && !checking && !hh.error}
      check={load} busy={busy || checking} toggle={toggle} /> : null;
  return (
    <section class="set-stack helper-settings" aria-labelledby="helper-settings-title">
      <div class="set-sh" id="helper-settings-title">Helper models</div>
      <div class="helpers-t">
        <div class="grow">
          <div style="font-weight:500">Let Claude hand tasks to other models</div>
          <div class="small muted">For Claude works. Enabled models can review or research tasks. New Work can override the setting for each work.</div>
        </div>
        {hh && <Switch on={hh.enabled} disabled={busy || checking || !brigade?.installed} label="Let Claude hand tasks to other models" onChange={(on) => save(on, hh.allowed || [])} />}
      </div>
      {checking && <div class="small muted" role="status">Checking…{hh ? ' Showing the last check.' : ''}</div>}
      {!checking && error && <div class="row"><span class="small c-danger" role="status">{error}{hh ? ' Showing the last check.' : ''}</span>
        <button class="btn" disabled={busy} onClick={load}>Try again</button></div>}
      {!checking && hh?.error && <div class="small c-danger" role="status">{hh.error}{hh.roster?.length ? ' Showing the last model list.' : ''}</div>}
      <div class="set-sub">
        <label for="helper-provider" class="lbl">Model provider or engine</label>
        <select id="helper-provider" class="field" value={chosen} onChange={(e: any) => choose(e.currentTarget.value)}>
          <optgroup label="Providers">
            {gs.map((x) => { const count = onCount(x, hh?.allowed); return <option key={x.id} value={x.id}>{x.title}{count ? ` · ${count}` : ''}</option>; })}
          </optgroup>
          <optgroup label="Engine"><option value="brigade">brigade {brigadeHint(brigade) || ''}</option></optgroup>
        </select>
      </div>
      {main}
    </section>
  );
}

// The setup still to do for one CLI: the commands left, with Copy, its
// docs and a re-check.
function SetupBox({ t, check, busy }: any) {
  if (Helper.ok(t)) return null;
  const g = GUIDES[t.name];
  return (
    <div class="set-card" style="gap:8px">
      {Helper.todo(t).map(([label, cmd]) => (
        <div key={cmd} class="row" style="flex-wrap:nowrap">
          <span class="small muted" style="width:48px;flex:none">{label}</span>
          <code class="mono grow ell" style="user-select:all">{cmd}</code>
          <button class="btn" style="height:26px;padding:0 10px" onClick={() => copyText(cmd)}>Copy</button>
        </div>
      ))}
      <div class="row">{g && <a class="small" href={safeHref(g.docs)} target="_blank" rel="noopener">Its docs</a>}<span class="grow" />
        <button class="btn" style="height:26px;padding:0 10px" disabled={busy} onClick={check}>Check again</button></div>
    </div>
  );
}

function ProviderDetail({ g, hh, enabled, check, busy, toggle }: any) {
  const t = g.tool ? tool(hh, g.tool) : null;
  const brigade = tool(hh, 'brigade');
  const guide = t ? GUIDES[t.name] : null;
  const status = t ? Helper.state(t) : g.models.length ? 'Through brigade' : 'Status unavailable';
  const subtitle = t && guide ? [guide.what, t.version ? `${t.title} ${t.version}` : ''].filter(Boolean).join(' · ')
    : g.id === 'claude' ? 'Claude Code, which Lasagna already uses. Nothing to install.' : 'Offered by brigade from your own roster.';
  return (
    <Fragment>
      <div>
        <div class="row" style="flex-wrap:nowrap"><b style="font-size:17px">{g.title}</b><span class="grow" /><Dot kind={groupDot(g, hh)} size={7} /><span class="small muted">{status}</span></div>
        <div class="small muted">{subtitle}</div>
      </div>
      {t && <SetupBox t={t} check={check} busy={busy} />}
      {brigade?.installed === false ? <div class="muted">Choose brigade under Engine for installation instructions.</div>
        : !g.models.length ? <div class="muted">{hh.error || !brigade ? 'Model list unavailable.' : 'brigade offers no models here yet.'}</div>
          : <Fragment>
            <div class="roster">
              {g.models.map((a: any) => (
                <div key={a.name} class="ros-row">
                  <Switch on={allowedName(a.name, hh.allowed)} disabled={!enabled} label={'Use ' + a.name} onChange={(on) => toggle(a.name, on)} />
                  <div class="ros-name"><b>{a.name}</b><div class="small muted ell">{a.model || ''}</div></div>
                  <div class="ros-for small muted">{a.best_for || a.description || ''}</div>
                  <div class="small muted nowrap" title={a.detail || ''}><span class="dot" style={`background:${Status.color(a)}`} /> {Status.label(a)}</div>
                  <div class="mono muted nowrap">{Status.cost(a)}</div>
                </div>
              ))}
            </div>
            <div class="small muted">Cost is brigade's rough estimate per task.</div>
          </Fragment>}
    </Fragment>
  );
}

// brigade's release notes as lines: list markers dropped, and its own
// "Version x" line left out.
const noteLines = (body: string) => (body || '').split('\n').map((l) => l.trim().replace(/^[-*] /, ''))
  .filter((l) => l && !l.startsWith('Version '));

function BrigadeDetail({ t, check, change, phase, busy }: any) {
  const l = t?.latest;
  const btn = 'height:26px;padding:0 10px';
  const again = <button class="btn" style={btn} onClick={check} disabled={busy}>Check again</button>;
  let box: any = null;
  if (phase?.kind === 'running') {
    box = <div class="row" role="status"><span class="spin" />
      <span>{phase.operation === 'install' ? 'Installing Brigade…' : `Updating brigade${l ? ` to ${l.version}` : ''}…`}</span></div>;
  } else if (phase?.kind === 'done') {
    const result = phase.operation === 'install' ? 'Brigade installed' : 'Brigade updated';
    box = <Fragment><div class="row" style="flex-wrap:nowrap"><b class="grow" role="status">{result}{phase.version ? ` · ${phase.version}` : ''}</b>{again}</div>
      <div class="small muted">The models under Providers are brigade's new roster.</div></Fragment>;
  } else if (phase?.kind === 'failed') {
    box = <Fragment>
      <div class="row" style="flex-wrap:nowrap"><b class="grow">Couldn't {phase.operation} brigade</b>{again}
        <button class="btn" style={btn} disabled={busy} onClick={() => change(phase.operation)}>Try again</button></div>
      <div class="small c-danger" role="status">{phase.error}</div>
      {phase.output && <pre class="mono small muted" style="white-space:pre-wrap;margin:0">{phase.output}</pre>}
      {phase.operation === 'update' && phase.command && <CopyLine cmd={phase.command} />}
    </Fragment>;
  } else if (t && l?.newer) {
    box = <Fragment>
      <div class="row" style="flex-wrap:nowrap"><span class="grow"><b>brigade {l.version} is out</b> <span class="muted">· you have {t.version}</span></span>
        {again}{l.auto && <button class="btn primary" style={btn} disabled={busy} onClick={() => change('update')}>Update</button>}</div>
      {(l.notes || []).length > 0 && <details><summary class="small">What's new</summary>
        {l.notes.map((n: any) => <div key={n.version} class="small" style="margin-top:6px"><b class="muted">{n.version}</b>
          {noteLines(n.body).map((x) => <div key={x}>• {x}</div>)}</div>)}</details>}
      {!l.auto && <Fragment><div class="small muted">Lasagna can't tell how this brigade was installed. To update it, run:</div><CopyLine cmd={l.command} /></Fragment>}
    </Fragment>;
  }
  return (
    <Fragment>
      <div>
        <div class="row" style="flex-wrap:nowrap"><b style="font-size:17px">brigade</b><span class="grow" />
          <Dot kind={!t ? 'unknown' : Helper.ok(t) ? 'ok' : 'warn'} size={7} /><span class="small muted">{t ? Helper.state(t) : 'Status unavailable'}</span></div>
        <div class="small muted">{GUIDES.brigade.what}</div>
      </div>
      {t?.installed === false && phase?.kind !== 'running' && phase?.kind !== 'failed' && <div class="row">
        <button class="btn primary" disabled={busy} onClick={() => change('install')}>Install Brigade</button>
        {again}
        <a class="small" href={GUIDES.brigade.docs} target="_blank" rel="noopener">Documentation</a>
        <span class="small muted">Uses mise if available, otherwise downloads from GitHub.</span>
      </div>}
      {t?.installed && <SetupBox t={t} check={check} busy={busy} />}
      {box ? <div class="set-card" style="gap:8px">{box}</div>
        : t && Helper.ok(t) && <div class="row"><span class={l ? 'faint grow' : 'muted grow'}>{l ? `Up to date (${l.version})` : 'Ready.'}</span>{again}</div>}
      {!t && !box && again}
      <div class="small muted">Cost is brigade's rough estimate per task.</div>
    </Fragment>
  );
}

function CopyLine({ cmd }: any) {
  return (
    <div class="row" style="flex-wrap:nowrap">
      <code class="mono grow" style="user-select:all;word-break:break-all">{cmd}</code>
      <button class="btn" style="height:26px;padding:0 10px" onClick={() => copyText(cmd)}>Copy</button>
    </div>
  );
}

// ---- Connections -------------------------------------------------------------

function ConnectionsSettings({ onLogout }: { onLogout: () => void }) {
  const [web, setWeb] = useState<any>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => { api('/web').then(setWeb).catch((e: any) => setError(e.message || String(e))); }, []);
  const set = async (on: boolean) => {
    setBusy(true);
    try { setWeb(await api('/web', { method: 'POST', body: { enabled: on } })); } catch (e: any) { setError(e.message || String(e)); }
    setBusy(false);
  };
  const url = web ? web.url_network || web.url_local || '' : '';
  return (
    <div class="set-pad set-stack">
      <div class="set-sh">Web and phone</div>
      {web ? (
        <div class="set-card">
          <div class="row" style="flex-wrap:nowrap"><span class="grow">Serve the web UI to other devices</span><Switch on={!!web.enabled} disabled={busy} label="Serve the web UI to other devices" onChange={set} /></div>
          {url && <div class="row" style="flex-wrap:nowrap"><span class="muted" style="flex:none">Link</span><code class="mono grow ell">{url}</code>
            <button class="btn" onClick={() => copyText(url)}>Copy</button></div>}
          {web.url_network && <div class="small muted">Open from your other devices: {web.url_network}. Make sure they can reach this machine.</div>}
          <div class="small muted">Another device signs in with the daemon's token, or with Open on Phone in the Mac app.</div>
          {web.error && <div class="small c-danger">{web.error}</div>}
        </div>
      ) : !error && <span class="spin" />}
      {error && <div class="small c-danger">{error}</div>}
      <div class="set-card">
        <div class="row" style="flex-wrap:nowrap"><span class="grow">This browser is signed in to the daemon.</span><button class="btn" onClick={onLogout}>Sign out</button></div>
      </div>
    </div>
  );
}
