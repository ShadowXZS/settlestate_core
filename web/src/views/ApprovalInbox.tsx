import { useState } from 'react';
import { APPROVAL_REASON_CODES, REJECTION_REASON_CODES } from '../types/ledger.ts';
import type { ApprovalDecision, ApprovalDecisionRequest, ApprovalListResponse, AsyncState, DecisionReasonCode, PendingApproval } from '../types/ledger.ts';
import { formatMicrosDelta } from '../lib/micros.ts';

export interface ApprovalInboxProps {
  readonly queueState: AsyncState<ApprovalListResponse>;
  readonly decisionState: AsyncState<PendingApproval>;
  readonly currentActorId: string;
  readonly makerCheckerEnabled: boolean;
  readonly onRefresh: () => void;
  readonly onSubmitDecision: (approvalId: string, req: ApprovalDecisionRequest) => void;
  readonly onCopyId: (value: string) => void;
}

const MIN_REJECT_NOTE = 12;

function renderDiffLine(label: string, micros: string) {
  return (
    <div key={label} className="ds-diff-row">
      <span>{label}</span>
      <span className="ds-num">{formatMicrosDelta(micros, undefined, true)}</span>
    </div>
  );
}

function renderCard(
  item: PendingApproval,
  currentActorId: string,
  busy: boolean,
  onOpenModal: (item: PendingApproval, decision: ApprovalDecision) => void,
) {
  const sodBlocked = item.maker_actor_id === currentActorId;
  const sodNoteId = `sod-note-${item.approval_id}`;
  return (
    <article key={item.approval_id} className="ds-card" data-status={sodBlocked ? 'SOD_BLOCKED' : item.status}>
      <header className="ds-view-header">
        <div>
          <strong className="ds-mono">{item.batch_id}</strong> · <span>{item.from_state} → {item.to_state}</span>
          <p className="ds-caption">Maker: {item.maker_actor_id} · Period: {item.period_key} · Rule: {item.rule_version_id}</p>
        </div>
        <span className="ds-badge" data-approval={sodBlocked ? 'SOD_BLOCKED' : item.status}>
          {sodBlocked ? '⊘ SOD_BLOCKED' : `◷ ${item.status}`}
        </span>
      </header>
      <div className="ds-elevated-well">
        {renderDiffLine('Gross delta', item.gross_micros)}
        {renderDiffLine('Fee delta', item.fee_micros)}
        {renderDiffLine('Refund delta', item.refund_micros)}
        {renderDiffLine('Chargeback delta', item.chargeback_micros)}
        {renderDiffLine('Reserve delta', item.reserve_micros)}
        {renderDiffLine('Adjustment delta', item.adjustment_micros)}
      </div>
      {sodBlocked && <p id={sodNoteId} className="ds-danger-text">You created this request. A different authorized checker must approve or reject it.</p>}
      <div className="ds-actions">
        <button type="button" className="ds-btn-primary ds-focus-ring" disabled={busy || sodBlocked} aria-describedby={sodBlocked ? sodNoteId : undefined} onClick={() => onOpenModal(item, 'APPROVE')}>
          Approve transition
        </button>
        <button type="button" className="ds-btn-danger ds-focus-ring" disabled={busy || sodBlocked} aria-describedby={sodBlocked ? sodNoteId : undefined} onClick={() => onOpenModal(item, 'REJECT')}>
          Reject request
        </button>
      </div>
    </article>
  );
}

export function ApprovalInbox(props: ApprovalInboxProps) {
  const { queueState, decisionState, currentActorId, makerCheckerEnabled } = props;
  const [selected, setSelected] = useState<{ readonly item: PendingApproval; readonly decision: ApprovalDecision } | null>(null);
  const [reasonCode, setReasonCode] = useState<DecisionReasonCode>('EVIDENCE_VERIFIED');
  const [note, setNote] = useState('');
  const busy = queueState.status === 'INITIALIZING' || queueState.status === 'PROCESSING' || decisionState.status === 'PROCESSING';
  const listData = queueState.status === 'SUCCESS' ? queueState.data : queueState.status === 'PROCESSING' || queueState.status === 'FAILURE' ? queueState.previous : undefined;

  function openModal(item: PendingApproval, decision: ApprovalDecision) {
    setSelected({ item, decision });
    setReasonCode(decision === 'APPROVE' ? APPROVAL_REASON_CODES[0] : REJECTION_REASON_CODES[0]);
    setNote('');
  }

  function sendDecision() {
    if (!selected) return;
    if (selected.decision === 'REJECT' && note.trim().length < MIN_REJECT_NOTE) return;
    props.onSubmitDecision(selected.item.approval_id, {
      decision: selected.decision, reason_code: reasonCode, note: note.trim() || undefined,
      expected_version: selected.item.version, idempotency_key: `decision-${selected.item.approval_id}-${selected.item.version}`,
    });
    setSelected(null);
  }

  const codes: ReadonlyArray<DecisionReasonCode> = selected?.decision === 'REJECT' ? REJECTION_REASON_CODES : APPROVAL_REASON_CODES;
  const noteInvalid = selected?.decision === 'REJECT' && note.trim().length < MIN_REJECT_NOTE;

  return (
    <section aria-label="Maker-Checker Approval Inbox" aria-busy={busy} className="ds-view ds-motion-safe">
      <header className="ds-view-header">
        <h1 className="ds-page-title">Approval Inbox</h1>
        <button type="button" className="ds-btn-secondary ds-focus-ring" disabled={busy} onClick={props.onRefresh}>Refresh queue</button>
      </header>
      {!makerCheckerEnabled && (
        <aside role="status" className="ds-banner-warning">
          ▲ Two-person approval is currently turned off (FEATURE_FLAG_MAKER_CHECKER=false). Past records remain readable.
        </aside>
      )}
      {queueState.status === 'SUCCESS' && queueState.warning && <aside role="status" className="ds-banner-warning">▲ {queueState.warning}</aside>}
      {queueState.status === 'FAILURE' && (
        <div role="alert" className="ds-banner-danger"><strong>◆ {queueState.title} ({queueState.code})</strong><p>{queueState.message}</p>
          <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => props.onCopyId(queueState.correlationId)}>Copy correlation ID</button>
          {queueState.retryable && <button type="button" className="ds-btn-primary ds-focus-ring" onClick={props.onRefresh}>Retry request</button>}</div>
      )}
      {decisionState.status === 'FAILURE' && (
        <div role="alert" className="ds-banner-danger"><strong>◆ {decisionState.title} ({decisionState.code})</strong><p>{decisionState.message}</p></div>
      )}
      {queueState.status === 'INITIALIZING' && <div role="status" className="ds-skeleton-group"><p>{queueState.message}</p><div className="ds-skeleton-row" /></div>}
      {(queueState.status === 'IDLE' || (queueState.status === 'SUCCESS' && queueState.data.items.length === 0)) && (
        <div className="ds-empty-panel"><h2>No approval requests waiting</h2><p>High-value transitions above the approval threshold appear here for a second review.</p></div>
      )}
      {listData && listData.items.length > 0 && (
        <div className="ds-stack">{listData.items.map((item) => renderCard(item, currentActorId, busy, openModal))}</div>
      )}
      {selected && (
        <div role="dialog" aria-modal="true" aria-labelledby="sod-modal-title" className="ds-modal">
          <h2 id="sod-modal-title">{selected.decision === 'APPROVE' ? 'Approve transition' : 'Reject request'}</h2>
          <p className="ds-caption">Maker: {selected.item.maker_actor_id} · Checker: {currentActorId} · Batch: {selected.item.batch_id}</p>
          <label className="ds-field">Reason code (required)
            <select className="ds-focus-ring" name="reason_code" required value={reasonCode} onChange={(e) => setReasonCode(codes.find((c) => c === e.target.value) ?? codes[0])}>
              {codes.map((code) => <option key={code} value={code}>{code}</option>)}
            </select></label>
          <label className="ds-field">Operator note (do not include card numbers or personal data)
            <textarea className="ds-focus-ring" maxLength={280} value={note} onChange={(e) => setNote(e.target.value)} aria-invalid={noteInvalid} /></label>
          {noteInvalid && <p className="ds-danger-text">Enter at least {MIN_REJECT_NOTE} characters explaining why this request is rejected.</p>}
          <div className="ds-actions">
            <button type="button" className="ds-btn-secondary ds-focus-ring" disabled={busy} onClick={() => setSelected(null)}>Cancel</button>
            <button type="button" className={selected.decision === 'APPROVE' ? 'ds-btn-primary ds-focus-ring' : 'ds-btn-danger ds-focus-ring'} disabled={busy || noteInvalid || selected.item.maker_actor_id === currentActorId} onClick={sendDecision}>
              {busy ? 'Saving decision…' : selected.decision === 'APPROVE' ? 'Approve transition' : 'Reject request'}
            </button>
          </div>
        </div>
      )}
    </section>
  );
}
