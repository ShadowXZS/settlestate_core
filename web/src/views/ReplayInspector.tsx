import { useState } from 'react';
import type { AsyncState, LedgerDeltas, ReplayResponse, ReplayStep, ReplayVerificationResult } from '../types/ledger.ts';
import { formatMicrosDelta, formatRawMicros } from '../lib/micros.ts';

export interface ReplayInspectorProps {
  readonly replayState: AsyncState<ReplayResponse>;
  readonly verifyState: AsyncState<ReplayVerificationResult>;
  readonly activeRuleVersionId: string;
  readonly onPickBatch: (batchId: string) => void;
  readonly onRunVerify: (batchId: string) => void;
  readonly onRetry: () => void;
  readonly onCopyDiagnostic: (summary: string) => void;
}

const DELTA_FIELDS: ReadonlyArray<readonly [keyof LedgerDeltas, string]> = [
  ['gross_micros', 'Gross'], ['fee_micros', 'Fee'], ['refund_micros', 'Refund'],
  ['chargeback_micros', 'Chargeback'], ['reserve_micros', 'Reserve'], ['adjustment_micros', 'Adjustment'],
];

function renderStepDiff(step: ReplayStep) {
  return (
    <div className="ds-card">
      <header className="ds-view-header">
        <h2 className="ds-section-title">Sequence {step.sequence_num} · {step.event.event_type}</h2>
        <span className={step.checksum_matches ? 'ds-badge ds-resolved-text' : 'ds-badge ds-danger-text'}>
          {step.checksum_matches ? '✓ Checksum matches' : '◆ Checksum mismatch'}
        </span>
      </header>
      <table className="ds-table">
        <caption className="ds-sr-only">State before, delta, and state after sequence {step.sequence_num}</caption>
        <thead><tr><th scope="col">Bucket</th><th scope="col" className="ds-num">Before</th><th scope="col" className="ds-num">Delta</th><th scope="col" className="ds-num">After</th></tr></thead>
        <tbody>
          {DELTA_FIELDS.map(([key, label]) => (
            <tr key={key}>
              <th scope="row">{label}</th>
              <td className="ds-num">{formatRawMicros(step.state_before[key])}</td>
              <td className="ds-num">{formatMicrosDelta(step.event[key], undefined, true)}</td>
              <td className="ds-num">{formatRawMicros(step.state_after[key])}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="ds-caption ds-mono">Checksum: {step.event.checksum_sha256}</p>
    </div>
  );
}

export function ReplayInspector(props: ReplayInspectorProps) {
  const { replayState, verifyState, activeRuleVersionId } = props;
  const [stepIndex, setStepIndex] = useState(0);
  const [batchInput, setBatchInput] = useState('');
  const replay = replayState.status === 'SUCCESS' ? replayState.data : replayState.status === 'PROCESSING' || replayState.status === 'FAILURE' ? replayState.previous : undefined;
  const busy = replayState.status === 'INITIALIZING' || replayState.status === 'PROCESSING' || verifyState.status === 'PROCESSING';
  const totalSteps = replay?.steps.length ?? 0;
  const clampedIdx = totalSteps > 0 ? Math.min(stepIndex, totalSteps - 1) : 0;
  const currentStep = totalSteps > 0 ? replay?.steps[clampedIdx] : undefined;
  const ruleMismatch = Boolean(replay && replay.rule_version_id !== activeRuleVersionId);
  const verifyData = verifyState.status === 'SUCCESS' ? verifyState.data : replay?.permutation_result;

  function jumpTo(nextIdx: number) {
    if (totalSteps === 0) return;
    setStepIndex(Math.max(0, Math.min(totalSteps - 1, nextIdx)));
  }

  return (
    <section aria-label="Step-Through Replay Inspector" aria-busy={busy} className="ds-view ds-motion-safe">
      <header className="ds-view-header">
        <h1 className="ds-page-title">Replay Inspector</h1>
        <form className="ds-actions" onSubmit={(e) => { e.preventDefault(); if (batchInput.trim()) props.onPickBatch(batchInput.trim()); }}>
          <input className="ds-mono ds-focus-ring" aria-label="Batch ID to replay" placeholder="batch-id" value={batchInput} onChange={(e) => setBatchInput(e.target.value)} />
          <button type="submit" className="ds-btn-secondary ds-focus-ring" disabled={busy || batchInput.trim() === ''}>Load batch</button>
          {replay && <button type="button" className="ds-btn-primary ds-focus-ring" disabled={busy} onClick={() => props.onRunVerify(replay.batch_id)}>Run permutation check</button>}
        </form>
      </header>
      {replayState.status === 'INITIALIZING' && <div role="status" className="ds-skeleton-group"><p>{replayState.message}</p><div className="ds-skeleton-row" /></div>}
      {verifyState.status === 'PROCESSING' && <p role="status" className="ds-progress-line">{verifyState.message}</p>}
      {replayState.status === 'FAILURE' && (
        <div role="alert" className="ds-banner-danger">
          <strong>◆ {replayState.title} ({replayState.code})</strong>
          <p>{replayState.message} Correlation ID: {replayState.correlationId}</p>
          <div className="ds-actions">
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => props.onCopyDiagnostic(`${replayState.code}:${replayState.correlationId}`)}>Copy diagnostic summary</button>
            {replayState.retryable && <button type="button" className="ds-btn-primary ds-focus-ring" onClick={props.onRetry}>Retry request</button>}
          </div>
        </div>
      )}
      {replay && !replay.checksum_verified && (
        <div role="alert" className="ds-banner-danger">
          <strong>◆ Checksum mismatch detected</strong>
          <p>Variance delta is {formatRawMicros(replay.variance_delta_micros)}. Escalate before closing this period.</p>
          <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => props.onCopyDiagnostic(`CHECKSUM_MISMATCH:${replay.batch_id}`)}>Copy diagnostic summary</button>
        </div>
      )}
      {ruleMismatch && replay && (
        <aside role="status" className="ds-banner-warning">
          ▲ Replaying with rule version {replay.rule_version_id}. Current workspace uses {activeRuleVersionId}.
        </aside>
      )}
      {replayState.status === 'SUCCESS' && replayState.warning && <aside role="status" className="ds-banner-warning">▲ {replayState.warning}</aside>}
      {(replayState.status === 'IDLE' || (replayState.status === 'SUCCESS' && totalSteps === 0)) && (
        <div className="ds-empty-panel">
          <h2>{replayState.status === 'IDLE' ? 'Choose a batch to replay its ledger events' : 'No ledger events recorded yet'}</h2>
          <p>Enter a batch ID above to fold its immutable events step by step.</p>
        </div>
      )}
      {replay && totalSteps > 0 && currentStep && (
        <>
          {verifyData && (
            <aside role="status" className={verifyData.variance_delta_micros === '0' && verifyData.checksum_verified ? 'ds-banner-resolved' : 'ds-banner-danger'}>
              {verifyData.checksum_verified && verifyData.variance_delta_micros === '0'
                ? `✓ ${verifyData.permutations_checked} permutations checked — 0 micros variance across permutations`
                : `◆ Permutation check variance: ${formatRawMicros(verifyData.variance_delta_micros)}`}
            </aside>
          )}
          <div className="ds-actions" role="group" aria-label="Replay step controls">
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => jumpTo(0)} disabled={clampedIdx === 0}>|◀ First</button>
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => jumpTo(clampedIdx - 1)} disabled={clampedIdx === 0}>◀ Previous</button>
            <input type="range" className="ds-focus-ring" min={0} max={totalSteps - 1} value={clampedIdx} aria-label="Replay sequence scrubber" aria-valuetext={`Step ${clampedIdx + 1} of ${totalSteps}, sequence ${currentStep.sequence_num}`} onChange={(e) => jumpTo(Number.parseInt(e.target.value, 10))} />
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => jumpTo(clampedIdx + 1)} disabled={clampedIdx >= totalSteps - 1}>Next ▶</button>
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => jumpTo(totalSteps - 1)} disabled={clampedIdx >= totalSteps - 1}>Last ▶|</button>
          </div>
          <div className="ds-split-layout">
            <ol className="ds-queue-pane" aria-label="Event sequence timeline">
              {replay.steps.map((s, idx) => (
                <li key={s.sequence_num}>
                  <button type="button" className={idx === clampedIdx ? 'ds-queue-item ds-active ds-focus-ring' : 'ds-queue-item ds-focus-ring'} onClick={() => jumpTo(idx)}>
                    Seq {s.sequence_num} · {s.event.to_state} {s.checksum_matches ? '✓' : '◆'}
                  </button>
                </li>
              ))}
            </ol>
            <div className="ds-detail-pane">{renderStepDiff(currentStep)}</div>
          </div>
        </>
      )}
    </section>
  );
}
