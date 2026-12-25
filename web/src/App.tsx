import { useEffect, useState } from 'react';
import { createIdleState, transitionAsyncState } from './types/ledger.ts';
import type {
  ApprovalListResponse, AsyncState, AuditLogListResponse, Batch, BatchListResponse,
  PendingApproval, ReplayResponse, ReplayVerificationResult, RuleConfig, SandboxStatus,
  ShadowRunResponse, TransitionResponse,
} from './types/ledger.ts';
import {
  SANDBOX_ACTIVE_ACTOR_ID, SANDBOX_APPROVAL_THRESHOLD_MICROS, SANDBOX_PERIOD_KEY,
  SANDBOX_RULE_VERSION_ID, createSandboxDataset,
} from './fixtures/sandboxDataset.ts';
import type { SandboxDataset } from './fixtures/sandboxDataset.ts';
import { ReconciliationDashboard } from './views/ReconciliationDashboard.tsx';
import { VarianceWorkbench } from './views/VarianceWorkbench.tsx';
import { ApprovalInbox } from './views/ApprovalInbox.tsx';
import { ReplayInspector } from './views/ReplayInspector.tsx';
import { RuleShadowStudio } from './views/RuleShadowStudio.tsx';
import { AuditSandboxView } from './views/AuditSandboxView.tsx';

export type ShellRoute = 'dashboard' | 'disputes' | 'approvals' | 'replay' | 'rules' | 'audit';
export type ThemeMode = 'dark' | 'light';
export const SHELL_ROUTES: ReadonlyArray<{ readonly id: ShellRoute; readonly label: string }> = [
  { id: 'dashboard', label: 'Reconciliation' }, { id: 'disputes', label: 'Disputes' },
  { id: 'approvals', label: 'Approvals' }, { id: 'replay', label: 'Replay Inspector' },
  { id: 'rules', label: 'Rules & Shadow Test' }, { id: 'audit', label: 'Audit & Sandbox' },
];
export interface ShellAsyncSlices {
  readonly batches: AsyncState<BatchListResponse>; readonly selectedBatch: AsyncState<Batch>;
  readonly transition: AsyncState<TransitionResponse>; readonly approvals: AsyncState<ApprovalListResponse>;
  readonly decision: AsyncState<PendingApproval>; readonly replay: AsyncState<ReplayResponse>;
  readonly verify: AsyncState<ReplayVerificationResult>; readonly rules: AsyncState<ReadonlyArray<RuleConfig>>;
  readonly shadow: AsyncState<ShadowRunResponse>; readonly audit: AsyncState<AuditLogListResponse>;
  readonly sandbox: AsyncState<SandboxStatus>;
}
export function createEmptySlices(): ShellAsyncSlices {
  return {
    batches: createIdleState(), selectedBatch: createIdleState(), transition: createIdleState(),
    approvals: createIdleState(), decision: createIdleState(), replay: createIdleState(),
    verify: createIdleState(), rules: createIdleState(), shadow: createIdleState(),
    audit: createIdleState(), sandbox: createIdleState(),
  };
}
export function resolveSlice<TData>(prev: AsyncState<TData>, msg: string, data: TData): AsyncState<TData> {
  const busy = transitionAsyncState(prev, { type: 'START', message: msg });
  return transitionAsyncState(busy, { type: 'RESOLVE', data });
}
export function applySandboxDataset(prev: ShellAsyncSlices, ds: SandboxDataset): ShellAsyncSlices {
  const firstHold = ds.batches.items.find((b) => b.state === 'VARIANCE_HOLD') ?? ds.batches.items[0];
  const replay = ds.replays['sbx-batch-1002'];
  return {
    batches: resolveSlice(prev.batches, 'Loading synthetic batches…', ds.batches),
    selectedBatch: firstHold ? resolveSlice(prev.selectedBatch, 'Loading batch…', firstHold) : createIdleState(),
    transition: createIdleState(),
    approvals: resolveSlice(prev.approvals, 'Loading approvals…', ds.approvals),
    decision: createIdleState(),
    replay: replay ? resolveSlice(prev.replay, 'Loading replay…', replay) : createIdleState(),
    verify: replay?.permutation_result ? resolveSlice(prev.verify, 'Verifying permutations…', replay.permutation_result) : createIdleState(),
    rules: resolveSlice(prev.rules, 'Loading rules…', ds.rules),
    shadow: resolveSlice(prev.shadow, 'Loading simulation…', ds.shadowPreview),
    audit: resolveSlice(prev.audit, 'Loading audit trail…', ds.auditLogs),
    sandbox: resolveSlice(prev.sandbox, 'Entering Sandbox Mode…', ds.status),
  };
}
function copyText(value: string): void {
  if (typeof navigator !== 'undefined' && navigator.clipboard) { void navigator.clipboard.writeText(value); }
}
interface ViewHostProps {
  readonly route: ShellRoute; readonly exactMicros: boolean; readonly sandboxActive: boolean;
  readonly slices: ShellAsyncSlices; readonly dataset: SandboxDataset | null;
  readonly disputeQueue: ReadonlyArray<Batch>; readonly pendingCount: number;
  readonly onRoute: (r: ShellRoute) => void; readonly onLoadSandbox: () => void;
  readonly onSelectBatch: (id: string) => void; readonly onOpenReplay: (id: string) => void;
  readonly onExitSandbox: () => void; readonly onUpdateSlices: (fn: (p: ShellAsyncSlices) => ShellAsyncSlices) => void;
}
function renderActiveView(p: ViewHostProps) {
  const { slices, dataset, exactMicros, sandboxActive, disputeQueue, pendingCount } = p;
  if (p.route === 'dashboard') return <ReconciliationDashboard state={slices.batches} periodKey={SANDBOX_PERIOD_KEY} periodLock="OPEN" exactMicros={exactMicros} sandboxActive={sandboxActive} pendingApprovalsCount={pendingCount} onRefresh={p.onLoadSandbox} onClearFilters={() => p.onRoute('dashboard')} onInspectBatch={p.onSelectBatch} onOpenSandbox={p.onLoadSandbox} onCopyId={copyText} />;
  if (p.route === 'disputes') return <VarianceWorkbench batchState={slices.selectedBatch} transitionState={slices.transition} queue={disputeQueue} periodLock="OPEN" exactMicros={exactMicros} approvalThresholdMicros={SANDBOX_APPROVAL_THRESHOLD_MICROS} onSelectBatch={p.onSelectBatch} onRequestTransition={(_, req) => p.onUpdateSlices((s) => ({ ...s, transition: transitionAsyncState(transitionAsyncState(s.transition, { type: 'START', message: `Recording ${req.target_state}…`, idempotencyKey: req.idempotency_key }), { type: 'FAIL', code: 'VALIDATION_ERROR', title: 'Sandbox read-only preview', message: 'Connect the live backend API to persist transitions.', retryable: false, correlationId: req.idempotency_key }) }))} onBackToDashboard={() => p.onRoute('dashboard')} onOpenReplay={p.onOpenReplay} />;
  if (p.route === 'approvals') return <ApprovalInbox queueState={slices.approvals} decisionState={slices.decision} currentActorId={SANDBOX_ACTIVE_ACTOR_ID} makerCheckerEnabled onRefresh={p.onLoadSandbox} onSubmitDecision={(_, req) => p.onUpdateSlices((s) => ({ ...s, decision: transitionAsyncState(transitionAsyncState(s.decision, { type: 'START', message: 'Submitting decision…', idempotencyKey: req.idempotency_key }), { type: 'FAIL', code: 'VALIDATION_ERROR', title: 'Sandbox read-only preview', message: 'Approval decisions require the live backend API.', retryable: false, correlationId: req.idempotency_key }) }))} onCopyId={copyText} />;
  if (p.route === 'replay') return <ReplayInspector replayState={slices.replay} verifyState={slices.verify} activeRuleVersionId={SANDBOX_RULE_VERSION_ID} onPickBatch={p.onOpenReplay} onRunVerify={() => { const res = dataset?.replays['sbx-batch-1002']?.permutation_result; if (res) p.onUpdateSlices((s) => ({ ...s, verify: resolveSlice(s.verify, 'Checking permutations…', res) })); }} onRetry={p.onLoadSandbox} onCopyDiagnostic={copyText} />;
  if (p.route === 'rules') return <RuleShadowStudio rulesState={slices.rules} shadowState={slices.shadow} shadowReplayEnabled onRefreshRules={p.onLoadSandbox} onRunShadow={() => { if (dataset) p.onUpdateSlices((s) => ({ ...s, shadow: resolveSlice(s.shadow, 'Comparing draft rule…', dataset.shadowPreview) })); }} onCopyId={copyText} />;
  return <AuditSandboxView auditState={slices.audit} sandboxState={slices.sandbox} onRefresh={p.onLoadSandbox} onClearFilters={() => p.onRoute('audit')} onResetSandbox={p.onLoadSandbox} onExitSandbox={p.onExitSandbox} onCopyId={copyText} />;
}
function failMissingReplay(prev: AsyncState<ReplayResponse>, batchId: string): AsyncState<ReplayResponse> {
  return transitionAsyncState(
    transitionAsyncState(prev, { type: 'START', message: 'Loading replay…' }),
    { type: 'FAIL', code: 'TENANT_NOT_FOUND', title: 'Batch not found', message: `No replay fixture exists for ${batchId}.`, retryable: false, correlationId: `corr-rpl-${batchId}` },
  );
}
export function App() {
  const [route, setRoute] = useState<ShellRoute>('dashboard');
  const [theme, setTheme] = useState<ThemeMode>('dark');
  const [exactMicros, setExactMicros] = useState(false);
  const [slices, setSlices] = useState<ShellAsyncSlices>(() => createEmptySlices());
  const [dataset, setDataset] = useState<SandboxDataset | null>(null);
  useEffect(() => { document.documentElement.dataset.theme = theme; }, [theme]);
  const batchItems = slices.batches.status === 'SUCCESS' ? slices.batches.data.items : [];
  const disputeQueue = batchItems.filter((b) => b.state === 'VARIANCE_HOLD' || b.state === 'DISPUTED');
  const pendingCount = slices.approvals.status === 'SUCCESS' ? slices.approvals.data.items.filter((a) => a.status === 'PENDING').length : 0;
  const sandboxActive = slices.sandbox.status === 'SUCCESS' && slices.sandbox.data.active_mode === 'SANDBOX';
  const loadSandbox = () => { const next = createSandboxDataset('sandbox'); setDataset(next); setSlices((prev) => applySandboxDataset(prev, next)); };
  const selectBatch = (id: string) => { const found = batchItems.find((b) => b.batch_id === id); if (!found) return; setSlices((p) => ({ ...p, selectedBatch: resolveSlice(p.selectedBatch, 'Loading batch…', found) })); setRoute('disputes'); };
  const openReplay = (id: string) => { const found = dataset?.replays[id]; setSlices((p) => ({ ...p, replay: found ? resolveSlice(p.replay, 'Folding events…', found) : failMissingReplay(p.replay, id) })); setRoute('replay'); };
  const exitSandbox = () => { setDataset(null); setSlices(createEmptySlices()); };
  return (
    <div className="ss-shell" data-theme={theme}>
      <a href="#main-content" className="ss-skip-link ds-focus-ring">Skip to main content</a>
      <header className="ss-topbar">
        <a href="#main-content" className="ss-brand ds-focus-ring" onClick={(e) => { e.preventDefault(); setRoute('dashboard'); }}>
          <span className="ss-logo-plate"><img src="/logo.png" alt="SettleState Core" className="ss-logo-img" /></span>
          <span>SettleState Core</span>
        </a>
        <div className="ds-actions">
          {sandboxActive && <span className="ds-badge ds-warning-text">▲ Sandbox Mode</span>}
          <button type="button" className="ds-btn-secondary ds-focus-ring" aria-pressed={exactMicros} onClick={() => setExactMicros((v) => !v)}>Exact micros</button>
          <button type="button" className="ds-btn-secondary ds-focus-ring" aria-label="Switch color theme" onClick={() => setTheme((t) => (t === 'dark' ? 'light' : 'dark'))}>{theme === 'dark' ? 'Light theme' : 'Dark theme'}</button>
          <button type="button" className="ds-btn-primary ds-focus-ring" onClick={loadSandbox}>{sandboxActive ? 'Reset sandbox' : 'Load sandbox'}</button>
        </div>
      </header>
      <div className="ss-body">
        <nav id="primary-nav" aria-label="Primary navigation" className="ss-sidebar">
          <ul className="ss-nav-list">
            {SHELL_ROUTES.map((item) => (
              <li key={item.id}>
                <button type="button" className="ss-nav-btn ds-focus-ring" aria-current={route === item.id ? 'page' : undefined} onClick={() => setRoute(item.id)}>
                  <span>{item.label}</span>
                  {item.id === 'disputes' && disputeQueue.length > 0 && <span className="ds-badge">{disputeQueue.length}</span>}
                  {item.id === 'approvals' && pendingCount > 0 && <span className="ds-badge">{pendingCount}</span>}
                </button>
              </li>
            ))}
          </ul>
        </nav>
        <main id="main-content" tabIndex={-1} className="ss-main">{renderActiveView({ route, exactMicros, sandboxActive, slices, dataset, disputeQueue, pendingCount, onRoute: setRoute, onLoadSandbox: loadSandbox, onSelectBatch: selectBatch, onOpenReplay: openReplay, onExitSandbox: exitSandbox, onUpdateSlices: setSlices })}</main>
      </div>
      <footer className="ss-footer"><span>SettleState Core · Local-first shell</span><span>Actor: {SANDBOX_ACTIVE_ACTOR_ID} · Period: {SANDBOX_PERIOD_KEY}</span></footer>
    </div>
  );
}
