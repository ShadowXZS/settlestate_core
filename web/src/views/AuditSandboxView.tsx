import { useState } from 'react';
import type { AsyncState, AuditLogEntry, AuditLogListResponse, SandboxStatus } from '../types/ledger.ts';

export interface AuditSandboxViewProps {
  readonly auditState: AsyncState<AuditLogListResponse>;
  readonly sandboxState: AsyncState<SandboxStatus>;
  readonly onRefresh: () => void;
  readonly onClearFilters: () => void;
  readonly onResetSandbox: () => void;
  readonly onExitSandbox: () => void;
  readonly onCopyId: (value: string) => void;
}

function renderAuditRow(entry: AuditLogEntry, chainVerified: boolean, onCopyId: (v: string) => void) {
  return (
    <tr key={entry.audit_id}>
      <td className="ds-mono">{entry.recorded_at}</td>
      <td>{entry.actor_id} <span className="ds-caption">({entry.actor_role})</span></td>
      <td>{entry.action} {entry.from_state && entry.to_state ? `(${entry.from_state} → ${entry.to_state})` : ''}</td>
      <td className="ds-mono">{entry.batch_id ?? '—'}</td>
      <td className="ds-mono">{entry.period_key ?? '—'}</td>
      <td className="ds-mono">{entry.reason_code ?? '—'}</td>
      <td><span className={chainVerified ? 'ds-resolved-text' : 'ds-danger-text'}>{chainVerified ? '✓ Verified' : '◆ Mismatch'}</span></td>
      <td>
        <button type="button" className="ds-btn-ghost ds-mono ds-focus-ring" onClick={() => onCopyId(entry.correlation_id)}>
          {entry.correlation_id.slice(0, 12)}
        </button>
      </td>
    </tr>
  );
}

export function AuditSandboxView(props: AuditSandboxViewProps) {
  const { auditState, sandboxState } = props;
  const [confirmResetOpen, setConfirmResetOpen] = useState(false);
  const auditData = auditState.status === 'SUCCESS' ? auditState.data : auditState.status === 'PROCESSING' || auditState.status === 'FAILURE' ? auditState.previous : undefined;
  const sandbox = sandboxState.status === 'SUCCESS' ? sandboxState.data : sandboxState.status === 'PROCESSING' || sandboxState.status === 'FAILURE' ? sandboxState.previous : undefined;
  const busy = auditState.status === 'INITIALIZING' || auditState.status === 'PROCESSING' || sandboxState.status === 'PROCESSING';

  return (
    <section aria-label="Audit Trail and Sandbox Mode" aria-busy={busy} className="ds-view ds-motion-safe">
      <header className="ds-view-header">
        <div>
          <h1 className="ds-page-title">Audit Trail &amp; Sandbox</h1>
          <span className="ds-badge">Append-only audit log</span>
        </div>
        <button type="button" className="ds-btn-secondary ds-focus-ring" disabled={busy} onClick={props.onRefresh}>Refresh audit log</button>
      </header>
      {sandbox?.active_mode === 'SANDBOX' && (
        <aside role="status" className="ds-banner-warning">
          <span>▲ Sandbox Mode active — synthetic dataset loaded. Changes never affect live records.</span>
          <div className="ds-actions">
            <button type="button" className="ds-btn-secondary ds-focus-ring" disabled={busy} onClick={() => setConfirmResetOpen(true)}>Reset sandbox data</button>
            <button type="button" className="ds-btn-secondary ds-focus-ring" disabled={busy} onClick={props.onExitSandbox}>Exit sandbox</button>
          </div>
        </aside>
      )}
      {auditData && !auditData.chain_verified && (
        <div role="alert" className="ds-banner-danger">
          <strong>◆ Audit record mismatch detected</strong>
          <p>Do not close the current period until this hash chain divergence is investigated.</p>
        </div>
      )}
      {auditState.status === 'SUCCESS' && auditState.warning && <aside role="status" className="ds-banner-warning">▲ {auditState.warning}</aside>}
      {auditState.status === 'FAILURE' && (
        <div role="alert" className="ds-banner-danger">
          <strong>◆ {auditState.title} ({auditState.code})</strong>
          <p>{auditState.message} Correlation ID: {auditState.correlationId}</p>
          <div className="ds-actions">
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => props.onCopyId(auditState.correlationId)}>Copy correlation ID</button>
            {auditState.retryable && <button type="button" className="ds-btn-primary ds-focus-ring" onClick={props.onRefresh}>Retry request</button>}
          </div>
        </div>
      )}
      {sandboxState.status === 'FAILURE' && (
        <div role="alert" className="ds-banner-danger"><strong>◆ {sandboxState.title} ({sandboxState.code})</strong><p>{sandboxState.message}</p></div>
      )}
      {auditState.status === 'INITIALIZING' && <div role="status" className="ds-skeleton-group"><p>{auditState.message}</p><div className="ds-skeleton-row" /></div>}
      {(auditState.status === 'IDLE' || (auditState.status === 'SUCCESS' && auditState.data.items.length === 0)) && (
        <div className="ds-empty-panel">
          <h2>No audit entries match these filters</h2>
          <p>Ledger actions and approval decisions appear here automatically.</p>
          <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={props.onClearFilters}>Clear filters</button>
        </div>
      )}
      {auditData && auditData.items.length > 0 && (
        <div className="ds-table-wrap">
          <table className="ds-table">
            <caption className="ds-sr-only">Append-only audit trail entries</caption>
            <thead><tr><th scope="col">Recorded (UTC)</th><th scope="col">Actor</th><th scope="col">Action</th><th scope="col">Batch ID</th><th scope="col">Period</th><th scope="col">Reason Code</th><th scope="col">Chain</th><th scope="col">Correlation ID</th></tr></thead>
            <tbody>{auditData.items.map((entry) => renderAuditRow(entry, auditData.chain_verified, props.onCopyId))}</tbody>
          </table>
        </div>
      )}
      <article className="ds-card">
        <h2 className="ds-section-title">Sandbox Controls</h2>
        {sandbox && !sandbox.sandbox_enabled ? (
          <p className="ds-caption">Sandbox Mode is disabled in this environment.</p>
        ) : (
          <p className="ds-caption">Mode: {sandbox?.active_mode ?? 'LIVE'} · Tenant: {sandbox?.tenant_id ?? 'default'}</p>
        )}
        {sandboxState.status === 'PROCESSING' && <p role="status" className="ds-progress-line">{sandboxState.message}</p>}
      </article>
      {confirmResetOpen && (
        <div role="dialog" aria-modal="true" aria-labelledby="sandbox-reset-title" className="ds-modal">
          <h2 id="sandbox-reset-title">Reset sandbox data</h2>
          <p>Reset synthetic batches, approvals, and audit records to their starting state? Live tenants are not affected.</p>
          <div className="ds-actions">
            <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => setConfirmResetOpen(false)}>Cancel</button>
            <button type="button" className="ds-btn-danger ds-focus-ring" onClick={() => { setConfirmResetOpen(false); props.onResetSandbox(); }}>Reset sandbox data</button>
          </div>
        </div>
      )}
    </section>
  );
}
