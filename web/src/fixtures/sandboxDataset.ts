import type {
  AccountingPeriod, ApprovalListResponse, AuditLogListResponse, Batch, BatchListResponse,
  LedgerDeltas, LedgerEvent, PendingApproval, ReplayResponse, ReplayStep,
  RuleConfig, SandboxStatus, ShadowRunResponse,
} from '../types/ledger.ts';
import { ZERO_DELTAS } from '../types/ledger.ts';
import { addMicros, computeNetMicros, computeVarianceMicros } from '../lib/micros.ts';

export const SANDBOX_TENANT_ID = 'tenant-sandbox-demo';
export const SANDBOX_ACTIVE_ACTOR_ID = 'actor-maker-01';
export const SANDBOX_PERIOD_KEY = '2026-12';
export const SANDBOX_RULE_VERSION_ID = 'rule-v2';
export const SANDBOX_APPROVAL_THRESHOLD_MICROS = '50000000';
const BASE_TS = '2026-12-20T09:00:00Z';

export interface SandboxDataset {
  readonly status: SandboxStatus;
  readonly batches: BatchListResponse;
  readonly approvals: ApprovalListResponse;
  readonly rules: ReadonlyArray<RuleConfig>;
  readonly periods: ReadonlyArray<AccountingPeriod>;
  readonly replays: Readonly<Record<string, ReplayResponse>>;
  readonly shadowPreview: ShadowRunResponse;
  readonly auditLogs: AuditLogListResponse;
}

export function assertNonProductionEnvironment(runtimeEnv: string): void {
  const normalized = runtimeEnv.trim().toLowerCase();
  if (normalized === 'prod' || normalized === 'production') {
    throw new Error('Sandbox fixtures cannot run in production environments.');
  }
}

function mustAdd(left: string, right: string): string {
  const result = addMicros(left, right);
  if (!result.ok) throw new Error(result.message);
  return result.value;
}

function applyDeltas(before: LedgerDeltas, delta: LedgerDeltas): LedgerDeltas {
  return {
    gross_micros: mustAdd(before.gross_micros, delta.gross_micros),
    fee_micros: mustAdd(before.fee_micros, delta.fee_micros),
    refund_micros: mustAdd(before.refund_micros, delta.refund_micros),
    chargeback_micros: mustAdd(before.chargeback_micros, delta.chargeback_micros),
    reserve_micros: mustAdd(before.reserve_micros, delta.reserve_micros),
    adjustment_micros: mustAdd(before.adjustment_micros, delta.adjustment_micros),
  };
}

function buildBatch(spec: {
  readonly batch_id: string; readonly psp_source: string; readonly period_key: string;
  readonly currency: string; readonly state: Batch['state']; readonly root_cause_tag: Batch['root_cause_tag'];
  readonly rule_version_id: string; readonly deltas: LedgerDeltas; readonly expected_net_micros: string;
  readonly last_sequence_num: number; readonly checksum_sha256: string;
}): Batch {
  const net = computeNetMicros(spec.deltas);
  if (!net.ok) throw new Error(net.message);
  const variance = computeVarianceMicros(net.value, spec.expected_net_micros);
  if (!variance.ok) throw new Error(variance.message);
  return {
    ...spec.deltas, batch_id: spec.batch_id, tenant_id: SANDBOX_TENANT_ID, psp_source: spec.psp_source,
    period_key: spec.period_key, currency: spec.currency, state: spec.state, net_micros: net.value,
    expected_net_micros: spec.expected_net_micros, variance_micros: variance.value,
    root_cause_tag: spec.root_cause_tag, rule_version_id: spec.rule_version_id,
    last_sequence_num: spec.last_sequence_num, checksum_sha256: spec.checksum_sha256,
    is_synthetic: true, version: 1, created_at: BASE_TS, updated_at: BASE_TS,
  };
}

function createBatches(): ReadonlyArray<Batch> {
  return [
    buildBatch({
      batch_id: 'sbx-batch-1001', psp_source: 'stripe-us', period_key: '2026-12', currency: 'USD',
      state: 'MATCHED', root_cause_tag: 'UNCLASSIFIED', rule_version_id: 'rule-v2',
      deltas: { gross_micros: '500000000', fee_micros: '-14500000', refund_micros: '-25000000', chargeback_micros: '0', reserve_micros: '-10000000', adjustment_micros: '0' },
      expected_net_micros: '450500000', last_sequence_num: 2, checksum_sha256: 'chk-sbx-1001-v2',
    }),
    buildBatch({
      batch_id: 'sbx-batch-1002', psp_source: 'adyen-eu', period_key: '2026-12', currency: 'USD',
      state: 'VARIANCE_HOLD', root_cause_tag: 'FEE_DISCREPANCY', rule_version_id: 'rule-v2',
      deltas: { gross_micros: '1250000000', fee_micros: '-37504250', refund_micros: '-50000000', chargeback_micros: '0', reserve_micros: '-25000000', adjustment_micros: '0' },
      expected_net_micros: '1137500000', last_sequence_num: 3, checksum_sha256: 'chk-sbx-1002-v3',
    }),
    buildBatch({
      batch_id: 'sbx-batch-1003', psp_source: 'adyen-eu', period_key: '2026-12', currency: 'EUR',
      state: 'DISPUTED', root_cause_tag: 'CHARGEBACK_DEBIT', rule_version_id: 'rule-v2',
      deltas: { gross_micros: '820000000', fee_micros: '-24600000', refund_micros: '0', chargeback_micros: '-150000000', reserve_micros: '0', adjustment_micros: '0' },
      expected_net_micros: '795400000', last_sequence_num: 2, checksum_sha256: 'chk-sbx-1003-v2',
    }),
    buildBatch({
      batch_id: 'sbx-batch-1004', psp_source: 'stripe-us', period_key: '2026-12', currency: 'USD',
      state: 'INGESTED', root_cause_tag: 'TIMING_CUTOFF', rule_version_id: 'rule-v2',
      deltas: { gross_micros: '310000000', fee_micros: '-9300000', refund_micros: '0', chargeback_micros: '0', reserve_micros: '0', adjustment_micros: '0' },
      expected_net_micros: '300700000', last_sequence_num: 1, checksum_sha256: 'chk-sbx-1004-v1',
    }),
    buildBatch({
      batch_id: 'sbx-batch-1005', psp_source: 'checkout-uk', period_key: '2026-11', currency: 'GBP',
      state: 'RESOLVED', root_cause_tag: 'FX_SPREAD', rule_version_id: 'rule-v1',
      deltas: { gross_micros: '600000000', fee_micros: '-18000000', refund_micros: '-12000000', chargeback_micros: '0', reserve_micros: '0', adjustment_micros: '2500000' },
      expected_net_micros: '572500000', last_sequence_num: 3, checksum_sha256: 'chk-sbx-1005-v3',
    }),
  ];
}

function createApprovals(): ReadonlyArray<PendingApproval> {
  return [
    {
      approval_id: 'sbx-apr-201', tenant_id: SANDBOX_TENANT_ID, batch_id: 'sbx-batch-1003',
      period_key: '2026-12', rule_version_id: 'rule-v2', idempotency_key: 'idem-sbx-apr-201',
      from_state: 'DISPUTED', to_state: 'RESOLVED', reason_code: 'CHARGEBACK_VALIDATED',
      gross_micros: '0', fee_micros: '0', refund_micros: '0', chargeback_micros: '0',
      reserve_micros: '0', adjustment_micros: '150000000',
      proposed_abs_delta_micros: '150000000', approval_threshold_micros: SANDBOX_APPROVAL_THRESHOLD_MICROS,
      maker_actor_id: 'actor-ops-03', status: 'PENDING', correlation_id: 'corr-sbx-apr-201',
      version: 1, created_at: '2026-12-20T10:00:00Z', expires_at: '2026-12-27T10:00:00Z',
    },
    {
      approval_id: 'sbx-apr-202', tenant_id: SANDBOX_TENANT_ID, batch_id: 'sbx-batch-1002',
      period_key: '2026-12', rule_version_id: 'rule-v2', idempotency_key: 'idem-sbx-apr-202',
      from_state: 'VARIANCE_HOLD', to_state: 'RESOLVED', reason_code: 'CONTRACT_FEE_CONFIRMED',
      gross_micros: '0', fee_micros: '0', refund_micros: '0', chargeback_micros: '0',
      reserve_micros: '0', adjustment_micros: '4250',
      proposed_abs_delta_micros: '4250', approval_threshold_micros: '1000',
      maker_actor_id: SANDBOX_ACTIVE_ACTOR_ID, status: 'PENDING', correlation_id: 'corr-sbx-apr-202',
      version: 1, created_at: '2026-12-20T10:15:00Z', expires_at: '2026-12-27T10:15:00Z',
    },
  ];
}

function makeReplayStep(
  seq: number, eventType: LedgerEvent['event_type'], from: LedgerEvent['from_state'],
  to: LedgerEvent['to_state'], reason: string, delta: LedgerDeltas, hash: string,
  prevHash: string | null, acc: LedgerDeltas, expectedNet: string,
): ReplayStep {
  const after = applyDeltas(acc, delta);
  const net = computeNetMicros(after);
  const variance = net.ok ? computeVarianceMicros(net.value, expectedNet) : net;
  const netVal = net.ok ? net.value : '0';
  const varVal = variance.ok ? variance.value : '0';
  return {
    sequence_num: seq, state_before: acc, state_after: after, net_micros: netVal,
    variance_micros: varVal, checksum_matches: true,
    event: {
      ...delta, event_id: `sbx-evt-1002-${seq}`, tenant_id: SANDBOX_TENANT_ID,
      batch_id: 'sbx-batch-1002', sequence_num: seq, idempotency_key: `idem-evt-1002-${seq}`,
      event_type: eventType, from_state: from, to_state: to, reason_code: reason,
      net_micros: netVal, variance_micros: varVal, rule_version_id: 'rule-v2',
      actor_id: 'actor-ingest-svc', actor_role: 'SYSTEM', correlation_id: `corr-evt-1002-${seq}`,
      prev_checksum_sha256: prevHash, checksum_sha256: hash, recorded_at: BASE_TS,
    },
  };
}

function createReplayForBatch1002(): ReplayResponse {
  const expectedNet = '1137500000';
  const s1 = makeReplayStep(1, 'BATCH_INGESTED', null, 'INGESTED', 'INGEST_INITIAL', { ...ZERO_DELTAS, gross_micros: '1250000000', fee_micros: '-37504250' }, 'chk-sbx-1002-v1', null, ZERO_DELTAS, expectedNet);
  const s2 = makeReplayStep(2, 'VARIANCE_ADJUSTMENT', 'INGESTED', 'INGESTED', 'RESERVE_AND_REFUND_POSTED', { ...ZERO_DELTAS, refund_micros: '-50000000', reserve_micros: '-25000000' }, 'chk-sbx-1002-v2', s1.event.checksum_sha256, s1.state_after, expectedNet);
  const s3 = makeReplayStep(3, 'STATE_TRANSITION', 'INGESTED', 'VARIANCE_HOLD', 'FEE_DISCREPANCY', ZERO_DELTAS, 'chk-sbx-1002-v3', s2.event.checksum_sha256, s2.state_after, expectedNet);
  return {
    batch_id: 'sbx-batch-1002', rule_version_id: 'rule-v2', steps: [s1, s2, s3],
    checksum_verified: true, variance_delta_micros: '0',
    permutation_result: {
      batch_id: 'sbx-batch-1002', permutations_checked: 6,
      variance_delta_micros: '0', checksum_verified: true, final_checksum_sha256: 'chk-sbx-1002-v3',
    },
  };
}

function createRules(): ReadonlyArray<RuleConfig> {
  return [
    {
      tenant_id: SANDBOX_TENANT_ID, rule_version_id: 'rule-v2', psp_source: 'adyen-eu', currency: 'USD',
      tolerance_micros: '0', approval_threshold_micros: SANDBOX_APPROVAL_THRESHOLD_MICROS,
      cutoff_time_local: '23:59', cutoff_timezone: 'UTC', clearing_schedule: 'T+2',
      effective_from: '2026-12-01T00:00:00Z', effective_to: null, is_active: true,
      created_by_actor_id: 'actor-policy-01', checksum_sha256: 'chk-rule-v2', created_at: BASE_TS,
    },
    {
      tenant_id: SANDBOX_TENANT_ID, rule_version_id: 'rule-v1', psp_source: 'checkout-uk', currency: 'GBP',
      tolerance_micros: '1000', approval_threshold_micros: '100000000',
      cutoff_time_local: '17:00', cutoff_timezone: 'EST', clearing_schedule: 'T+1',
      effective_from: '2026-10-01T00:00:00Z', effective_to: '2026-11-30T23:59:59Z', is_active: false,
      created_by_actor_id: 'actor-policy-01', checksum_sha256: 'chk-rule-v1', created_at: '2026-10-01T00:00:00Z',
    },
  ];
}

function createAuditLogs(): AuditLogListResponse {
  return {
    chain_verified: true, next_cursor: null,
    items: [
      {
        audit_id: 1, tenant_id: SANDBOX_TENANT_ID, batch_id: 'sbx-batch-1001', period_key: '2026-12',
        actor_id: 'actor-ingest-svc', actor_role: 'SYSTEM', action: 'BATCH_MATCHED',
        from_state: 'INGESTED', to_state: 'MATCHED', outcome: 'ALLOWED', reason_code: 'EXACT_ZERO_MICROS',
        correlation_id: 'corr-sbx-aud-001', idempotency_key: 'idem-aud-001',
        prev_hash_sha256: null, entry_hash_sha256: 'hash-sbx-aud-001', recorded_at: BASE_TS,
      },
      {
        audit_id: 2, tenant_id: SANDBOX_TENANT_ID, batch_id: 'sbx-batch-1002', period_key: '2026-12',
        actor_id: SANDBOX_ACTIVE_ACTOR_ID, actor_role: 'FINOPS_REVIEWER', action: 'TRANSITION_QUEUED',
        from_state: 'VARIANCE_HOLD', to_state: 'RESOLVED', outcome: 'PENDING_APPROVAL', reason_code: 'CONTRACT_FEE_CONFIRMED',
        correlation_id: 'corr-sbx-aud-002', idempotency_key: 'idem-sbx-apr-202',
        prev_hash_sha256: 'hash-sbx-aud-001', entry_hash_sha256: 'hash-sbx-aud-002', recorded_at: '2026-12-20T10:15:00Z',
      },
    ],
  };
}

export function createSandboxDataset(runtimeEnv = 'sandbox'): SandboxDataset {
  assertNonProductionEnvironment(runtimeEnv);
  const batches = createBatches();
  const approvals = createApprovals();
  return {
    status: { sandbox_enabled: true, active_mode: 'SANDBOX', tenant_id: SANDBOX_TENANT_ID, reset_at: BASE_TS },
    batches: { items: batches, total: batches.length, next_cursor: null },
    approvals: { items: approvals, total: approvals.length, next_cursor: null },
    rules: createRules(),
    periods: [
      { tenant_id: SANDBOX_TENANT_ID, period_key: '2026-12', lock_state: 'OPEN', version: 1, updated_at: BASE_TS },
      { tenant_id: SANDBOX_TENANT_ID, period_key: '2026-11', lock_state: 'HARD', hard_locked_at: '2026-12-05T00:00:00Z', hard_locked_by_actor_id: 'actor-policy-01', reason_code: 'MONTH_CLOSED', version: 2, updated_at: '2026-12-05T00:00:00Z' },
    ],
    replays: { 'sbx-batch-1002': createReplayForBatch1002() },
    shadowPreview: {
      batches_evaluated: batches.length, state_flips: 1, ledger_writes: 0,
      diffs: [{ batch_id: 'sbx-batch-1002', current_state: 'VARIANCE_HOLD', simulated_state: 'MATCHED', variance_micros: '-4250', would_require_approval: false }],
    },
    auditLogs: createAuditLogs(),
  };
}
