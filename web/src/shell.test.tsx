import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { SHELL_ROUTES, applySandboxDataset, createEmptySlices, resolveSlice } from './App.tsx';
import {
  SANDBOX_ACTIVE_ACTOR_ID,
  assertNonProductionEnvironment,
  createSandboxDataset,
} from './fixtures/sandboxDataset.ts';
import { DESIGN_TOKENS_CSS } from './main.tsx';
import { createIdleState, transitionAsyncState } from './types/ledger.ts';
import type { AsyncState, BatchListResponse } from './types/ledger.ts';
import { computeNetMicros, computeVarianceMicros, isValidMicrosString } from './lib/micros.ts';

function readWebFile(relPath: string): string {
  return readFileSync(resolve(import.meta.dirname, '..', relPath), 'utf8');
}

function countLines(source: string): number {
  return source.trimEnd().split('\n').length;
}

describe('Protected app shell invariants and /logo.png wiring', () => {
  it('wires /logo.png favicon in index.html without remote CDNs', () => {
    const html = readWebFile('index.html');
    assert.ok(html.includes('<link rel="icon" type="image/png" href="/logo.png" />'));
    assert.ok(html.includes('<script type="module" src="/src/main.tsx"></script>'));
    assert.ok(!/https?:\/\//i.test(html), 'index.html must remain local-first with zero remote URLs');
  });

  it('wires /logo.png image in App.tsx header and respects 150 LOC ceiling', () => {
    const appSrc = readWebFile('src/App.tsx');
    assert.ok(appSrc.includes('src="/logo.png" alt="SettleState Core"'));
    assert.ok(countLines(appSrc) <= 150, `App.tsx exceeds 150 LOC (${countLines(appSrc)})`);
    assert.equal(SHELL_ROUTES.length, 6);
    assert.deepEqual(
      SHELL_ROUTES.map((r) => r.id),
      ['dashboard', 'disputes', 'approvals', 'replay', 'rules', 'audit'],
    );
  });

  it('defines Dark and Light theme tokens, focus rings, and reduced-motion rules', () => {
    for (const token of ['#0B0C10', '#14171F', '#1C212B', '#F8FAFC', '#FFFFFF', '#F1F5F9']) {
      assert.ok(DESIGN_TOKENS_CSS.includes(token), `missing theme token ${token}`);
    }
    assert.ok(DESIGN_TOKENS_CSS.includes(':focus-visible'));
    assert.ok(DESIGN_TOKENS_CSS.includes('prefers-reduced-motion: reduce'));
    assert.ok(DESIGN_TOKENS_CSS.includes('tabular-nums'));
  });
});

describe('Deterministic synthetic sandbox fixtures', () => {
  it('blocks production execution and produces identical isolated snapshots', () => {
    assert.throws(() => assertNonProductionEnvironment('production'));
    assert.throws(() => assertNonProductionEnvironment('PROD'));
    const first = createSandboxDataset('sandbox');
    const second = createSandboxDataset('sandbox');
    assert.deepEqual(first, second);
    assert.notEqual(first.batches.items, second.batches.items);
    assert.equal(first.status.active_mode, 'SANDBOX');
  });

  it('maintains exact int64 string micros arithmetic across all batches and replay', () => {
    const ds = createSandboxDataset('test');
    assert.equal(ds.batches.items.length, 5);
    for (const b of ds.batches.items) {
      assert.equal(b.is_synthetic, true);
      assert.equal(isValidMicrosString(b.net_micros), true);
      assert.equal(isValidMicrosString(b.variance_micros), true);
      const net = computeNetMicros(b);
      assert.deepEqual(net, { ok: true, value: b.net_micros });
      const variance = computeVarianceMicros(b.net_micros, b.expected_net_micros);
      assert.deepEqual(variance, { ok: true, value: b.variance_micros });
    }
    assert.ok(ds.batches.items.some((b) => b.variance_micros === '0'));
    assert.ok(ds.batches.items.some((b) => b.variance_micros === '-4250'));
    assert.ok(ds.approvals.items.some((a) => a.maker_actor_id === SANDBOX_ACTIVE_ACTOR_ID));
    assert.ok(ds.approvals.items.some((a) => a.maker_actor_id !== SANDBOX_ACTIVE_ACTOR_ID));
    const replay = ds.replays['sbx-batch-1002'];
    assert.ok(replay);
    assert.equal(replay.checksum_verified, true);
    assert.equal(replay.variance_delta_micros, '0');
    assert.equal(ds.shadowPreview.ledger_writes, 0);
    assert.equal(ds.auditLogs.chain_verified, true);
  });
});

describe('Shell AsyncState discriminated-union transitions', () => {
  it('starts all views in IDLE and populates all 6 views on one-click Sandbox load', () => {
    const idle = createEmptySlices();
    assert.equal(idle.batches.status, 'IDLE');
    assert.equal(idle.selectedBatch.status, 'IDLE');
    assert.equal(idle.approvals.status, 'IDLE');
    assert.equal(idle.replay.status, 'IDLE');
    assert.equal(idle.rules.status, 'IDLE');
    assert.equal(idle.audit.status, 'IDLE');

    const populated = applySandboxDataset(idle, createSandboxDataset('sandbox'));
    assert.equal(populated.batches.status, 'SUCCESS');
    assert.equal(populated.selectedBatch.status, 'SUCCESS');
    assert.equal(populated.approvals.status, 'SUCCESS');
    assert.equal(populated.replay.status, 'SUCCESS');
    assert.equal(populated.rules.status, 'SUCCESS');
    assert.equal(populated.shadow.status, 'SUCCESS');
    assert.equal(populated.audit.status, 'SUCCESS');
    assert.equal(populated.sandbox.status, 'SUCCESS');
  });

  it('cycles deterministically through IDLE, INITIALIZING, PROCESSING, SUCCESS, and FAILURE', () => {
    const ds = createSandboxDataset('sandbox');
    let state: AsyncState<BatchListResponse> = createIdleState();
    assert.equal(state.status, 'IDLE');
    state = transitionAsyncState(state, { type: 'START', message: 'Initializing…' });
    assert.equal(state.status, 'INITIALIZING');
    state = transitionAsyncState(state, { type: 'RESOLVE', data: ds.batches });
    assert.equal(state.status, 'SUCCESS');
    state = transitionAsyncState(state, { type: 'START', message: 'Refreshing…', idempotencyKey: 'idem-sbx' });
    assert.equal(state.status, 'PROCESSING');
    state = transitionAsyncState(state, {
      type: 'FAIL', code: 'NETWORK_ERROR', title: 'Could not reach server',
      message: 'Connection dropped.', retryable: true, correlationId: 'corr-sbx',
    });
    assert.equal(state.status, 'FAILURE');
    assert.equal(state.retryable, true);
    const recovered = resolveSlice(state, 'Retrying…', ds.batches);
    assert.equal(recovered.status, 'SUCCESS');
  });
});
