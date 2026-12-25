import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  ALLOWED_FSM_TRANSITIONS,
  ALLOWED_LOCK_TRANSITIONS,
  APPROVAL_REASON_CODES,
  REJECTION_REASON_CODES,
  createIdleState,
  transitionAsyncState,
} from './types/ledger.ts';
import type { AsyncState, BatchListResponse } from './types/ledger.ts';
import {
  INT64_MAX,
  INT64_MIN,
  absMicros,
  addMicros,
  compareMicros,
  computeNetMicros,
  computeVarianceMicros,
  formatMicrosAriaLabel,
  formatMicrosDelta,
  formatMicrosDisplay,
  formatRawMicros,
  isValidMicrosString,
  parseMicros,
  subMicros,
  sumMicros,
} from './lib/micros.ts';
import { createApiClient } from './lib/apiClient.ts';

function makeJsonResponse(status: number, body: unknown, corrId = 'corr-test-1'): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', 'X-Correlation-ID': corrId },
  });
}

describe('AsyncState discriminated union transitions', () => {
  it('follows IDLE -> INITIALIZING -> SUCCESS -> PROCESSING -> FAILURE -> PROCESSING', () => {
    const emptyBatchList: BatchListResponse = { items: [], total: 0 };
    let state: AsyncState<BatchListResponse> = createIdleState();
    assert.equal(state.status, 'IDLE');

    state = transitionAsyncState(state, { type: 'START', message: 'Loading batches…' });
    assert.equal(state.status, 'INITIALIZING');

    state = transitionAsyncState(state, { type: 'RESOLVE', data: emptyBatchList, warning: 'SOFT lock active' });
    assert.equal(state.status, 'SUCCESS');
    assert.equal(state.warning, 'SOFT lock active');

    state = transitionAsyncState(state, { type: 'START', message: 'Refreshing…', idempotencyKey: 'idem-1' });
    assert.equal(state.status, 'PROCESSING');
    assert.equal(state.idempotencyKey, 'idem-1');
    assert.deepEqual(state.previous, emptyBatchList);

    state = transitionAsyncState(state, {
      type: 'FAIL', code: 'NETWORK_ERROR', title: 'Could not reach server',
      message: 'Connection dropped.', retryable: true, correlationId: 'corr-1',
    });
    assert.equal(state.status, 'FAILURE');
    assert.deepEqual(state.previous, emptyBatchList);

    state = transitionAsyncState(state, { type: 'START', message: 'Retrying…', idempotencyKey: 'idem-1' });
    assert.equal(state.status, 'PROCESSING');
    assert.deepEqual(state.previous, emptyBatchList);
  });

  it('ignores invalid RESOLVE/FAIL events from IDLE and resets cleanly', () => {
    const idle: AsyncState<string> = createIdleState();
    assert.deepEqual(transitionAsyncState(idle, { type: 'RESOLVE', data: 'bad' }), idle);
    assert.deepEqual(
      transitionAsyncState(idle, {
        type: 'FAIL', code: 'INTERNAL_ERROR', title: 'Err', message: 'Err',
        retryable: true, correlationId: 'c1',
      }),
      idle,
    );
    const init = transitionAsyncState(idle, { type: 'START', message: 'Go' });
    assert.equal(transitionAsyncState(init, { type: 'RESET' }).status, 'IDLE');
  });

  it('enforces FSM matrix, monotonic period locks, and reason code registries', () => {
    assert.deepEqual(ALLOWED_FSM_TRANSITIONS.INGESTED, ['MATCHED', 'VARIANCE_HOLD']);
    assert.deepEqual(ALLOWED_FSM_TRANSITIONS.MATCHED, []);
    assert.deepEqual(ALLOWED_FSM_TRANSITIONS.VARIANCE_HOLD, ['DISPUTED', 'RESOLVED']);
    assert.deepEqual(ALLOWED_FSM_TRANSITIONS.DISPUTED, ['RESOLVED']);
    assert.deepEqual(ALLOWED_FSM_TRANSITIONS.RESOLVED, []);
    assert.deepEqual(ALLOWED_LOCK_TRANSITIONS.OPEN, ['SOFT', 'HARD']);
    assert.deepEqual(ALLOWED_LOCK_TRANSITIONS.SOFT, ['HARD']);
    assert.deepEqual(ALLOWED_LOCK_TRANSITIONS.HARD, []);
    assert.ok(APPROVAL_REASON_CODES.includes('EVIDENCE_VERIFIED'));
    assert.ok(REJECTION_REASON_CODES.includes('INSUFFICIENT_EVIDENCE'));
  });
});

describe('BigInt exact micro-unit helpers', () => {
  it('validates canonical micro strings and rejects malformed values', () => {
    for (const valid of ['0', '1', '-1', '125000000', INT64_MAX.toString(10), INT64_MIN.toString(10)]) {
      assert.equal(isValidMicrosString(valid), true, `expected valid: ${valid}`);
    }
    for (const invalid of ['', '-0', '01', '1.5', '1e6', ' 100', '9223372036854775808', '-9223372036854775809']) {
      assert.equal(isValidMicrosString(invalid), false, `expected invalid: ${invalid}`);
    }
    assert.equal(parseMicros('9223372036854775808').ok, false);
  });

  it('handles large int64 arithmetic and overflow guards without float drift', () => {
    const maxStr = INT64_MAX.toString(10);
    const minStr = INT64_MIN.toString(10);
    assert.deepEqual(addMicros(maxStr, '1'), {
      ok: false, code: 'OVERFLOW_ERROR', message: 'Calculation exceeds exact int64 micro-unit limits.',
    });
    assert.deepEqual(subMicros(minStr, '1'), {
      ok: false, code: 'OVERFLOW_ERROR', message: 'Calculation exceeds exact int64 micro-unit limits.',
    });
    assert.equal(absMicros(minStr).ok, false);
    assert.deepEqual(absMicros('-42000000'), { ok: true, value: '42000000' });
    assert.deepEqual(addMicros('9007199254740993', '2'), { ok: true, value: '9007199254740995' });
    assert.deepEqual(compareMicros('-10', '0'), { ok: true, value: -1 });
    assert.deepEqual(sumMicros(['1000000', '-250000', '500000']), { ok: true, value: '1250000' });
  });

  it('computes net and variance across all six buckets', () => {
    const net = computeNetMicros({
      gross_micros: '100000000', fee_micros: '-2900000', refund_micros: '-1000000',
      chargeback_micros: '0', reserve_micros: '-5000000', adjustment_micros: '100000',
    });
    assert.deepEqual(net, { ok: true, value: '91200000' });
    assert.deepEqual(computeVarianceMicros('91200000', '91200000'), { ok: true, value: '0' });
    assert.deepEqual(computeVarianceMicros('91200000', '91200001'), { ok: true, value: '-1' });
  });

  it('formats zero, negative, sub-cent, and extreme int64 values with Unicode minus', () => {
    assert.equal(formatMicrosDisplay('125000000', 'USD'), 'USD 125.00');
    assert.equal(formatMicrosDisplay('125004250', 'USD'), 'USD 125.004250');
    assert.equal(formatMicrosDisplay('-15000000', 'EUR'), 'EUR \u221215.00');
    assert.equal(formatMicrosDisplay('0', 'USD'), 'USD 0.00');
    assert.equal(formatMicrosDelta('0'), '0 micros');
    assert.equal(formatMicrosDelta('500000', 'USD', true), 'USD +0.50 (+500,000 micros)');
    assert.equal(formatMicrosDelta('-500000', 'USD', true), 'USD \u22120.50 (\u2212500,000 micros)');
    assert.equal(formatRawMicros(INT64_MAX.toString(10)), '9,223,372,036,854,775,807 micros');
    assert.equal(formatRawMicros(INT64_MIN.toString(10)), '\u22129,223,372,036,854,775,808 micros');
    assert.equal(formatMicrosAriaLabel('0', 'USD'), '0.00 USD, zero micros');
  });
});

describe('createApiClient boundary contract', () => {
  it('attaches correlation ID and query params on successful batch fetch', async () => {
    let seenUrl = '';
    let seenCorr = '';
    const client = createApiClient({
      baseUrl: 'http://localhost:8080/',
      fetchFn: async (input, init) => {
        seenUrl = String(input);
        const headers = new Headers(init?.headers);
        seenCorr = headers.get('X-Correlation-ID') ?? '';
        return makeJsonResponse(200, { items: [], total: 0 }, 'corr-echo');
      },
    });
    const res = await client.listBatches({ period_key: '2026-12', state: 'VARIANCE_HOLD' }, { correlationId: 'corr-req' });
    assert.equal(seenUrl, 'http://localhost:8080/v1/batches?period_key=2026-12&state=VARIANCE_HOLD');
    assert.equal(seenCorr, 'corr-req');
    assert.equal(res.ok, true);
    if (res.ok) assert.equal(res.correlationId, 'corr-echo');
  });

  it('normalizes domain errors, rejects shadow writes, and catches network failures', async () => {
    const lockedClient = createApiClient({
      baseUrl: 'http://localhost:8080',
      fetchFn: async () => makeJsonResponse(409, {
        code: 'PERIOD_LOCKED', message: 'Period is HARD locked.', retryable: false, correlation_id: 'corr-lock',
      }),
    });
    const lockRes = await lockedClient.listBatches();
    assert.equal(lockRes.ok, false);
    if (!lockRes.ok) {
      assert.equal(lockRes.error.code, 'PERIOD_LOCKED');
      assert.equal(lockRes.error.title, 'Accounting period is locked');
      assert.equal(lockRes.error.retryable, false);
    }

    const badShadow = createApiClient({
      baseUrl: 'http://localhost:8080',
      fetchFn: async () => makeJsonResponse(200, { batches_evaluated: 1, state_flips: 0, ledger_writes: 1, diffs: [] }),
    });
    const shadowRes = await badShadow.runShadowTest({
      base_rule_version_id: 'r1', tolerance_micros: '0', approval_threshold_micros: '100',
      cutoff_time_local: '23:59', cutoff_timezone: 'UTC',
    });
    assert.equal(shadowRes.ok, false);

    const netDown = createApiClient({
      baseUrl: 'http://localhost:8080',
      fetchFn: async () => { throw new Error('offline'); },
    });
    const netRes = await netDown.getSandboxStatus({ correlationId: 'corr-net' });
    assert.equal(netRes.ok, false);
    if (!netRes.ok) {
      assert.equal(netRes.error.code, 'NETWORK_ERROR');
      assert.equal(netRes.error.retryable, true);
      assert.equal(netRes.error.correlation_id, 'corr-net');
    }
  });
});
