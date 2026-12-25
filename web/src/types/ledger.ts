export type MicrosString = string;
export type CurrencyCode = string;
export type PeriodKey = string;
export type BatchState = 'INGESTED' | 'MATCHED' | 'VARIANCE_HOLD' | 'DISPUTED' | 'RESOLVED';
export type PeriodLockState = 'OPEN' | 'SOFT' | 'HARD';
export type ApprovalStatus = 'PENDING' | 'APPROVED' | 'REJECTED' | 'EXPIRED';
export type ApprovalDecision = 'APPROVE' | 'REJECT';
export type LedgerEventType =
  | 'BATCH_INGESTED' | 'STATE_TRANSITION' | 'VARIANCE_ADJUSTMENT'
  | 'APPROVAL_EXECUTED' | 'REPLAY_VERIFIED';
export type RootCauseTag =
  | 'TIMING_CUTOFF' | 'FEE_DISCREPANCY' | 'FX_SPREAD' | 'UNMATCHED_REFUND'
  | 'CHARGEBACK_DEBIT' | 'RESERVE_HOLD' | 'DUPLICATE_SETTLEMENT' | 'MISSING_PAYOUT'
  | 'MANUAL_ADJUSTMENT' | 'UNCLASSIFIED';
export const DOMAIN_ERROR_CODES = [
  'FSM_INVALID_TRANSITION', 'PERIOD_LOCKED', 'SOD_VIOLATION', 'IDEMPOTENCY_CONFLICT',
  'OPTIMISTIC_CONFLICT', 'TENANT_NOT_FOUND', 'OVERFLOW_ERROR', 'VALIDATION_ERROR',
  'UNAUTHORIZED', 'FORBIDDEN', 'SHADOW_FLAG_DISABLED', 'SANDBOX_DISABLED',
  'CHECKSUM_MISMATCH', 'SEQUENCE_GAP', 'INTERNAL_ERROR', 'NETWORK_ERROR',
] as const;
export type DomainErrorCode = (typeof DOMAIN_ERROR_CODES)[number];
export const APPROVAL_REASON_CODES = [
  'EVIDENCE_VERIFIED', 'PSP_STATEMENT_MATCHED', 'CONTRACT_FEE_CONFIRMED',
  'CHARGEBACK_VALIDATED', 'CUTOFF_TIMING_CONFIRMED',
] as const;
export const REJECTION_REASON_CODES = [
  'INSUFFICIENT_EVIDENCE', 'AMOUNT_MISMATCH', 'WRONG_REASON_CODE',
  'DUPLICATE_REQUEST', 'PERIOD_POLICY_BLOCK',
] as const;
export type DecisionReasonCode =
  | (typeof APPROVAL_REASON_CODES)[number] | (typeof REJECTION_REASON_CODES)[number];
export interface ErrorDetail { readonly field: string; readonly reason: string; }
export interface ApiErrorPayload {
  readonly code: DomainErrorCode; readonly message: string; readonly retryable: boolean;
  readonly correlation_id: string; readonly details?: ReadonlyArray<ErrorDetail>;
}
export interface LedgerDeltas {
  readonly gross_micros: MicrosString; readonly fee_micros: MicrosString;
  readonly refund_micros: MicrosString; readonly chargeback_micros: MicrosString;
  readonly reserve_micros: MicrosString; readonly adjustment_micros: MicrosString;
}

export interface Batch extends LedgerDeltas {
  readonly batch_id: string; readonly tenant_id: string; readonly psp_source: string;
  readonly period_key: PeriodKey; readonly currency: CurrencyCode; readonly state: BatchState;
  readonly net_micros: MicrosString; readonly expected_net_micros: MicrosString;
  readonly variance_micros: MicrosString; readonly root_cause_tag: RootCauseTag;
  readonly rule_version_id: string; readonly last_sequence_num: number;
  readonly checksum_sha256: string; readonly is_synthetic: boolean;
  readonly version: number; readonly created_at: string; readonly updated_at: string;
}

export interface BatchListResponse {
  readonly items: ReadonlyArray<Batch>;
  readonly total: number;
  readonly next_cursor?: string | null;
}

export interface TransitionRequest {
  readonly idempotency_key: string;
  readonly target_state: BatchState;
  readonly reason_code: string;
  readonly root_cause_tag?: RootCauseTag;
  readonly expected_version?: number;
  readonly deltas: LedgerDeltas;
}

export interface LedgerEvent extends LedgerDeltas {
  readonly event_id: string; readonly tenant_id: string; readonly batch_id: string;
  readonly sequence_num: number; readonly idempotency_key: string;
  readonly event_type: LedgerEventType; readonly from_state?: BatchState | null;
  readonly to_state: BatchState; readonly reason_code: string;
  readonly net_micros: MicrosString; readonly variance_micros: MicrosString;
  readonly rule_version_id: string; readonly actor_id: string; readonly actor_role: string;
  readonly correlation_id: string; readonly prev_checksum_sha256?: string | null;
  readonly checksum_sha256: string; readonly recorded_at: string;
}

export interface PendingApproval extends LedgerDeltas {
  readonly approval_id: string; readonly tenant_id: string; readonly batch_id: string;
  readonly period_key: PeriodKey; readonly rule_version_id: string; readonly idempotency_key: string;
  readonly from_state: BatchState; readonly to_state: BatchState; readonly reason_code: string;
  readonly proposed_abs_delta_micros: MicrosString; readonly approval_threshold_micros: MicrosString;
  readonly maker_actor_id: string; readonly checker_actor_id?: string | null;
  readonly status: ApprovalStatus; readonly decision_reason_code?: string | null;
  readonly decision_note?: string | null; readonly correlation_id: string;
  readonly version: number; readonly created_at: string;
  readonly decided_at?: string | null; readonly expires_at: string;
}

export interface ApprovalListResponse {
  readonly items: ReadonlyArray<PendingApproval>;
  readonly total: number;
  readonly next_cursor?: string | null;
}

export interface ApprovalDecisionRequest {
  readonly decision: ApprovalDecision; readonly reason_code: DecisionReasonCode;
  readonly note?: string; readonly expected_version: number; readonly idempotency_key: string;
}

export interface TransitionResponse {
  readonly outcome: 'APPLIED' | 'PENDING_APPROVAL';
  readonly batch?: Batch; readonly event?: LedgerEvent;
  readonly approval?: PendingApproval; readonly correlation_id: string;
}

export interface RuleConfig {
  readonly tenant_id: string; readonly rule_version_id: string; readonly psp_source: string;
  readonly currency: CurrencyCode; readonly tolerance_micros: MicrosString;
  readonly approval_threshold_micros: MicrosString; readonly cutoff_time_local: string;
  readonly cutoff_timezone: string; readonly clearing_schedule: string;
  readonly effective_from: string; readonly effective_to?: string | null;
  readonly is_active: boolean; readonly created_by_actor_id: string;
  readonly checksum_sha256: string; readonly created_at: string;
}

export interface ReplayStep {
  readonly sequence_num: number; readonly event: LedgerEvent;
  readonly state_before: LedgerDeltas; readonly state_after: LedgerDeltas;
  readonly net_micros?: MicrosString; readonly variance_micros?: MicrosString;
  readonly checksum_matches: boolean;
}

export interface ReplayVerificationResult {
  readonly batch_id: string; readonly permutations_checked: number;
  readonly variance_delta_micros: MicrosString; readonly checksum_verified: boolean;
  readonly final_checksum_sha256: string;
}

export interface ReplayResponse {
  readonly batch_id: string; readonly rule_version_id: string;
  readonly steps: ReadonlyArray<ReplayStep>; readonly checksum_verified: boolean;
  readonly variance_delta_micros: MicrosString;
  readonly permutation_result?: ReplayVerificationResult;
}

export interface ShadowRunRequest {
  readonly base_rule_version_id: string; readonly period_key?: PeriodKey;
  readonly tolerance_micros: MicrosString; readonly approval_threshold_micros: MicrosString;
  readonly cutoff_time_local: string; readonly cutoff_timezone: string;
  readonly clearing_schedule?: string;
}

export interface ShadowBatchDiff {
  readonly batch_id: string; readonly current_state: BatchState;
  readonly simulated_state: BatchState; readonly variance_micros: MicrosString;
  readonly would_require_approval: boolean;
}

export interface ShadowRunResponse {
  readonly batches_evaluated: number; readonly state_flips: number;
  readonly ledger_writes: 0; readonly diffs: ReadonlyArray<ShadowBatchDiff>;
}

export interface AccountingPeriod {
  readonly tenant_id: string; readonly period_key: PeriodKey; readonly lock_state: PeriodLockState;
  readonly soft_locked_at?: string | null; readonly soft_locked_by_actor_id?: string | null;
  readonly hard_locked_at?: string | null; readonly hard_locked_by_actor_id?: string | null;
  readonly reason_code?: string | null; readonly version: number; readonly updated_at: string;
}

export interface AuditLogEntry {
  readonly audit_id: number; readonly tenant_id: string; readonly batch_id?: string | null;
  readonly period_key?: PeriodKey | null; readonly actor_id: string; readonly actor_role: string;
  readonly action: string; readonly from_state?: BatchState | null; readonly to_state?: BatchState | null;
  readonly outcome: 'ALLOWED' | 'REJECTED' | 'PENDING_APPROVAL';
  readonly error_code?: DomainErrorCode | null; readonly reason_code?: string | null;
  readonly correlation_id: string; readonly idempotency_key?: string | null;
  readonly prev_hash_sha256?: string | null; readonly entry_hash_sha256: string;
  readonly recorded_at: string;
}

export interface AuditLogListResponse {
  readonly items: ReadonlyArray<AuditLogEntry>;
  readonly chain_verified: boolean;
  readonly next_cursor?: string | null;
}

export interface SandboxStatus {
  readonly sandbox_enabled: boolean; readonly active_mode: 'LIVE' | 'SANDBOX';
  readonly tenant_id: string; readonly reset_at?: string | null;
}

export type AsyncState<TData, TWarning = string> =
  | { readonly status: 'IDLE' }
  | { readonly status: 'INITIALIZING'; readonly message: string }
  | { readonly status: 'PROCESSING'; readonly message: string; readonly previous?: TData; readonly idempotencyKey?: string }
  | { readonly status: 'SUCCESS'; readonly data: TData; readonly warning?: TWarning }
  | {
      readonly status: 'FAILURE'; readonly code: DomainErrorCode; readonly title: string;
      readonly message: string; readonly retryable: boolean;
      readonly correlationId: string; readonly previous?: TData;
    };

export type AsyncAction<TData, TWarning = string> =
  | { readonly type: 'RESET' }
  | { readonly type: 'START'; readonly message: string; readonly idempotencyKey?: string }
  | { readonly type: 'RESOLVE'; readonly data: TData; readonly warning?: TWarning }
  | {
      readonly type: 'FAIL'; readonly code: DomainErrorCode; readonly title: string;
      readonly message: string; readonly retryable: boolean; readonly correlationId: string;
    };

export function createIdleState<TData, TWarning = string>(): AsyncState<TData, TWarning> {
  return { status: 'IDLE' };
}

export function transitionAsyncState<TData, TWarning = string>(
  state: AsyncState<TData, TWarning>,
  action: AsyncAction<TData, TWarning>,
): AsyncState<TData, TWarning> {
  if (action.type === 'RESET') return { status: 'IDLE' };
  if (action.type === 'START') {
    if (state.status === 'SUCCESS') return { status: 'PROCESSING', message: action.message, previous: state.data, idempotencyKey: action.idempotencyKey };
    if (state.status === 'FAILURE' && state.previous !== undefined) return { status: 'PROCESSING', message: action.message, previous: state.previous, idempotencyKey: action.idempotencyKey };
    return { status: 'INITIALIZING', message: action.message };
  }
  if (state.status !== 'INITIALIZING' && state.status !== 'PROCESSING') return state;
  if (action.type === 'RESOLVE') {
    return action.warning === undefined
      ? { status: 'SUCCESS', data: action.data }
      : { status: 'SUCCESS', data: action.data, warning: action.warning };
  }
  return {
    status: 'FAILURE', code: action.code, title: action.title, message: action.message,
    retryable: action.retryable, correlationId: action.correlationId,
    previous: state.status === 'PROCESSING' ? state.previous : undefined,
  };
}

export const ALLOWED_FSM_TRANSITIONS: Readonly<Record<BatchState, ReadonlyArray<BatchState>>> = {
  INGESTED: ['MATCHED', 'VARIANCE_HOLD'], MATCHED: [],
  VARIANCE_HOLD: ['DISPUTED', 'RESOLVED'], DISPUTED: ['RESOLVED'], RESOLVED: [],
};

export const ALLOWED_LOCK_TRANSITIONS: Readonly<Record<PeriodLockState, ReadonlyArray<PeriodLockState>>> = {
  OPEN: ['SOFT', 'HARD'], SOFT: ['HARD'], HARD: [],
};

export const ZERO_DELTAS: LedgerDeltas = {
  gross_micros: '0', fee_micros: '0', refund_micros: '0',
  chargeback_micros: '0', reserve_micros: '0', adjustment_micros: '0',
};
