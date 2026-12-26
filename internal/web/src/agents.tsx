import { h, Fragment } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { api, enc, HttpError, useAction } from './common';
import { agentName, agentReady, agentStatus, selectedAgent, type Agent, type Agents } from './agent-selection';

const legacy: Agents = { default: 'claude', agents: [{ id: 'claude', name: 'Claude Code', installed: true, sign_in: 'unknown', chat: true }] };

type Discovery = { node: string; list: Agents | null; error: string; legacy: boolean };

export function useAgents(node: string) {
  const [data, setData] = useState<Discovery | null>(null);
  const [refreshes, setRefreshes] = useState(0);
  useEffect(() => {
    let gone = false;
    api('/agents' + (node ? '?node=' + enc(node) : '')).then((list) => {
      if (!gone) setData({ node, list, error: '', legacy: false });
    }).catch((err) => {
      if (gone) return;
      if (err instanceof HttpError && err.status === 404) setData({ node, list: legacy, error: '', legacy: true });
      else setData({ node, list: null, error: 'Could not check agents on this machine.', legacy: false });
    });
    return () => { gone = true; };
  }, [node, refreshes]);
  const discovery = data?.node === node ? data : null;
  return {
    list: discovery?.list || null, error: discovery?.error || '', legacy: !!discovery?.legacy,
    loading: !discovery,
    refresh: () => { setData(null); setRefreshes((n) => n + 1); },
    update: (list: Agents) => setData({ node, list, error: '', legacy: false }),
  };
}

type AgentPickerProps = {
  discovery: ReturnType<typeof useAgents>;
  value: string;
  onChange: (id: string) => void;
  disabled?: boolean;
  settings?: boolean;
  machine: string;
};

const choiceName = (agent: Agent) => agent.id === 'agy' ? 'Antigravity (Experimental)' : agent.name;
const quickName = (agent: Agent) => agent.id === 'agy' ? 'AGY' : agent.id === 'claude' ? 'Claude' : agent.name;

function AgentHint({ agent, machine }: { agent: Agent; machine: string }) {
  if (!agent.installed) return <span>Check that <code>{agent.id}</code> is installed on {machine} and available to Lasagna, then refresh.</span>;
  if (agent.sign_in === 'signed_out') return <span>Open <code>{agent.id}</code> in a terminal on {machine}, sign in, then refresh.</span>;
  if (agent.chat && agent.sign_in === 'signed_in') return null;
  return <span>{agent.sign_in === 'unknown' && <Fragment>If prompted, sign in from <code>{agent.id}</code> on {machine}. </Fragment>}{!agent.chat && 'This agent opens in its terminal.'}</span>;
}

export function AgentPicker({ discovery, value, onChange, disabled, settings, machine }: AgentPickerProps) {
  const label = settings ? 'Default agent' : 'Lead agent';
  const id = settings ? 'settings-agent' : 'work-agent';
  const agent = selectedAgent(discovery.list, value);
  const installed = settings ? [] : discovery.list?.agents.filter((a) => a.installed) || [];
  return (
    <div class="agent-picker">
      <label class="lbl" for={id}>{label}</label>
      {installed.length > 0 && <div class="chips agent-pills" role="group" aria-label="Installed lead agents">
        {installed.map((a) => <button key={a.id} type="button" class={agent?.id === a.id ? 'on' : ''} aria-pressed={agent?.id === a.id}
          aria-describedby={id + '-help'} title={choiceName(a) + ' · ' + agentStatus(a)} disabled={disabled} onClick={() => onChange(a.id)}>{quickName(a)}</button>)}
      </div>}
      <div class="agent-picker-controls">
        <select id={id} class="field" value={value} aria-describedby={id + '-help'}
          disabled={disabled || !discovery.list || (settings && discovery.legacy)} onChange={(e: any) => onChange(e.currentTarget.value)}>
          {!discovery.list && <option value="">{discovery.loading ? 'Checking agents…' : 'Agents unavailable'}</option>}
          {discovery.list && !settings && <option value="">Machine default · {discovery.list.default === 'agy' ? 'Antigravity (Experimental)' : agentName(discovery.list.default)}</option>}
          {discovery.list && settings && !discovery.list.agents.some((a) => a.id === value) && <option value={value}>{agentName(value)}</option>}
          {discovery.list?.agents.map((a) => <option key={a.id} value={a.id}>{choiceName(a)}{a.version ? ' ' + a.version : ''} · {agentStatus(a)}</option>)}
        </select>
        <button type="button" class="btn" disabled={disabled || discovery.loading} onClick={discovery.refresh}>Refresh</button>
      </div>
      <div id={id + '-help'} class="small muted" role="status">
        {discovery.error || (discovery.legacy ? 'Update Lasagna on this machine to choose other agents.' :
          agent ? <AgentHint agent={agent} machine={machine} /> : discovery.list ? 'Choose an available agent.' : '')}
      </div>
    </div>
  );
}

export function AgentSettings({ host }: { host: string }) {
  const discovery = useAgents('');
  const [choice, setChoice] = useState('');
  const [busy, run] = useAction();
  const value = choice || discovery.list?.default || '';
  const change = (id: string) => setChoice(id);
  const save = () => run(async () => {
    const list = await api('/agents', { method: 'PUT', body: { default: value } });
    discovery.update(list);
    setChoice('');
  });
  const machine = host === 'This Mac' ? 'this Mac' : 'this machine';
  return (
    <section class="set-sub">
      <AgentPicker discovery={discovery} value={value} onChange={change} disabled={busy} settings machine={machine} />
      {discovery.list?.agents.some(a => a.id === 'agy') && (
        <div class="small muted agy-note">
          <strong>Antigravity</strong> <span class="experimental-label">Experimental</span>
          <div>Terminal only. If Lasagna tools are missing, check <code>/mcp</code> in Antigravity.</div>
        </div>
      )}
      <div class="row">
        <button class="btn" disabled={busy || discovery.legacy || value === discovery.list?.default || !agentReady(selectedAgent(discovery.list, value))}
          onClick={save}>Save default</button>
        <span class="small muted">New works on {machine} use this agent unless you choose another.</span>
      </div>
    </section>
  );
}
