import { DOMAIN_ERROR_CODES } from '../types/ledger.ts';
import type {
  AccountingPeriod, ApiErrorPayload, ApprovalDecisionRequest, ApprovalListResponse,
  ApprovalStatus, AuditLogListResponse, Batch, BatchListResponse, BatchState,
  CurrencyCode, DomainErrorCode, PendingApproval, PeriodKey, PeriodLockState,
  ReplayResponse, ReplayVerificationResult, RuleConfig, SandboxStatus,
  ShadowRunRequest, ShadowRunResponse, TransitionRequest, TransitionResponse,
} from '../types/ledger.ts';

export interface ApiClientConfig {
  readonly baseUrl: string;
  readonly fetchFn?: typeof fetch;
  readonly getAuthHeaders?: () => Readonly<Record<string, string>>;
}

export type ApiOutcome<TData> =
  | { readonly ok: true; readonly data: TData; readonly status: number; readonly correlationId: string }
  | { readonly ok: false; readonly error: ApiErrorPayload & { readonly title: string }; readonly status: number };

const ERROR_TITLES: Readonly<Record<DomainErrorCode, string>> = {
  FSM_INVALID_TRANSITION: 'Transition not allowed',
  PERIOD_LOCKED: 'Accounting period is locked',
  SOD_VIOLATION: 'Same-person approval blocked',
  IDEMPOTENCY_CONFLICT: 'Duplicate request key',
  OPTIMISTIC_CONFLICT: 'Record changed by another user',
  TENANT_NOT_FOUND: 'Batch not found',
  OVERFLOW_ERROR: 'Amount out of range',
  VALIDATION_ERROR: 'Check the highlighted fields',
  UNAUTHORIZED: 'Authentication required',
  FORBIDDEN: 'Access denied',
  SHADOW_FLAG_DISABLED: 'Shadow Replay is turned off',
  SANDBOX_DISABLED: 'Sandbox Mode is disabled',
  CHECKSUM_MISMATCH: 'Checksum mismatch detected',
  SEQUENCE_GAP: 'Event sequence gap detected',
  INTERNAL_ERROR: 'Server request failed',
  NETWORK_ERROR: 'Could not reach server',
};

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function hasStr(rec: Record<string, unknown>, key: string): boolean {
  return typeof rec[key] === 'string';
}

function makeCorrelationId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `req-${Date.now().toString(36)}`;
}

function toDomainErrorCode(raw: unknown): DomainErrorCode {
  if (typeof raw === 'string') {
    const match = DOMAIN_ERROR_CODES.find((code) => code === raw);
    if (match !== undefined) return match;
  }
  return 'INTERNAL_ERROR';
}

function normalizeError(body: unknown, fallbackCorrId: string): ApiErrorPayload & { readonly title: string } {
  if (isRecord(body)) {
    const code = toDomainErrorCode(body.code);
    const message = typeof body.message === 'string' && body.message.trim() !== ''
      ? body.message : 'Request could not be completed. Retry or check your inputs.';
    const retryable = typeof body.retryable === 'boolean' ? body.retryable : code === 'INTERNAL_ERROR';
    const correlationId = typeof body.correlation_id === 'string' && body.correlation_id !== ''
      ? body.correlation_id : fallbackCorrId;
    return { code, title: ERROR_TITLES[code], message, retryable, correlation_id: correlationId };
  }
  return {
    code: 'INTERNAL_ERROR', title: ERROR_TITLES.INTERNAL_ERROR,
    message: 'Unexpected response format from server. Retry request.',
    retryable: true, correlation_id: fallbackCorrId,
  };
}

function buildQuery(params: Readonly<Record<string, string | number | boolean | undefined>>): string {
  const qs = new URLSearchParams();
  for (const [key, val] of Object.entries(params)) {
    if (val !== undefined && val !== '') qs.set(key, String(val));
  }
  const encoded = qs.toString();
  return encoded === '' ? '' : `?${encoded}`;
}

export interface BatchQuery {
  readonly period_key?: PeriodKey; readonly state?: BatchState; readonly currency?: CurrencyCode;
  readonly search?: string; readonly cursor?: string; readonly limit?: number;
}
export interface ApprovalQuery {
  readonly status?: ApprovalStatus; readonly batch_id?: string;
  readonly exclude_maker_self?: boolean; readonly cursor?: string; readonly limit?: number;
}
export interface AuditQuery {
  readonly batch_id?: string; readonly period_key?: PeriodKey; readonly actor_id?: string;
  readonly action?: string; readonly reason_code?: string; readonly cursor?: string; readonly limit?: number;
}
export interface RequestOptions { readonly signal?: AbortSignal; readonly correlationId?: string; }

const isBatch = (v: unknown): v is Batch =>
  isRecord(v) && hasStr(v, 'batch_id') && hasStr(v, 'state') && hasStr(v, 'net_micros');
const isBatchList = (v: unknown): v is BatchListResponse =>
  isRecord(v) && Array.isArray(v.items) && typeof v.total === 'number';
const isTransitionResp = (v: unknown): v is TransitionResponse =>
  isRecord(v) && (v.outcome === 'APPLIED' || v.outcome === 'PENDING_APPROVAL') && hasStr(v, 'correlation_id');
const isReplayResp = (v: unknown): v is ReplayResponse =>
  isRecord(v) && hasStr(v, 'batch_id') && Array.isArray(v.steps) && typeof v.checksum_verified === 'boolean';
const isReplayVerify = (v: unknown): v is ReplayVerificationResult =>
  isRecord(v) && hasStr(v, 'batch_id') && typeof v.checksum_verified === 'boolean';
const isShadowResp = (v: unknown): v is ShadowRunResponse =>
  isRecord(v) && v.ledger_writes === 0 && Array.isArray(v.diffs);
const isApproval = (v: unknown): v is PendingApproval =>
  isRecord(v) && hasStr(v, 'approval_id') && hasStr(v, 'status');
const isApprovalList = (v: unknown): v is ApprovalListResponse =>
  isRecord(v) && Array.isArray(v.items) && typeof v.total === 'number';
const isRuleList = (v: unknown): v is { readonly items: ReadonlyArray<RuleConfig> } =>
  isRecord(v) && Array.isArray(v.items);
const isPeriodList = (v: unknown): v is { readonly items: ReadonlyArray<AccountingPeriod> } =>
  isRecord(v) && Array.isArray(v.items);
const isAuditList = (v: unknown): v is AuditLogListResponse =>
  isRecord(v) && Array.isArray(v.items) && typeof v.chain_verified === 'boolean';
const isSandbox = (v: unknown): v is SandboxStatus =>
  isRecord(v) && typeof v.sandbox_enabled === 'boolean' && (v.active_mode === 'LIVE' || v.active_mode === 'SANDBOX');

async function sendRequest<TData>(
  cfg: ApiClientConfig, method: 'GET' | 'POST' | 'PATCH', path: string,
  guard: (raw: unknown) => raw is TData, opts?: RequestOptions, payload?: unknown,
): Promise<ApiOutcome<TData>> {
  const fetcher = cfg.fetchFn ?? fetch;
  const corrId = opts?.correlationId ?? makeCorrelationId();
  const headers: Record<string, string> = {
    Accept: 'application/json', 'X-Correlation-ID': corrId,
    ...(cfg.getAuthHeaders ? cfg.getAuthHeaders() : {}),
  };
  if (payload !== undefined) headers['Content-Type'] = 'application/json';
  try {
    const res = await fetcher(`${cfg.baseUrl.replace(/\/$/, '')}${path}`, {
      method, headers, body: payload === undefined ? undefined : JSON.stringify(payload), signal: opts?.signal,
    });
    const echoCorrId = res.headers.get('X-Correlation-ID') ?? corrId;
    const rawBody: unknown = await res.json().catch(() => null);
    if (!res.ok) return { ok: false, error: normalizeError(rawBody, echoCorrId), status: res.status };
    if (!guard(rawBody)) return { ok: false, error: normalizeError(null, echoCorrId), status: res.status };
    return { ok: true, data: rawBody, status: res.status, correlationId: echoCorrId };
  } catch {
    return {
      ok: false, status: 0,
      error: {
        code: 'NETWORK_ERROR', title: ERROR_TITLES.NETWORK_ERROR,
        message: 'Connection dropped before saving. Your draft is still here. Retry request using the same idempotency key.',
        retryable: true, correlation_id: corrId,
      },
    };
  }
}

export interface SettleStateApiClient {
  listBatches: (q?: BatchQuery, opts?: RequestOptions) => Promise<ApiOutcome<BatchListResponse>>;
  getBatch: (batchId: string, opts?: RequestOptions) => Promise<ApiOutcome<Batch>>;
  submitTransition: (batchId: string, req: TransitionRequest, opts?: RequestOptions) => Promise<ApiOutcome<TransitionResponse>>;
  getReplay: (batchId: string, upTo?: number, verify?: boolean, opts?: RequestOptions) => Promise<ApiOutcome<ReplayResponse>>;
  verifyReplay: (batchId: string, permutations: number, opts?: RequestOptions) => Promise<ApiOutcome<ReplayVerificationResult>>;
  runShadowTest: (req: ShadowRunRequest, opts?: RequestOptions) => Promise<ApiOutcome<ShadowRunResponse>>;
  listApprovals: (q?: ApprovalQuery, opts?: RequestOptions) => Promise<ApiOutcome<ApprovalListResponse>>;
  decideApproval: (approvalId: string, req: ApprovalDecisionRequest, opts?: RequestOptions) => Promise<ApiOutcome<PendingApproval>>;
  listRules: (opts?: RequestOptions) => Promise<ApiOutcome<{ readonly items: ReadonlyArray<RuleConfig> }>>;
  listPeriods: (lockState?: PeriodLockState, opts?: RequestOptions) => Promise<ApiOutcome<{ readonly items: ReadonlyArray<AccountingPeriod> }>>;
  listAuditLogs: (q?: AuditQuery, opts?: RequestOptions) => Promise<ApiOutcome<AuditLogListResponse>>;
  getSandboxStatus: (opts?: RequestOptions) => Promise<ApiOutcome<SandboxStatus>>;
  resetSandbox: (opts?: RequestOptions) => Promise<ApiOutcome<SandboxStatus>>;
}

export function createApiClient(cfg: ApiClientConfig): SettleStateApiClient {
  return {
    listBatches: (q, o) => sendRequest(cfg, 'GET', `/v1/batches${buildQuery({ ...q })}`, isBatchList, o),
    getBatch: (id, o) => sendRequest(cfg, 'GET', `/v1/batches/${encodeURIComponent(id)}`, isBatch, o),
    submitTransition: (id, req, o) => sendRequest(cfg, 'POST', `/v1/batches/${encodeURIComponent(id)}/transitions`, isTransitionResp, o, req),
    getReplay: (id, upTo, verify, o) => sendRequest(cfg, 'GET', `/v1/batches/${encodeURIComponent(id)}/replay${buildQuery({ up_to_sequence: upTo, verify_permutations: verify })}`, isReplayResp, o),
    verifyReplay: (id, count, o) => sendRequest(cfg, 'POST', `/v1/batches/${encodeURIComponent(id)}/replay/verify`, isReplayVerify, o, { permutation_count: count }),
    runShadowTest: (req, o) => sendRequest(cfg, 'POST', '/v1/shadow-runs', isShadowResp, o, req),
    listApprovals: (q, o) => sendRequest(cfg, 'GET', `/v1/approvals${buildQuery({ ...q })}`, isApprovalList, o),
    decideApproval: (id, req, o) => sendRequest(cfg, 'POST', `/v1/approvals/${encodeURIComponent(id)}/decision`, isApproval, o, req),
    listRules: (o) => sendRequest(cfg, 'GET', '/v1/rules', isRuleList, o),
    listPeriods: (lockState, o) => sendRequest(cfg, 'GET', `/v1/periods${buildQuery({ lock_state: lockState })}`, isPeriodList, o),
    listAuditLogs: (q, o) => sendRequest(cfg, 'GET', `/v1/audit-logs${buildQuery({ ...q })}`, isAuditList, o),
    getSandboxStatus: (o) => sendRequest(cfg, 'GET', '/v1/sandbox/status', isSandbox, o),
    resetSandbox: (o) => sendRequest(cfg, 'POST', '/v1/sandbox/reset', isSandbox, o),
  };
}
