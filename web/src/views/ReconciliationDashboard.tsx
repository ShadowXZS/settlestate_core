import type { AsyncState, Batch, BatchListResponse, BatchState, PeriodLockState } from '../types/ledger.ts';
import { formatMicrosAriaLabel, formatMicrosDelta, formatMicrosDisplay, parseMicros, sumMicros } from '../lib/micros.ts';

export interface ReconciliationDashboardProps {
  readonly state: AsyncState<BatchListResponse>;
  readonly periodKey: string;
  readonly periodLock: PeriodLockState;
  readonly exactMicros: boolean;
  readonly sandboxActive: boolean;
  readonly pendingApprovalsCount: number;
  readonly onRefresh: () => void;
  readonly onClearFilters: () => void;
  readonly onInspectBatch: (batchId: string) => void;
  readonly onOpenSandbox: () => void;
  readonly onCopyId: (value: string) => void;
}

const STATE_GLYPH: Readonly<Record<BatchState, string>> = {
  INGESTED: '○', MATCHED: '●', VARIANCE_HOLD: '▲', DISPUTED: '◆', RESOLVED: '✓',
};
const LOCK_GLYPH: Readonly<Record<PeriodLockState, string>> = {
  OPEN: '○', SOFT: '▲', HARD: '■',
};

function computeKpis(items: ReadonlyArray<Batch>, pendingCount: number) {
  const currency = items[0]?.currency ?? 'USD';
  const gross = sumMicros(items.map((b) => b.gross_micros));
  const net = sumMicros(items.map((b) => b.net_micros));
  const variance = sumMicros(items.map((b) => b.variance_micros));
  const holds = items.filter((b) => b.state === 'VARIANCE_HOLD' || b.state === 'DISPUTED').length;
  return {
    currency, gross: gross.ok ? gross.value : '0', net: net.ok ? net.value : '0',
    variance: variance.ok ? variance.value : '0', actionRequired: holds + pendingCount,
  };
}

function renderBatchRow(b: Batch, exact: boolean, onInspect: (id: string) => void) {
  const varParsed = parseMicros(b.variance_micros);
  const isZero = varParsed.ok && varParsed.value === 0n;
  return (
    <tr key={b.batch_id} data-state={b.state} className="ds-row">
      <th scope="row" className="ds-sticky-col ds-mono">{b.batch_id}</th>
      <td>{b.psp_source}</td><td className="ds-mono">{b.period_key}</td>
      <td><span className="ds-badge" data-fsm={b.state}>{STATE_GLYPH[b.state]} {b.state}</span></td>
      <td><span className="ds-tag" data-cause={b.root_cause_tag}>{b.root_cause_tag}</span></td>
      <td className="ds-num" aria-label={formatMicrosAriaLabel(b.net_micros, b.currency)}>{formatMicrosDisplay(b.net_micros, b.currency, exact)}</td>
      <td className={isZero ? 'ds-num ds-accent-text' : 'ds-num ds-warning-text'}>{isZero ? '● 0 micros' : formatMicrosDelta(b.variance_micros, b.currency, exact)}</td>
      <td className="ds-mono">{b.rule_version_id}</td>
      <td><button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => onInspect(b.batch_id)}>Inspect</button></td>
    </tr>
  );
}

function renderKpiAndTable(data: BatchListResponse, exact: boolean, pending: number, onInspect: (id: string) => void) {
  const k = computeKpis(data.items, pending);
  const varZero = k.variance === '0';
  return (
    <>
      <section aria-label="Settlement summary" className="ds-kpi-grid">
        <article className="ds-card"><span className="ds-label">Total Gross</span><strong className="ds-kpi-value">{formatMicrosDisplay(k.gross, k.currency, exact)}</strong></article>
        <article className="ds-card"><span className="ds-label">Total Net</span><strong className="ds-kpi-value">{formatMicrosDisplay(k.net, k.currency, exact)}</strong></article>
        <article className="ds-card"><span className="ds-label">Open Variance</span><strong className={varZero ? 'ds-kpi-value ds-accent-text' : 'ds-kpi-value ds-warning-text'}>{varZero ? '● 0 micros' : formatMicrosDelta(k.variance, k.currency, exact)}</strong></article>
        <article className="ds-card"><span className="ds-label">Action Required</span><strong className="ds-kpi-value">{String(k.actionRequired)}</strong></article>
      </section>
      <div className="ds-table-wrap">
        <table className="ds-table">
          <caption className="ds-sr-only">Settlement batches for active workspace</caption>
          <thead><tr>
            <th scope="col" className="ds-sticky-col">Batch ID</th><th scope="col">PSP / Source</th><th scope="col">Period</th>
            <th scope="col">FSM State</th><th scope="col">Root Cause</th><th scope="col" className="ds-num">Net</th>
            <th scope="col" className="ds-num">Variance</th><th scope="col">Rule Version</th><th scope="col">Actions</th>
          </tr></thead>
          <tbody>{data.items.map((b) => renderBatchRow(b, exact, onInspect))}</tbody>
        </table>
      </div>
    </>
  );
}

export function ReconciliationDashboard(props: ReconciliationDashboardProps) {
  const { state, periodKey, periodLock, exactMicros, sandboxActive, pendingApprovalsCount } = props;
  const activeData = state.status === 'SUCCESS' ? state.data : state.status === 'PROCESSING' || state.status === 'FAILURE' ? state.previous : undefined;
  const busy = state.status === 'INITIALIZING' || state.status === 'PROCESSING';
  const hasPartial = periodLock === 'SOFT' || sandboxActive || (state.status === 'SUCCESS' && (state.warning !== undefined || state.data.total > state.data.items.length));

  return (
    <section aria-label="Reconciliation Dashboard" aria-busy={busy} className="ds-view ds-motion-safe">
      <header className="ds-view-header">
        <div>
          <h1 className="ds-page-title">Reconciliation Dashboard</h1>
          <p className="ds-caption">Period {periodKey} · <span className="ds-badge" data-lock={periodLock}>{LOCK_GLYPH[periodLock]} {periodLock}</span></p>
        </div>
        <button type="button" className="ds-btn-primary ds-focus-ring" disabled={busy} onClick={props.onRefresh}>{busy ? 'Refreshing…' : 'Refresh batches'}</button>
      </header>
      {sandboxActive && <aside role="status" className="ds-banner-warning">▲ Sandbox Mode — Synthetic dataset only. Changes never affect live tenants.</aside>}
      {hasPartial && state.status === 'SUCCESS' && (
        <aside role="status" className="ds-banner-warning">
          ▲ {state.warning ?? (periodLock === 'SOFT'
            ? `Period ${periodKey} is in SOFT lock. Changes may require additional approval.`
            : `Showing first ${state.data.items.length} of ${state.data.total} batches. Filter by state or period to narrow results.`)}
        </aside>
      )}
      {state.status === 'FAILURE' && (
        <div role="alert" className="ds-banner-danger">
          <strong>◆ {state.title} ({state.code})</strong>
          <p>{state.message} Correlation ID: <code className="ds-mono">{state.correlationId}</code></p>
          <div className="ds-actions">
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => props.onCopyId(state.correlationId)}>Copy correlation ID</button>
            {state.retryable && <button type="button" className="ds-btn-primary ds-focus-ring" onClick={props.onRefresh}>Retry request</button>}
          </div>
        </div>
      )}
      {state.status === 'INITIALIZING' && (
        <div role="status" aria-live="polite" className="ds-skeleton-group"><p>{state.message}</p><div className="ds-skeleton-row" /><div className="ds-skeleton-row" /></div>
      )}
      {(state.status === 'IDLE' || (state.status === 'SUCCESS' && state.data.items.length === 0)) && (
        <div className="ds-empty-panel">
          <h2>No batches match this view</h2>
          <p>No settlement batches were found for period {periodKey} with the current filters.</p>
          <div className="ds-actions">
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={props.onClearFilters}>Clear filters</button>
            <button type="button" className="ds-btn-primary ds-focus-ring" onClick={props.onOpenSandbox}>Open Sandbox Mode</button>
          </div>
        </div>
      )}
      {activeData && activeData.items.length > 0 && (
        <div className={state.status === 'FAILURE' ? 'ds-snapshot-dim' : ''}>
          {state.status === 'PROCESSING' && <p role="status" aria-live="polite" className="ds-progress-line">{state.message}</p>}
          {state.status === 'FAILURE' && <p className="ds-caption">Showing last saved snapshot.</p>}
          {renderKpiAndTable(activeData, exactMicros, pendingApprovalsCount, props.onInspectBatch)}
        </div>
      )}
    </section>
  );
}
