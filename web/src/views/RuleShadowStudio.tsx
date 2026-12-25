import { useState } from 'react';
import type { AsyncState, RuleConfig, ShadowRunRequest, ShadowRunResponse } from '../types/ledger.ts';
import { formatMicrosDelta, formatMicrosDisplay, parseMicros } from '../lib/micros.ts';

export interface RuleShadowStudioProps {
  readonly rulesState: AsyncState<ReadonlyArray<RuleConfig>>;
  readonly shadowState: AsyncState<ShadowRunResponse>;
  readonly shadowReplayEnabled: boolean;
  readonly onRefreshRules: () => void;
  readonly onRunShadow: (req: ShadowRunRequest) => void;
  readonly onCopyId: (value: string) => void;
}

function validateNonNegativeMicros(raw: string): string | null {
  const parsed = parseMicros(raw);
  if (!parsed.ok) return parsed.message;
  return parsed.value < 0n ? 'Value must be 0 or greater in whole micros.' : null;
}

function renderRuleRow(rule: RuleConfig) {
  return (
    <tr key={rule.rule_version_id}>
      <th scope="row" className="ds-mono">{rule.rule_version_id}</th>
      <td>{rule.psp_source}</td>
      <td className="ds-mono">{rule.currency}</td>
      <td className="ds-num">{formatMicrosDisplay(rule.tolerance_micros, rule.currency, true)}</td>
      <td className="ds-num">{formatMicrosDisplay(rule.approval_threshold_micros, rule.currency, true)}</td>
      <td className="ds-mono">{rule.cutoff_time_local} {rule.cutoff_timezone}</td>
      <td><span className="ds-badge">{rule.is_active ? '● Active' : '○ Historical'}</span></td>
    </tr>
  );
}

export function RuleShadowStudio(props: RuleShadowStudioProps) {
  const { rulesState, shadowState, shadowReplayEnabled } = props;
  const rules = rulesState.status === 'SUCCESS' ? rulesState.data : rulesState.status === 'PROCESSING' || rulesState.status === 'FAILURE' ? rulesState.previous : undefined;
  const activeRule = rules?.find((r) => r.is_active) ?? rules?.[0];

  const [tolerance, setTolerance] = useState('0');
  const [threshold, setThreshold] = useState('100000000');
  const [cutoffTime, setCutoffTime] = useState('23:59');
  const [cutoffTz, setCutoffTz] = useState('UTC');

  const tolError = validateNonNegativeMicros(tolerance);
  const thrError = validateNonNegativeMicros(threshold);
  const busy = rulesState.status === 'INITIALIZING' || shadowState.status === 'PROCESSING';
  const canRun = shadowReplayEnabled && !busy && activeRule !== undefined && tolError === null && thrError === null;

  function triggerShadow() {
    if (!canRun || !activeRule) return;
    props.onRunShadow({
      base_rule_version_id: activeRule.rule_version_id, tolerance_micros: tolerance,
      approval_threshold_micros: threshold, cutoff_time_local: cutoffTime, cutoff_timezone: cutoffTz,
    });
  }

  return (
    <section aria-label="Rule Config and Shadow-Test Studio" aria-busy={busy} className="ds-view ds-motion-safe">
      <header className="ds-view-header">
        <div><h1 className="ds-page-title">Rules &amp; Shadow-Test Studio</h1><p className="ds-caption">Simulation only — no ledger writes</p></div>
        <button type="button" className="ds-btn-secondary ds-focus-ring" disabled={busy} onClick={props.onRefreshRules}>Refresh rules</button>
      </header>
      {!shadowReplayEnabled && (
        <aside role="status" className="ds-banner-warning">
          ▲ Shadow Replay is turned off (FEATURE_FLAG_SHADOW_REPLAY=false). You can inspect saved rule versions, but draft simulations are disabled.
        </aside>
      )}
      {rulesState.status === 'SUCCESS' && rulesState.warning && <aside role="status" className="ds-banner-warning">▲ {rulesState.warning}</aside>}
      {rulesState.status === 'FAILURE' && (
        <div role="alert" className="ds-banner-danger"><strong>◆ {rulesState.title} ({rulesState.code})</strong><p>{rulesState.message}</p>
          <button type="button" className="ds-btn-secondary ds-focus-ring" onClick={() => props.onCopyId(rulesState.correlationId)}>Copy correlation ID</button>
          {rulesState.retryable && <button type="button" className="ds-btn-primary ds-focus-ring" onClick={props.onRefreshRules}>Retry request</button>}</div>
      )}
      {rulesState.status === 'INITIALIZING' && <div role="status" className="ds-skeleton-group"><p>{rulesState.message}</p><div className="ds-skeleton-row" /></div>}
      {(rulesState.status === 'IDLE' || (rulesState.status === 'SUCCESS' && rulesState.data.length === 0)) && (
        <div className="ds-empty-panel"><h2>No rule versions configured yet</h2><p>Saved immutable rule versions will appear here for inspection and dry-run comparison.</p></div>
      )}
      {rules && rules.length > 0 && (
        <div className="ds-table-wrap">
          <table className="ds-table">
            <caption className="ds-sr-only">Immutable rule configuration versions</caption>
            <thead><tr><th scope="col">Version</th><th scope="col">PSP</th><th scope="col">Currency</th><th scope="col" className="ds-num">Tolerance</th><th scope="col" className="ds-num">Approval Threshold</th><th scope="col">Cutoff</th><th scope="col">Status</th></tr></thead>
            <tbody>{rules.map(renderRuleRow)}</tbody>
          </table>
        </div>
      )}
      <div className="ds-card">
        <h2 className="ds-section-title">Draft Shadow Test (Read-Only)</h2>
        <div className="ds-form-grid">
          <label className="ds-field">Tolerance (micros)
            <input className="ds-mono ds-focus-ring" value={tolerance} onChange={(e) => setTolerance(e.target.value)} aria-invalid={tolError !== null} />
            {tolError && <span className="ds-danger-text">{tolError}</span>}</label>
          <label className="ds-field">Approval threshold (micros)
            <input className="ds-mono ds-focus-ring" value={threshold} onChange={(e) => setThreshold(e.target.value)} aria-invalid={thrError !== null} />
            {thrError && <span className="ds-danger-text">{thrError}</span>}</label>
          <label className="ds-field">Cutoff time (HH:MM)
            <input className="ds-mono ds-focus-ring" value={cutoffTime} onChange={(e) => setCutoffTime(e.target.value)} /></label>
          <label className="ds-field">Timezone
            <input className="ds-mono ds-focus-ring" value={cutoffTz} onChange={(e) => setCutoffTz(e.target.value)} /></label>
        </div>
        <button type="button" className="ds-btn-primary ds-focus-ring" disabled={!canRun} onClick={triggerShadow}>
          {shadowState.status === 'PROCESSING' ? 'Comparing draft rule…' : 'Run shadow test'}
        </button>
        {shadowState.status === 'IDLE' && <p className="ds-caption">Edit a draft tolerance or cut-off window and select Run shadow test to compare outcomes.</p>}
        {shadowState.status === 'PROCESSING' && <p role="status" className="ds-progress-line">{shadowState.message}</p>}
        {shadowState.status === 'FAILURE' && (
          <div role="alert" className="ds-banner-danger"><strong>◆ {shadowState.title} ({shadowState.code})</strong><p>{shadowState.message}</p>
            <button type="button" className="ds-btn-primary ds-focus-ring" disabled={!canRun} onClick={triggerShadow}>Retry shadow test</button></div>
        )}
        {shadowState.status === 'SUCCESS' && (
          <div>
            <p className="ds-resolved-text">✓ Evaluated {shadowState.data.batches_evaluated} batches · {shadowState.data.state_flips} state flips · {shadowState.data.ledger_writes} ledger writes</p>
            {shadowState.data.diffs.length > 0 && (
              <ul className="ds-stack">{shadowState.data.diffs.map((d) => (
                <li key={d.batch_id} className="ds-diff-row"><span className="ds-mono">{d.batch_id}</span><span>{d.current_state} → {d.simulated_state}</span><span className="ds-num">{formatMicrosDelta(d.variance_micros, undefined, true)}</span></li>
              ))}</ul>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
