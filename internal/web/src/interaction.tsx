import { h } from 'preact';
import { useCallback, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { api, HttpError, wpath } from './common';

const labels = {
  idle: 'Idle',
  working: 'Thinking',
  waiting: 'Waiting for input',
  connecting: 'Connecting',
  failed: 'Failed',
  done: 'Done',
};

type Interaction = {
  state: keyof typeof labels;
  kind?: string;
  title?: string;
  body?: string;
  seen?: string;
  actions?: { key: string; label: string; selected?: boolean }[];
  input?: string;
  background?: string;
  status?: string;
};

type Screen = {
  scope?: string;
  data?: Interaction;
  busy?: boolean;
  error?: string;
  unavailable?: boolean;
};

function snapshot(value: unknown): Interaction | undefined {
  if (value && typeof value === 'object' && 'state' in value &&
      typeof value.state === 'string' && Object.prototype.hasOwnProperty.call(labels, value.state)) {
    return value as Interaction;
  }
}

export function useNativeInteraction(id: string | undefined, session: string | undefined) {
  const scope = id ? JSON.stringify([id, session]) : undefined;
  const [screen, setScreen] = useState<Screen>({});
  const controller = useRef<{ refresh: () => void; respond: (seen: string, action: string, text?: string) => void } | null>(null);
  const refresh = useCallback(() => controller.current?.refresh(), []);
  const respond = useCallback((seen: string, action: string, text?: string) => controller.current?.respond(seen, action, text), []);

  useLayoutEffect(() => {
    if (!id) return;
    const path = wpath(id) + '/interaction';
    const lifetime = new AbortController();
    let timer: number | undefined;
    let reading: AbortController | undefined;
    let current: Interaction | undefined;
    let last = '';
    let busy = false;
    let unavailable = false;
    let error: string | undefined;
    let refreshRequested = false;
    const publish = () => {
      const next = JSON.stringify([current, busy, error, unavailable]);
      if (next === last) return;
      last = next;
      setScreen({ scope, data: current, busy, error, unavailable });
    };
    publish();

    const poll = async () => {
      if (lifetime.signal.aborted || document.hidden || unavailable || busy) return;
      if (reading) { refreshRequested = true; return; }
      clearTimeout(timer);
      const read = new AbortController();
      reading = read;
      try {
        const data = snapshot(await api(path, { signal: read.signal }));
        if (!read.signal.aborted) { current = data; unavailable = !data; publish(); }
      } catch (e) {
        if (!read.signal.aborted) {
          current = undefined;
          unavailable = e instanceof HttpError && [404, 405, 501].includes(e.status);
          publish();
        }
      } finally {
        if (reading === read) reading = undefined;
        const delay = refreshRequested ? 0 : 1000;
        refreshRequested = false;
        if (!lifetime.signal.aborted && !document.hidden && !busy && !unavailable) {
          clearTimeout(timer);
          timer = window.setTimeout(poll, delay);
        }
      }
    };
    const onVisibility = () => {
      if (document.hidden) { clearTimeout(timer); reading?.abort(); }
      else void poll();
    };
    controller.current = {
      refresh: () => { if (!lifetime.signal.aborted) { unavailable = false; void poll(); } },
      respond: async (seen, action, text) => {
        if (busy || current?.seen !== seen || lifetime.signal.aborted) return;
        busy = true;
        error = undefined;
        clearTimeout(timer);
        reading?.abort();
        publish();
        try {
          const data = snapshot(await api(path, { method: 'POST', body: { seen, action, text }, signal: lifetime.signal }));
          if (!data) throw new Error('Could not read the updated agent prompt.');
          current = data;
        } catch (e) {
          if (!(e instanceof HttpError && e.status === 400)) current = undefined;
          error = e instanceof HttpError && [409, 410, 412].includes(e.status)
            ? 'This prompt changed or expired. Review the current prompt before responding.'
            : e instanceof Error ? e.message : 'Could not respond to the agent.';
        } finally {
          if (!lifetime.signal.aborted) { busy = false; publish(); void poll(); }
        }
      },
    };
    document.addEventListener('visibilitychange', onVisibility);
    void poll();
    return () => {
      controller.current = null;
      document.removeEventListener('visibilitychange', onVisibility);
      clearTimeout(timer);
      reading?.abort();
      lifetime.abort();
    };
  }, [id, scope]);

  return { ...(scope && screen.scope === scope ? screen : {}), refresh, respond };
}

function TextReply({ prompt, busy, onSend }: { prompt: string; busy?: boolean; onSend: (text: string) => void }) {
  const [text, setText] = useState('');
  return (
    <form class="interaction-reply" onSubmit={(e: SubmitEvent) => {
      e.preventDefault();
      if (text.trim() && !busy) onSend(text);
    }}>
      <input class="field" type="text" maxLength={4096} aria-label={prompt} placeholder={prompt} value={text}
        onInput={(e: Event) => setText((e.currentTarget as HTMLInputElement).value)} readOnly={busy} />
      <button class="btn primary" disabled={busy || !text.trim()}>Reply</button>
    </form>
  );
}

export function NativeInteractionPanel({ interaction, runningTools, onTerminal }: {
  interaction: ReturnType<typeof useNativeInteraction>; runningTools: boolean; onTerminal: () => void;
}) {
  const { data, busy, error, unavailable, respond } = interaction;
  if (!data && !error && !unavailable) return null;
  const { state, title, body, background, status, seen, input, actions } = data || {};
  const controls = seen && !!(actions?.length || input);
  const fallback = unavailable || (state === 'waiting' && !controls);
  const card = title || body || controls || background || fallback || error;
  const label = state === 'working' && runningTools ? 'Running tools' : state && labels[state];
  return (
    <section class={'interaction' + (card ? ' surface' : '')} aria-label="Agent interaction">
      {(label || status) && <div class="interaction-state" role="status" data-state={state}>
        {(state === 'working' || state === 'connecting') && <span class="spin" aria-hidden="true" />}
        {label && <span class="interaction-state-label">{label}</span>}
        {status && <span class="muted">{status}</span>}
      </div>}
      {title && <div class="interaction-title">{title}</div>}
      {body && <pre class="interaction-body">{body}</pre>}
      {background && <div class="interaction-background">{background}</div>}
      {error && <div class="small c-danger" role="alert">{error}</div>}
      {seen && !!actions?.length && <div class="interaction-actions">
        {actions.map(a => <button type="button" class="btn" key={a.key} disabled={busy}
          aria-pressed={a.selected} onClick={() => respond(seen, a.key)}>{a.label}</button>)}
      </div>}
      {seen && input && <TextReply key={seen} prompt={input} busy={busy} onSend={(text) => respond(seen, 'text', text)} />}
      {fallback && <div class="interaction-actions"><button type="button" class="btn quiet" onClick={onTerminal}>Open Terminal</button></div>}
    </section>
  );
}
