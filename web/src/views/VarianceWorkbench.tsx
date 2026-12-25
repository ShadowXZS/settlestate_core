import { useState } from 'react';
import { ALLOWED_FSM_TRANSITIONS, ZERO_DELTAS } from '../types/ledger.ts';
import type { AsyncState, Batch, BatchState, PeriodLockState, TransitionRequest, TransitionResponse } from '../types/ledger.ts';
import { absMicros, addMicros, computeNetMicros, computeVarianceMicros, formatMicrosDisplay, parseMicros } from '../lib/micros.ts';

export interface VarianceWorkbenchProps {
  readonly batchState: AsyncState<Batch>;
  readonly transitionState: AsyncState<TransitionResponse>;
  readonly queue: ReadonlyArray<Batch>;
  readonly periodLock: PeriodLockState;
  readonly exactMicros: boolean;
  readonly approvalThresholdMicros: string;
  readonly onSelectBatch: (batchId: string) => void;
  readonly onRequestTransition: (batchId: string, req: TransitionRequest) => void;
  readonly onBackToDashboard: () => void;
  readonly onOpenReplay: (batchId: string) => void;
}

const BUCKETS: ReadonlyArray<readonly [keyof Batch, string]> = [
  ['gross_micros', 'Gross'], ['fee_micros', 'Fee'], ['refund_micros', 'Refund'],
  ['chargeback_micros', 'Chargeback'], ['reserve_micros', 'Reserve'], ['adjustment_micros', 'Adjustment'],
];

function previewTotals(batch: Batch, adjRaw: string) {
  const adj = parseMicros(adjRaw);
  if (!adj.ok) return { valid: false as const, error: adj.message };
  const nextAdj = addMicros(batch.adjustment_micros, adjRaw);
  if (!nextAdj.ok) return { valid: false as const, error: nextAdj.message };
  const nextNet = computeNetMicros({
    gross_micros: batch.gross_micros, fee_micros: batch.fee_micros, refund_micros: batch.refund_micros,
    chargeback_micros: batch.chargeback_micros, reserve_micros: batch.reserve_micros, adjustment_micros: nextAdj.value,
  });
  if (!nextNet.ok) return { valid: false as const, error: nextNet.message };
  const nextVar = computeVarianceMicros(nextNet.value, batch.expected_net_micros);
  if (!nextVar.ok) return { valid: false as const, error: nextVar.message };
  const absAdj = absMicros(adjRaw);
  return { valid: true as const, net: nextNet.value, variance: nextVar.value, absDelta: absAdj.ok ? absAdj.value : '0' };
}

function renderBuckets(batch: Batch, exact: boolean) {
  return (
    <dl className="ds-bucket-grid">
      {BUCKETS.map(([key, label]) => (
        <div key={key} className="ds-card"><dt className="ds-label">{label}</dt><dd className="ds-num">{formatMicrosDisplay(String(batch[key]), batch.currency, exact)}</dd></div>
      ))}
      <div className="ds-card"><dt className="ds-label">Net</dt><dd className="ds-num">{formatMicrosDisplay(batch.net_micros, batch.currency, exact)}</dd></div>
      <div className="ds-card"><dt className="ds-label">Variance</dt><dd className="ds-num">{formatMicrosDisplay(batch.variance_micros, batch.currency, true)}</dd></div>
    </dl>
  );
}

export function VarianceWorkbench(props: VarianceWorkbenchProps) {
  const { batchState, transitionState, queue, periodLock, exactMicros, approvalThresholdMicros } = props;
  const [targetState, setTargetState] = useState<BatchState | ''>('');
  const [reasonCode, setReasonCode] = useState('');
  const [adjustmentMicros, setAdjustmentMicros] = useState('0');
  const [idempotencyKey, setIdempotencyKey] = useState('');
  const [modalOpen, setModalOpen] = useState(false);
  const batch = batchState.status === 'SUCCESS' ? batchState.data : batchState.status === 'PROCESSING' || batchState.status === 'FAILURE' ? batchState.previous : undefined;
  const busy = batchState.status === 'INITIALIZING' || transitionState.status === 'PROCESSING';
  const locked = periodLock === 'HARD';
  const allowedTargets = batch ? ALLOWED_FSM_TRANSITIONS[batch.state] : [];
  const chosenTarget = targetState !== '' && allowedTargets.includes(targetState) ? targetState : (allowedTargets.at(0) ?? '');
  const preview = batch ? previewTotals(batch, adjustmentMicros) : undefined;
  const thrParsed = parseMicros(approvalThresholdMicros);
  const absParsed = preview?.valid ? parseMicros(preview.absDelta) : undefined;
  const needsApproval = Boolean(thrParsed.ok && absParsed?.ok && absParsed.value > thrParsed.value);

  function sendTransition() {
    if (!batch || chosenTarget === '' || reasonCode.trim() === '' || idempotencyKey.trim() === '' || !preview?.valid) return;
    props.onRequestTransition(batch.batch_id, {
      idempotency_key: idempotencyKey.trim(), target_state: chosenTarget, reason_code: reasonCode.trim(),
      root_cause_tag: batch.root_cause_tag, expected_version: batch.version, deltas: { ...ZERO_DELTAS, adjustment_micros: adjustmentMicros },
    });
    setModalOpen(false);
  }

  return (
    <section aria-label="Variance Hold and Dispute Workbench" aria-busy={busy} className="ds-view ds-split-layout ds-motion-safe">
      <aside className="ds-queue-pane" aria-label="Open holds and disputes">
        <h2 className="ds-section-title">Open Queue ({queue.length})</h2>
        {queue.length === 0 ? (
          <div className="ds-empty-panel"><p>No open holds or disputes. All batches in this period are matched or resolved.</p>
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={props.onBackToDashboard}>Back to Reconciliation</button></div>
        ) : queue.map((item) => (
          <button key={item.batch_id} type="button" className="ds-queue-item ds-focus-ring" onClick={() => props.onSelectBatch(item.batch_id)}>
            <span className="ds-mono">{item.batch_id}</span> <span className="ds-badge" data-fsm={item.state}>{item.state}</span>
          </button>
        ))}
      </aside>
      <div className="ds-detail-pane">
        <header className="ds-view-header">
          <h1 className="ds-page-title">Variance &amp; Dispute Workbench</h1>
          {batch && <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => props.onOpenReplay(batch.batch_id)}>Open in Replay Inspector</button>}
        </header>
        {batchState.status === 'INITIALIZING' && <div role="status" className="ds-skeleton-group"><p>{batchState.message}</p><div className="ds-skeleton-row" /></div>}
        {batchState.status === 'FAILURE' && (
          <div role="alert" className="ds-banner-danger"><strong>◆ {batchState.title} ({batchState.code})</strong><p>{batchState.message} ({batchState.correlationId})</p></div>
        )}
        {transitionState.status === 'FAILURE' && (
          <div role="alert" className="ds-banner-danger"><strong>◆ {transitionState.title} ({transitionState.code})</strong><p>{transitionState.message} ({transitionState.correlationId})</p></div>
        )}
        {batchState.status === 'IDLE' && !batch && (
          <div className="ds-empty-panel"><p>Select a batch from the list to review its buckets and record a transition.</p></div>
        )}
        {batch && (
          <>
            {(periodLock === 'HARD' || periodLock === 'SOFT' || needsApproval) && (
              <aside role="status" className={locked ? 'ds-banner-danger' : 'ds-banner-warning'}>
                {locked ? `■ Period ${batch.period_key} is HARD locked. No backdated changes are allowed.`
                  : needsApproval ? `▲ This delta exceeds ${formatMicrosDisplay(approvalThresholdMicros, batch.currency, true)}. Sending creates a pending approval request.`
                    : `▲ Period ${batch.period_key} is SOFT locked. Additional approval policy applies.`}
              </aside>
            )}
            {renderBuckets(batch, exactMicros)}
            {transitionState.status === 'PROCESSING' && <p role="status" className="ds-progress-line">{transitionState.message}</p>}
            <div className="ds-card">
              <h2 className="ds-section-title">State Transition ({batch.state})</h2>
              <p className="ds-caption">Allowed next states: {allowedTargets.length === 0 ? 'None (terminal state)' : allowedTargets.join(', ')}</p>
              <button type="button" className="ds-btn-primary ds-focus-ring" disabled={busy || locked || allowedTargets.length === 0} onClick={() => setModalOpen(true)}>
                Move to {chosenTarget || 'Next State'}
              </button>
            </div>
            {modalOpen && (
              <div role="dialog" aria-modal="true" aria-labelledby="transition-modal-title" className="ds-modal">
                <h2 id="transition-modal-title">Guarded transition for {batch.batch_id}</h2>
                <label className="ds-field">Target state
                  <select className="ds-focus-ring" value={chosenTarget} onChange={(e) => setTargetState(allowedTargets.find((s) => s === e.target.value) ?? '')}>
                    {allowedTargets.map((s) => <option key={s} value={s}>{s}</option>)}
                  </select></label>
                <label className="ds-field">Adjustment delta (micros)
                  <input className="ds-mono ds-focus-ring" value={adjustmentMicros} onChange={(e) => setAdjustmentMicros(e.target.value)} aria-invalid={preview?.valid === false} /></label>
                <label className="ds-field">Reason code (required)
                  <input className="ds-mono ds-focus-ring" name="reason_code" required value={reasonCode} onChange={(e) => setReasonCode(e.target.value)} placeholder="FEE_DISCREPANCY_CONFIRMED" /></label>
                <label className="ds-field">Idempotency key (required)
                  <input className="ds-mono ds-focus-ring" required value={idempotencyKey} onChange={(e) => setIdempotencyKey(e.target.value)} placeholder="idem-batch-step-1" /></label>
                {preview?.valid ? <p className="ds-caption">Preview net: {formatMicrosDisplay(preview.net, batch.currency, true)}</p> : <p role="alert" className="ds-danger-text">{preview?.error}</p>}
                <div className="ds-actions">
                  <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => setModalOpen(false)}>Cancel</button>
                  <button type="button" className="ds-btn-primary ds-focus-ring" disabled={busy || !preview?.valid || reasonCode.trim() === '' || idempotencyKey.trim() === ''} onClick={sendTransition}>Record transition</button>
                </div>
              </div>
            )}
          </>
        )}
      </div>
    </section>
  );
}
