import { h, Fragment } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { api, enc, HttpError, useAction } from './common';
import { agentPickerName, agentReady, agentStatus, compactAgentName, selectedAgent, type Agent, type Agents } from './agent-selection';

const legacy: Agents = { default: 'claude', agents: [{ id: 'claude', name: 'Claude Code', installed: true, sign_in: 'unknown', chat: true }] };

type Discovery = { node: string; list: Agents | null; error: string; legacy: boolean };
const agentSnapshots = new Map<string, Agents>();

export function useAgents(node: string) {
  const [data, setData] = useState<Discovery | null>(null);
  const [refreshes, setRefreshes] = useState(0);
  useEffect(() => {
    let gone = false;
    api('/agents' + (node ? '?node=' + enc(node) : '')).then((list) => {
      if (gone) return;
      if (!Array.isArray(list?.agents)) throw new Error('Invalid agent list');
      agentSnapshots.set(node, list);
      setData({ node, list, error: '', legacy: false });
    }).catch((err) => {
      if (gone) return;
      const cached = agentSnapshots.get(node);
      if (!cached && err instanceof HttpError && err.status === 404) setData({ node, list: legacy, error: '', legacy: true });
      else setData({ node, list: cached || null, error: 'Could not check agents on this machine.', legacy: false });
    });
    return () => { gone = true; };
  }, [node, refreshes]);
  const discovery = data?.node === node ? data : null;
  return {
    list: discovery?.list || agentSnapshots.get(node) || null, error: discovery?.error || '', legacy: !!discovery?.legacy,
    loading: !discovery,
    refresh: () => { setData(null); setRefreshes((n) => n + 1); },
    update: (list: Agents) => {
      agentSnapshots.set(node, list);
      setData({ node, list, error: '', legacy: false });
    },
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

const choiceName = (agent: Agent) => agentPickerName(agent.id, agent.name);
const optionLabel = (agent: Agent) => choiceName(agent) +
  (!agent.installed || agent.sign_in === 'signed_out' ? ' · ' + agentStatus(agent) : '');

function AgentHint({ agent, machine }: { agent: Agent; machine: string }) {
  if (!agent.installed) return <span>Check that <code>{agent.id}</code> is installed on {machine} and available to Lasagna, then refresh.</span>;
  if (agent.sign_in === 'signed_out') return <span>Open <code>{agent.id}</code> in a terminal on {machine}, sign in, then refresh.</span>;
  return agent.chat || agent.id === 'agy' ? null : <span>This agent opens in Terminal.</span>;
}

export function AgentPicker({ discovery, value, onChange, disabled, settings, machine }: AgentPickerProps) {
  const label = settings ? 'Default agent' : 'Lead agent';
  const id = settings ? 'settings-agent' : 'work-agent';
  const agent = selectedAgent(discovery.list, value);
  const defaultAgent = selectedAgent(discovery.list, '');
  const installed = settings ? [] : discovery.list?.agents.filter((a) => a.installed) || [];
  return (
    <div class="agent-picker">
      <label class="lbl" for={id}>{label}</label>
      {installed.length > 0 && <div class="chips agent-pills" role="group" aria-label="Installed lead agents">
        {installed.map((a) => <button key={a.id} type="button" class={agent?.id === a.id ? 'on' : ''} aria-pressed={agent?.id === a.id}
          aria-describedby={id + '-help'} title={choiceName(a) + ' · ' + agentStatus(a)} disabled={disabled} onClick={() => onChange(a.id)}>{a.id === 'agy' ? choiceName(a) : compactAgentName(a.id, a.name)}</button>)}
      </div>}
      <div class="agent-picker-controls">
        <select id={id} class="field" value={value} aria-describedby={id + '-help'}
          disabled={disabled || !discovery.list || (settings && discovery.legacy)} onChange={(e: any) => onChange(e.currentTarget.value)}>
          {!discovery.list && <option value="">{discovery.loading ? 'Checking agents…' : 'Agents unavailable'}</option>}
          {discovery.list && !settings && <option value="">Machine default · {defaultAgent ? optionLabel(defaultAgent) : agentPickerName(discovery.list.default)}</option>}
          {discovery.list && settings && !discovery.list.agents.some((a) => a.id === value) && <option value={value}>{agentPickerName(value)}</option>}
          {discovery.list?.agents.map((a) => <option key={a.id} value={a.id}>{optionLabel(a)}</option>)}
        </select>
        <button type="button" class="btn" disabled={disabled || discovery.loading} onClick={discovery.refresh}>Refresh</button>
      </div>
      <div id={id + '-help'} class="agent-picker-status small muted" role="status">
        {discovery.error || (discovery.legacy ? 'Update Lasagna on this machine to choose other agents.' :
          agent ? <Fragment>
            <div>{choiceName(agent)}{agent.version ? ' · ' + agent.version : ''} · {agentStatus(agent)}</div>
            <AgentHint agent={agent} machine={machine} />
          </Fragment> : discovery.list ? 'Choose an available agent.' : '')}
      </div>
    </div>
  );
}

function AgentAvailability({ agent, isDefault, machine }: { agent: Agent; isDefault: boolean; machine: string }) {
  const state = !agent.installed ? 'missing' : agent.sign_in;
  const symbol = state === 'signed_in' ? '✓' : state === 'signed_out' ? '!' : state === 'missing' ? '−' : '?';
  return (
    <li class="pref-agent-row">
      <span class="pref-agent-swatch" data-agent={agent.id} aria-hidden="true" />
      <div class="pref-agent-identity">
        <div class="pref-agent-label">
          <strong>{agent.id === 'agy' ? 'Antigravity' : agent.name}</strong>
          {isDefault && <span class="pref-agent-default">Default</span>}
          {agent.id === 'agy' && <span class="experimental-label">Experimental</span>}
        </div>
        {agent.version && <div class="pref-agent-version muted">{agent.version}</div>}
      </div>
      <span class="pref-agent-status muted" data-state={state}>
        <span aria-hidden="true">{symbol}</span>{agent.installed ? agentStatus(agent) : 'Not installed'}
      </span>
      {(agent.id === 'agy' || !agent.installed || agent.sign_in === 'signed_out') && <div class="pref-agent-notes muted">
        {agent.id === 'agy' && <div>Terminal only. Lasagna tools may need <code>/mcp</code>.</div>}
        {(!agent.installed || agent.sign_in === 'signed_out') && <div><AgentHint agent={agent} machine={machine} /></div>}
      </div>}
    </li>
  );
}

export function AgentSettings({ host }: { host: string }) {
  const discovery = useAgents('');
  const [choice, setChoice] = useState('');
  const [busy, run] = useAction();
  const value = discovery.legacy ? '' : choice || discovery.list?.default || '';
  const save = () => run(async () => {
    const list = await api('/agents', { method: 'PUT', body: { default: value } });
    discovery.update(list);
    setChoice('');
  });
  const machine = host === 'This Mac' ? 'this Mac' : 'this machine';
  const agents = discovery.legacy ? [] : discovery.list?.agents || [];
  return (
    <Fragment>
      <section class="set-sub" aria-labelledby="pref-agent-default-title">
        <h4 id="pref-agent-default-title" class="pref-section-title">New task on {machine}</h4>
        <div class="set-card">
          <div class="pref-agent-default-controls">
            <label for="settings-agent">Default agent</label>
            <select id="settings-agent" class="field" value={value}
              disabled={busy || !discovery.list || discovery.legacy} onChange={(e: any) => setChoice(e.currentTarget.value)}>
              {(!discovery.list || discovery.legacy) && <option value="">{discovery.loading ? 'Checking agents…' : 'Agents unavailable'}</option>}
              {discovery.list && !discovery.legacy && !agents.some(a => a.id === value) && <option value={value}>{agentPickerName(value)}</option>}
              {agents.map(a => <option key={a.id} value={a.id} disabled={!a.installed}>{optionLabel(a)}</option>)}
            </select>
            <button class="btn" disabled={busy || discovery.loading || discovery.legacy || value === discovery.list?.default || !agentReady(selectedAgent(discovery.list, value))}
              onClick={save}>Save default</button>
          </div>
          <div class="small muted">Choose another agent in New Task to override the default. Existing conversations keep their agent.</div>
        </div>
      </section>
      <section class="set-sub" aria-labelledby="pref-agent-availability-title">
        <div class="pref-agent-heading">
          <h4 id="pref-agent-availability-title" class="pref-section-title">Agent availability</h4>
          {discovery.loading && <span class="small muted" role="status">Checking…{discovery.list ? ' Showing the last check.' : ''}</span>}
          <button type="button" class="btn quiet" disabled={busy || discovery.loading} onClick={discovery.refresh}>Refresh</button>
        </div>
        <div class="pref-agent-card" aria-busy={discovery.loading}>
          {agents.length > 0 && <ul class="pref-agent-list">{agents.map(agent =>
            <AgentAvailability key={agent.id} agent={agent} isDefault={agent.id === discovery.list?.default} machine={machine} />)}</ul>}
          {discovery.error && <p class="pref-agent-message c-danger" role="status">{discovery.error}{discovery.list ? ' Showing the last check.' : ''}</p>}
          {discovery.legacy && <p class="pref-agent-message muted" role="status">Update Lasagna on this machine to choose other agents.</p>}
          {!agents.length && !discovery.loading && !discovery.error && !discovery.legacy &&
            <p class="pref-agent-message muted" role="status">No agents found.</p>}
        </div>
      </section>
    </Fragment>
  );
}
