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
import { createApiClient } from './lib/apiClient.ts';

function makeJsonResponse(status: number, body: unknown, corrId = 'corr-test-1'): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', 'X-Correlation-ID': corrId },
  });
}

describe('AsyncState discriminated union transitions', () => {
  it('IDLE -> INITIALIZING -> SUCCESS -> PROCESSING -> FAILURE preserves snapshot and idempotency key', () => {
    const emptyBatchList: BatchListResponse = { items: [], total: 0 };
    let state: AsyncState<BatchListResponse> = createIdleState();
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
  });

  it('invalid RESOLVE/FAIL from IDLE -> no-op; RESET from INITIALIZING -> IDLE', () => {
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

  it('FSM matrix and period locks match canonical monotonic rules', () => {
    const fsmCases: ReadonlyArray<readonly [keyof typeof ALLOWED_FSM_TRANSITIONS, ReadonlyArray<string>]> = [
      ['INGESTED', ['MATCHED', 'VARIANCE_HOLD']],
      ['MATCHED', []],
      ['VARIANCE_HOLD', ['DISPUTED', 'RESOLVED']],
      ['DISPUTED', ['RESOLVED']],
      ['RESOLVED', []],
    ];
    for (const [state, want] of fsmCases) {
      assert.deepEqual(ALLOWED_FSM_TRANSITIONS[state], want);
    }
    assert.deepEqual(ALLOWED_LOCK_TRANSITIONS.OPEN, ['SOFT', 'HARD']);
    assert.deepEqual(ALLOWED_LOCK_TRANSITIONS.SOFT, ['HARD']);
    assert.deepEqual(ALLOWED_LOCK_TRANSITIONS.HARD, []);
    assert.ok(APPROVAL_REASON_CODES.includes('EVIDENCE_VERIFIED'));
    assert.ok(REJECTION_REASON_CODES.includes('INSUFFICIENT_EVIDENCE'));
  });
});

describe('createApiClient boundary contract', () => {
  it('listBatches -> attaches correlation ID and query params', async () => {
    let seenUrl = '';
    let seenCorr = '';
    const client = createApiClient({
      baseUrl: 'http://localhost:8080/',
      fetchFn: async (input, init) => {
        seenUrl = String(input);
        seenCorr = new Headers(init?.headers).get('X-Correlation-ID') ?? '';
        return makeJsonResponse(200, { items: [], total: 0 }, 'corr-echo');
      },
    });
    const res = await client.listBatches({ period_key: '2026-12', state: 'VARIANCE_HOLD' }, { correlationId: 'corr-req' });
    assert.equal(seenUrl, 'http://localhost:8080/v1/batches?period_key=2026-12&state=VARIANCE_HOLD');
    assert.equal(seenCorr, 'corr-req');
    assert.equal(res.ok, true);
    if (res.ok) assert.equal(res.correlationId, 'corr-echo');
  });

  it('HTTP 409 PERIOD_LOCKED -> normalized non-retryable error', async () => {
    const client = createApiClient({
      baseUrl: 'http://localhost:8080',
      fetchFn: async () => makeJsonResponse(409, {
        code: 'PERIOD_LOCKED', message: 'Period is HARD locked.', retryable: false, correlation_id: 'corr-lock',
      }),
    });
    const res = await client.listBatches();
    assert.equal(res.ok, false);
    if (!res.ok) {
      assert.equal(res.error.code, 'PERIOD_LOCKED');
      assert.equal(res.error.title, 'Accounting period is locked');
      assert.equal(res.error.retryable, false);
    }
  });

  it('shadow response with ledger_writes > 0 -> rejected by client guard', async () => {
    const client = createApiClient({
      baseUrl: 'http://localhost:8080',
      fetchFn: async () => makeJsonResponse(200, { batches_evaluated: 1, state_flips: 0, ledger_writes: 1, diffs: [] }),
    });
    const res = await client.runShadowTest({
      base_rule_version_id: 'r1', tolerance_micros: '0', approval_threshold_micros: '100',
      cutoff_time_local: '23:59', cutoff_timezone: 'UTC',
    });
    assert.equal(res.ok, false);
  });

  it('network failure -> retryable NETWORK_ERROR preserving correlation ID', async () => {
    const client = createApiClient({
      baseUrl: 'http://localhost:8080',
      fetchFn: async () => { throw new Error('offline'); },
    });
    const res = await client.getSandboxStatus({ correlationId: 'corr-net' });
    assert.equal(res.ok, false);
    if (!res.ok) {
      assert.equal(res.error.code, 'NETWORK_ERROR');
      assert.equal(res.error.retryable, true);
      assert.equal(res.error.correlation_id, 'corr-net');
    }
  });
});
