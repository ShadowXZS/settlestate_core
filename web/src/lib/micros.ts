import type { CurrencyCode, LedgerDeltas, MicrosString } from '../types/ledger.ts';

export const MICROS_PER_UNIT = 1_000_000n;
export const INT64_MIN = -9223372036854775808n;
export const INT64_MAX = 9223372036854775807n;

const CANONICAL_MICROS_RE = /^-?(0|[1-9][0-9]{0,18})$/;
const CURRENCY_CODE_RE = /^[A-Z]{3}$/;
const UNICODE_MINUS = '\u2212';

export interface MicrosParseResult {
  readonly ok: true;
  readonly value: bigint;
}

export interface MicrosErrorResult {
  readonly ok: false;
  readonly code: 'VALIDATION_ERROR' | 'OVERFLOW_ERROR';
  readonly message: string;
}

export type MicrosOutcome<T> = { readonly ok: true; readonly value: T } | MicrosErrorResult;

export function isValidMicrosString(raw: string): boolean {
  if (!CANONICAL_MICROS_RE.test(raw) || raw === '-0') {
    return false;
  }
  const parsed = BigInt(raw);
  return parsed >= INT64_MIN && parsed <= INT64_MAX;
}

export function parseMicros(raw: string): MicrosOutcome<bigint> {
  if (raw === '' || raw === '-0' || !CANONICAL_MICROS_RE.test(raw)) {
    return { ok: false, code: 'VALIDATION_ERROR', message: 'Amount must be a canonical integer string.' };
  }
  const value = BigInt(raw);
  if (value < INT64_MIN || value > INT64_MAX) {
    return { ok: false, code: 'OVERFLOW_ERROR', message: 'Amount exceeds exact int64 micro-unit limits.' };
  }
  return { ok: true, value };
}

function checkInt64Range(value: bigint): MicrosOutcome<MicrosString> {
  if (value < INT64_MIN || value > INT64_MAX) {
    return { ok: false, code: 'OVERFLOW_ERROR', message: 'Calculation exceeds exact int64 micro-unit limits.' };
  }
  return { ok: true, value: value.toString(10) };
}

export function addMicros(a: MicrosString, b: MicrosString): MicrosOutcome<MicrosString> {
  const left = parseMicros(a);
  if (!left.ok) {
    return left;
  }
  const right = parseMicros(b);
  if (!right.ok) {
    return right;
  }
  return checkInt64Range(left.value + right.value);
}

export function subMicros(a: MicrosString, b: MicrosString): MicrosOutcome<MicrosString> {
  const left = parseMicros(a);
  if (!left.ok) {
    return left;
  }
  const right = parseMicros(b);
  if (!right.ok) {
    return right;
  }
  return checkInt64Range(left.value - right.value);
}

export function absMicros(raw: MicrosString): MicrosOutcome<MicrosString> {
  const parsed = parseMicros(raw);
  if (!parsed.ok) {
    return parsed;
  }
  if (parsed.value === INT64_MIN) {
    return { ok: false, code: 'OVERFLOW_ERROR', message: 'Absolute value of minimum int64 overflows.' };
  }
  return { ok: true, value: (parsed.value < 0n ? -parsed.value : parsed.value).toString(10) };
}

export function compareMicros(a: MicrosString, b: MicrosString): MicrosOutcome<-1 | 0 | 1> {
  const left = parseMicros(a);
  if (!left.ok) {
    return left;
  }
  const right = parseMicros(b);
  if (!right.ok) {
    return right;
  }
  if (left.value < right.value) {
    return { ok: true, value: -1 };
  }
  return { ok: true, value: left.value > right.value ? 1 : 0 };
}

export function computeNetMicros(deltas: LedgerDeltas): MicrosOutcome<MicrosString> {
  const legs: ReadonlyArray<MicrosString> = [
    deltas.gross_micros,
    deltas.fee_micros,
    deltas.refund_micros,
    deltas.chargeback_micros,
    deltas.reserve_micros,
    deltas.adjustment_micros,
  ];
  let total: MicrosString = '0';
  for (const leg of legs) {
    const next = addMicros(total, leg);
    if (!next.ok) {
      return next;
    }
    total = next.value;
  }
  return { ok: true, value: total };
}

export function computeVarianceMicros(
  actualNet: MicrosString,
  expectedNet: MicrosString,
): MicrosOutcome<MicrosString> {
  return subMicros(actualNet, expectedNet);
}

function groupDigits(digits: string): string {
  let out = '';
  for (let i = 0; i < digits.length; i += 1) {
    if (i > 0 && (digits.length - i) % 3 === 0) {
      out += ',';
    }
    out += digits[i];
  }
  return out;
}

function splitParts(value: bigint): { readonly negative: boolean; readonly whole: string; readonly frac: string } {
  const negative = value < 0n;
  const magnitude = negative ? -value : value;
  const whole = (magnitude / MICROS_PER_UNIT).toString(10);
  const rem = (magnitude % MICROS_PER_UNIT).toString(10).padStart(6, '0');
  return { negative, whole, frac: rem };
}

function formatFraction(frac: string): string {
  return frac.endsWith('0000') ? frac.slice(0, 2) : frac;
}

export function formatRawMicros(raw: MicrosString): string {
  const parsed = parseMicros(raw);
  if (!parsed.ok) {
    return 'INVALID';
  }
  if (parsed.value === 0n) {
    return '0 micros';
  }
  const absDigits = (parsed.value < 0n ? -parsed.value : parsed.value).toString(10);
  const sign = parsed.value < 0n ? UNICODE_MINUS : '';
  return `${sign}${groupDigits(absDigits)} micros`;
}

export function formatMicrosDecimal(raw: MicrosString): string {
  const parsed = parseMicros(raw);
  if (!parsed.ok) {
    return 'INVALID';
  }
  const { negative, whole, frac } = splitParts(parsed.value);
  const sign = negative ? UNICODE_MINUS : '';
  return `${sign}${groupDigits(whole)}.${formatFraction(frac)}`;
}

export function formatMicrosDisplay(raw: MicrosString, currency: CurrencyCode, exact = false): string {
  if (!CURRENCY_CODE_RE.test(currency)) {
    return 'INVALID';
  }
  const parsed = parseMicros(raw);
  if (!parsed.ok) {
    return 'INVALID';
  }
  const base = `${currency} ${formatMicrosDecimal(raw)}`;
  return exact ? `${base} (${formatRawMicros(raw)})` : base;
}

export function formatMicrosDelta(raw: MicrosString, currency?: CurrencyCode, exact = false): string {
  const parsed = parseMicros(raw);
  if (!parsed.ok) {
    return 'INVALID';
  }
  if (parsed.value === 0n) {
    return '0 micros';
  }
  const prefix = parsed.value > 0n ? '+' : '';
  const decimal = `${prefix}${formatMicrosDecimal(raw)}`;
  const withCode = currency && CURRENCY_CODE_RE.test(currency) ? `${currency} ${decimal}` : decimal;
  if (!exact) {
    return withCode;
  }
  const rawSigned = `${prefix}${formatRawMicros(raw)}`;
  return `${withCode} (${rawSigned})`;
}

export function formatMicrosAriaLabel(raw: MicrosString, currency: CurrencyCode): string {
  const parsed = parseMicros(raw);
  if (!parsed.ok || !CURRENCY_CODE_RE.test(currency)) {
    return 'Invalid monetary amount';
  }
  if (parsed.value === 0n) {
    return `0.00 ${currency}, zero micros`;
  }
  const direction = parsed.value < 0n ? 'Minus ' : '';
  const mag = (parsed.value < 0n ? -parsed.value : parsed.value).toString(10);
  const { whole, frac } = splitParts(parsed.value < 0n ? -parsed.value : parsed.value);
  return `${direction}${groupDigits(whole)}.${formatFraction(frac)} ${currency}, or ${direction.toLowerCase()}${groupDigits(mag)} micros`;
}

export function sumMicros(values: ReadonlyArray<MicrosString>): MicrosOutcome<MicrosString> {
  let acc: MicrosString = '0';
  for (const val of values) {
    const next = addMicros(acc, val);
    if (!next.ok) {
      return next;
    }
    acc = next.value;
  }
  return { ok: true, value: acc };
}
