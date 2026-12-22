// Lasagna's own approvals (a PR or ticket an agent wants to make, or its
// work it wants to move to another machine): the bar across the top of the
// app while any work has one waiting, whichever work is shown, and the card
// over a work's composer. They wait until answered; they don't expire. As
// the Mac app's ApprovalBar and ApprovalCard.
import { h, Fragment } from 'preact';
import { useState } from 'preact/hooks';
import { api, enc, fail, wpath } from './common';
import { approvalVerb, approvalPlace, approvalTitle, pendingApprovals } from './logic';

// Says yes or no to one approval. Busy until the daemon answers; the work's
// "updated" event then takes the approval away.
function useDecide() {
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const decide = async (id: string, approve: boolean) => {
    setBusy((b) => ({ ...b, [id]: true }));
    try { await api('/approvals/' + enc(id), { method: 'POST', body: { approve } }); } catch (e) { fail(e); }
    setBusy((b) => { const n = { ...b }; delete n[id]; return n; });
  };
  return { busy, decide };
}

// The slim bar at the top of the app: the oldest waiting approval with
// Approve, Decline and View, and the rest behind "3 waiting".
export function ApprovalBar({ works, onView }: { works: any[]; onView: (id: string) => void }) {
  const [open, setOpen] = useState(false);
  const { busy, decide } = useDecide();
  const list = pendingApprovals(works);
  if (!list.length) return null;
  const rows = open ? list : list.slice(0, 1);
  return (
    <div class="approval-bar" role="region" aria-label={list.length === 1 ? 'An approval is waiting' : list.length + ' approvals waiting'}>
      {rows.map(({ workId, offline, a }, i) => (
        <div key={a.id} class="ab-row">
          <span class="c-warning ab-ic" aria-hidden="true">⛉</span>
          <span class="ab-t" title={a.summary}><b>{a.work}</b> wants to <b>{approvalVerb(a)}</b>{approvalPlace(a)}: <i>{approvalTitle(a)}</i></span>
          {i === 0 && list.length > 1 && (
            <button class="ab-more" aria-expanded={open} onClick={() => setOpen(!open)} title={open ? 'Show only the oldest' : 'Show them all'}>
              {list.length} waiting <span aria-hidden="true">{open ? '▴' : '▾'}</span></button>
          )}
          <span class="ab-acts">
            <button class="btn primary" disabled={offline || busy[a.id]} title={offline ? "That work's machine is offline" : undefined} onClick={() => decide(a.id, true)}>Approve</button>
            <button class="btn quiet" disabled={offline || busy[a.id]} onClick={() => decide(a.id, false)}>Decline</button>
            <button class="btn quiet" onClick={() => onView(workId)}>View</button>
          </span>
        </div>
      ))}
    </div>
  );
}

// One approval over a work's composer.
export function ApprovalCard({ a, ro }: { a: any; ro: boolean }) {
  const { busy, decide } = useDecide();
  return (
    <div class="surface pcard" role="group" aria-label="Approval needed">
      <span class="lab">APPROVAL NEEDED</span>
      <div class="ttl">{approvalHead(a)}</div>
      {a.kind === 'work_move' ? (
        <Fragment>
          {a.title && <div style="font-size:13px;color:var(--text2);overflow-wrap:anywhere">{a.title}</div>}
          <div class="small muted">Its agent stops when it finishes this turn, then the work moves with its branches to {a.machine}.</div>
        </Fragment>
      ) : <div style="font-size:13px;color:var(--text2);overflow-wrap:anywhere">{a.summary}</div>}
      {a.detail && <div class="cmd">{a.detail}</div>}
      {a.later && <div class="small muted">The agent moved on. Approve and Lasagna does it, then tells the agent.</div>}
      {ro ? <div class="small muted">Answer it once that machine is back.</div> : (
        <div class="row">
          <button class="btn primary" disabled={busy[a.id]} onClick={() => decide(a.id, true)}>Approve</button>
          <button class="btn danger" disabled={busy[a.id]} onClick={() => decide(a.id, false)}>Decline</button>
        </div>
      )}
    </div>
  );
}

// The card's title: what approving does.
function approvalHead(a: any) {
  if (a.kind === 'pr_create') return a.draft ? 'Open a draft pull request' : 'Open a pull request';
  if (a.kind === 'work_move') return 'Move this work to ' + a.machine;
  if (a.kind === 'repo_secrets') return 'Copy ' + a.repo + "'s secrets to " + a.machine;
  return 'Create a ticket';
}

// An approved move waiting for the agent's turn to end, over the composer,
// with Cancel.
export function MovingCard({ w }: { w: any }) {
  const [busy, setBusy] = useState(false);
  const cancel = async () => {
    setBusy(true);
    try { await api(wpath(w.id) + '/move/cancel', { method: 'POST', body: {} }); } catch (e) { fail(e); }
    setBusy(false);
  };
  return (
    <div class="surface queued" role="status">
      <span aria-hidden="true" class="muted">⇢</span>
      <span class="grow"><b>Moving to {w.moving_to} after this turn</b><div class="small muted">It moves once its agent finishes its turn. Until then you can cancel.</div></span>
      <button class="btn quiet" disabled={busy} onClick={cancel}>Cancel move</button>
    </div>
  );
}

// "approve 2" on a sidebar row whose work has approvals waiting.
export function ApproveBadge({ n }: { n: number }) {
  return <span class="st c-warning approve-badge" aria-label={n > 1 ? n + ' approvals waiting' : 'An approval is waiting'}>⛉ {n > 1 ? 'approve ' + n : 'approve'}</span>;
}

// The work menu's "Auto-approve for this work" choices: as in Settings,
// on, or off (always ask).
export function autoApproveItems(w: any): any[] {
  const set = (v: string) => api(wpath(w.id), { method: 'PATCH', body: { auto_approve: v } }).catch(fail);
  const cur = w.auto_approve || '';
  const item = (v: string, label: string) => ({ label: (cur === v ? '✓ ' : ' ') + label, run: () => cur !== v && set(v), disabled: !!w.offline });
  return [
    { label: 'Auto-approve for this work', heading: true },
    item('', 'As in Settings'),
    item('on', 'On: approve its PRs and tickets'),
    item('off', 'Off: always ask'),
  ];
}
