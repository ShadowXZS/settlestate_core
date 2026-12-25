import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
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

describe('BigInt exact micro-unit validation and arithmetic', () => {
  it('canonical micro strings -> accepted; malformed/out-of-range -> rejected', () => {
    const cases: ReadonlyArray<readonly [string, boolean]> = [
      ['0', true], ['1', true], ['-1', true], ['125000000', true],
      [INT64_MAX.toString(10), true], [INT64_MIN.toString(10), true],
      ['', false], ['-0', false], ['01', false], ['1.5', false],
      ['1e6', false], [' 100', false], ['9223372036854775808', false], ['-9223372036854775809', false],
    ];
    for (const [raw, want] of cases) {
      assert.equal(isValidMicrosString(raw), want, `micro string ${raw}`);
    }
    assert.equal(parseMicros('9223372036854775808').ok, false);
  });

  it('int64 boundary overflow -> OVERFLOW_ERROR without float drift', () => {
    const maxStr = INT64_MAX.toString(10);
    const minStr = INT64_MIN.toString(10);
    assert.deepEqual(addMicros(maxStr, '1'), {
      ok: false, code: 'OVERFLOW_ERROR', message: 'Calculation exceeds exact int64 micro-unit limits.',
    });
    assert.deepEqual(subMicros(minStr, '1'), {
      ok: false, code: 'OVERFLOW_ERROR', message: 'Calculation exceeds exact int64 micro-unit limits.',
    });
    assert.equal(absMicros(minStr).ok, false);
  });

  it('valid BigInt arithmetic -> exact sums, comparison, and magnitude', () => {
    assert.deepEqual(absMicros('-42000000'), { ok: true, value: '42000000' });
    assert.deepEqual(addMicros('9007199254740993', '2'), { ok: true, value: '9007199254740995' });
    assert.deepEqual(compareMicros('-10', '0'), { ok: true, value: -1 });
    assert.deepEqual(sumMicros(['1000000', '-250000', '500000']), { ok: true, value: '1250000' });
  });

  it('six-bucket net and variance -> exact integer results', () => {
    const net = computeNetMicros({
      gross_micros: '100000000', fee_micros: '-2900000', refund_micros: '-1000000',
      chargeback_micros: '0', reserve_micros: '-5000000', adjustment_micros: '100000',
    });
    assert.deepEqual(net, { ok: true, value: '91200000' });
    assert.deepEqual(computeVarianceMicros('91200000', '91200000'), { ok: true, value: '0' });
    assert.deepEqual(computeVarianceMicros('91200000', '91200001'), { ok: true, value: '-1' });
  });
});

describe('BigInt micro-unit formatting invariants', () => {
  it('display formatting -> ISO currency prefix, sub-cent preservation, and Unicode minus', () => {
    const cases: ReadonlyArray<readonly [string, string, string]> = [
      ['125000000', 'USD', 'USD 125.00'],
      ['125004250', 'USD', 'USD 125.004250'],
      ['-15000000', 'EUR', 'EUR \u221215.00'],
      ['0', 'USD', 'USD 0.00'],
    ];
    for (const [raw, cur, want] of cases) {
      assert.equal(formatMicrosDisplay(raw, cur), want);
    }
  });

  it('delta, raw, and ARIA formatting -> exact sign and grouping', () => {
    assert.equal(formatMicrosDelta('0'), '0 micros');
    assert.equal(formatMicrosDelta('500000', 'USD', true), 'USD +0.50 (+500,000 micros)');
    assert.equal(formatMicrosDelta('-500000', 'USD', true), 'USD \u22120.50 (\u2212500,000 micros)');
    assert.equal(formatRawMicros(INT64_MAX.toString(10)), '9,223,372,036,854,775,807 micros');
    assert.equal(formatRawMicros(INT64_MIN.toString(10)), '\u22129,223,372,036,854,775,808 micros');
    assert.equal(formatMicrosAriaLabel('0', 'USD'), '0.00 USD, zero micros');
  });
});
