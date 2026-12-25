// Package domain defines pure, clock-free settlement types and typed errors.
package domain

import (
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	MicrosPerUnit int64 = 1_000_000 // Exact scale factor ($1.00 = 1,000,000 micros).
	fracDigits          = 6
	maxIntDigits        = 19
	currencyLen         = 3
)

type Micros int64     // Exact signed int64 monetary amount in micro-units.
type Currency string  // Canonical uppercase ISO-4217 three-letter currency code.
type Money struct {
	Amount   Micros
	Currency Currency
}
type LedgerDeltas struct {
	Gross, Fee, Refund, Chargeback, Reserve, Adjustment Micros
}
type CurrencyBuckets struct {
	totals map[Currency]LedgerDeltas
}

// NewCurrencyBuckets constructs an empty currency-partitioned bucket map.
func NewCurrencyBuckets() CurrencyBuckets { return CurrencyBuckets{totals: make(map[Currency]LedgerDeltas)} }

// ParseCurrency validates an uppercase 3-letter ASCII currency code.
func ParseCurrency(raw string) (Currency, error) {
	if len(raw) != currencyLen {
		return "", NewValidationError("currency must be a 3-letter uppercase ISO code", ErrorDetail{Field: "currency", Reason: "must have length 3"})
	}
	for i := 0; i < currencyLen; i++ {
		if raw[i] < 'A' || raw[i] > 'Z' {
			return "", NewValidationError("currency must contain only uppercase ASCII letters", ErrorDetail{Field: "currency", Reason: "must match ^[A-Z]{3}$"})
		}
	}
	return Currency(raw), nil
}

// ParseMicros parses a canonical base-10 integer micro-unit string into Micros.
func ParseMicros(raw string) (Micros, error) {
	if raw == "" || raw == "-0" {
		return 0, NewValidationError("invalid micros string", ErrorDetail{Field: "micros", Reason: "must be a canonical integer string"})
	}
	digits := raw
	if raw[0] == '-' {
		digits = raw[1:]
	}
	if !isCanonicalDigits(digits) {
		return 0, NewValidationError("invalid micros string", ErrorDetail{Field: "micros", Reason: "must match ^-?(0|[1-9][0-9]{0,18})$"})
	}
	val, err := strconv.ParseInt(raw, 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		return 0, NewOverflowError("parse")
	}
	if err != nil {
		return 0, NewValidationError("invalid micros string", ErrorDetail{Field: "micros", Reason: "unparseable integer"})
	}
	return Micros(val), nil
}

func isCanonicalDigits(digits string) bool {
	if len(digits) == 0 || len(digits) > maxIntDigits || (len(digits) > 1 && digits[0] == '0') {
		return false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	return true
}

// String returns the canonical base-10 integer string encoding of m.
func (m Micros) String() string { return strconv.FormatInt(int64(m), 10) }

// FormatDecimal formats m as a fixed 6-decimal string using integer math only.
func (m Micros) FormatDecimal() string {
	v := int64(m)
	sign, q, r := "", v/MicrosPerUnit, v%MicrosPerUnit
	if v < 0 {
		sign, q, r = "-", -q, -r
	}
	frac := strconv.FormatInt(r, 10)
	if len(frac) < fracDigits {
		frac = strings.Repeat("0", fracDigits-len(frac)) + frac
	}
	return sign + strconv.FormatInt(q, 10) + "." + frac
}

// AddChecked adds two Micros values with strict int64 overflow/underflow guards.
func AddChecked(a, b Micros) (Micros, error) {
	if (b > 0 && a > Micros(math.MaxInt64)-b) || (b < 0 && a < Micros(math.MinInt64)-b) {
		return 0, NewOverflowError("add")
	}
	return a + b, nil
}

// SubChecked subtracts b from a with strict int64 overflow/underflow guards.
func SubChecked(a, b Micros) (Micros, error) {
	if (b < 0 && a > Micros(math.MaxInt64)+b) || (b > 0 && a < Micros(math.MinInt64)+b) {
		return 0, NewOverflowError("sub")
	}
	return a - b, nil
}

// MulChecked multiplies two Micros values with strict int64 overflow guards.
func MulChecked(a, b Micros) (Micros, error) {
	if a == 0 || b == 0 {
		return 0, nil
	}
	minVal := Micros(math.MinInt64)
	if (a == -1 && b == minVal) || (b == -1 && a == minVal) {
		return 0, NewOverflowError("mul")
	}
	res := a * b
	if res/a != b {
		return 0, NewOverflowError("mul")
	}
	return res, nil
}

// AbsChecked returns the non-negative magnitude of a, rejecting math.MinInt64.
func AbsChecked(a Micros) (Micros, error) {
	if a == Micros(math.MinInt64) {
		return 0, NewOverflowError("abs")
	}
	if a < 0 {
		return -a, nil
	}
	return a, nil
}

// AddMoneyChecked adds two Money values only when their currencies match.
func AddMoneyChecked(a, b Money) (Money, error) { return applyMoneyOp(a, b, AddChecked) }

// SubMoneyChecked subtracts b from a only when their currencies match.
func SubMoneyChecked(a, b Money) (Money, error) { return applyMoneyOp(a, b, SubChecked) }

func applyMoneyOp(a, b Money, op func(Micros, Micros) (Micros, error)) (Money, error) {
	curA, err := ParseCurrency(string(a.Currency))
	if err != nil {
		return Money{}, err
	}
	curB, err := ParseCurrency(string(b.Currency))
	if err != nil {
		return Money{}, err
	}
	if curA != curB {
		return Money{}, NewValidationError("currency mismatch prevents cross-currency arithmetic", ErrorDetail{Field: "currency", Reason: "currencies must match"})
	}
	amt, err := op(a.Amount, b.Amount)
	if err != nil {
		return Money{}, err
	}
	return Money{Amount: amt, Currency: curA}, nil
}

// AddChecked adds all six signed micro-unit buckets atomically.
func (d LedgerDeltas) AddChecked(o LedgerDeltas) (LedgerDeltas, error) {
	var out LedgerDeltas
	pairs := []struct{ dst *Micros; a, b Micros }{
		{&out.Gross, d.Gross, o.Gross}, {&out.Fee, d.Fee, o.Fee},
		{&out.Refund, d.Refund, o.Refund}, {&out.Chargeback, d.Chargeback, o.Chargeback},
		{&out.Reserve, d.Reserve, o.Reserve}, {&out.Adjustment, d.Adjustment, o.Adjustment},
	}
	for _, p := range pairs {
		v, err := AddChecked(p.a, p.b)
		if err != nil {
			return LedgerDeltas{}, err
		}
		*p.dst = v
	}
	return out, nil
}

// NetMicros sums all six signed buckets using checked int64 arithmetic.
func (d LedgerDeltas) NetMicros() (Micros, error) {
	total := Micros(0)
	for _, leg := range []Micros{d.Gross, d.Fee, d.Refund, d.Chargeback, d.Reserve, d.Adjustment} {
		next, err := AddChecked(total, leg)
		if err != nil {
			return 0, err
		}
		total = next
	}
	return total, nil
}

// VarianceMicros computes actualNet - expectedNet with checked int64 math.
func VarianceMicros(actualNet, expectedNet Micros) (Micros, error) { return SubChecked(actualNet, expectedNet) }

// Get returns the current totals for cur without allocating a new partition.
func (b CurrencyBuckets) Get(cur Currency) LedgerDeltas {
	if b.totals == nil {
		return LedgerDeltas{}
	}
	return b.totals[cur]
}

// Currencies returns all populated currencies sorted alphabetically.
func (b CurrencyBuckets) Currencies() []Currency {
	keys := make([]Currency, 0, len(b.totals))
	for k := range b.totals {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

// Apply atomically adds delta into cur's partition after currency validation.
func (b *CurrencyBuckets) Apply(cur Currency, delta LedgerDeltas) error {
	validCur, err := ParseCurrency(string(cur))
	if err != nil {
		return err
	}
	if b.totals == nil {
		b.totals = make(map[Currency]LedgerDeltas)
	}
	next, err := b.totals[validCur].AddChecked(delta)
	if err != nil {
		return err
	}
	b.totals[validCur] = next
	return nil
}

// Clone returns an isolated copy of the currency-partitioned buckets.
func (b CurrencyBuckets) Clone() CurrencyBuckets {
	cp := NewCurrencyBuckets()
	for cur, d := range b.totals {
		cp.totals[cur] = d
	}
	return cp
}
