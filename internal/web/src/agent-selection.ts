export type Agent = {
  id: string;
  name: string;
  installed: boolean;
  version?: string;
  sign_in: 'unknown' | 'signed_in' | 'signed_out';
  chat: boolean;
};

export type Agents = { default: string; agents: Agent[] };

const names: Record<string, string> = { claude: 'Claude Code', codex: 'Codex', muse: 'Muse', agy: 'Antigravity' };
export const agentName = (id?: string) => names[id || 'claude'] || id;
export const agentPickerName = (id: string, name = agentName(id)) => id === 'agy' ? 'Antigravity (experimental, Terminal only)' : name;
export const isClaude = (w: { agent?: string }) => !w.agent || w.agent === 'claude';
export const compactAgentName = (id?: string, fallback = agentName(id)) => isClaude({ agent: id }) ? 'Claude' : id === 'agy' ? 'AGY' : fallback;
type ChatWork = { agent?: string; status?: string; native_chat?: boolean; agent_session_id?: string };

export const hasNativeChat = (w: ChatWork) => w.native_chat === true && w.status === 'running' && (w.agent === 'codex' || w.agent === 'muse');
export const awaitsCodexConversation = (w: ChatWork) => w.agent === 'codex' && hasNativeChat(w) && !w.agent_session_id;
export const showTerminal = (w: ChatWork, requested: boolean) => requested || (!isClaude(w) && !hasNativeChat(w));

// Native item IDs start with the exact session ID, followed by their offset.
export const belongsToNativeChat = (id: unknown, session: string) => !!session && typeof id === 'string' && id.startsWith(session + ':');

export function selectedAgent(list: Agents | null, id: string) {
  return list?.agents.find((a) => a.id === (id || list.default));
}

export function agentReady(agent: Agent | undefined) {
  return !!agent?.installed && agent.sign_in !== 'signed_out';
}

export function agentStatus(agent: Agent) {
  if (!agent.installed) return 'Unavailable';
  if (agent.sign_in === 'signed_out') return 'Signed out';
  if (agent.sign_in === 'signed_in') return 'Signed in';
  return 'Sign-in unknown';
}

export function activityLabel(w: { agent?: string; status?: string; activity?: string }) {
  if (!isClaude(w) && !['queued', 'completed', 'ended'].includes(w.status || '')) {
    if (w.activity === 'active') return 'Active';
    if (w.activity === 'quiet') return 'Quiet';
  }
  return '';
}
