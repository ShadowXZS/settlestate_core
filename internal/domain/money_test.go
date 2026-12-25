package domain_test

import (
	"math"
	"testing"

	"settlestate-core/internal/domain"
)

func parseMicrosCases() []struct {
	name, input string
	want        domain.Micros
	wantCode    domain.ErrorCode
} {
	return []struct {
		name, input string
		want        domain.Micros
		wantCode    domain.ErrorCode
	}{
		{"zero -> 0", "0", 0, ""},
		{"positive unit -> 1000000", "1000000", 1_000_000, ""},
		{"negative unit -> -15000000", "-15000000", -15_000_000, ""},
		{"max int64 -> exact", "9223372036854775807", domain.Micros(math.MaxInt64), ""},
		{"min int64 -> exact", "-9223372036854775808", domain.Micros(math.MinInt64), ""},
		{"empty -> validation error", "", 0, domain.ErrCodeValidation},
		{"negative zero -> validation error", "-0", 0, domain.ErrCodeValidation},
		{"leading plus -> validation error", "+100", 0, domain.ErrCodeValidation},
		{"leading zero -> validation error", "0100", 0, domain.ErrCodeValidation},
		{"decimal string -> validation error", "1.00", 0, domain.ErrCodeValidation},
		{"whitespace -> validation error", " 100", 0, domain.ErrCodeValidation},
		{"alpha -> validation error", "12a", 0, domain.ErrCodeValidation},
		{"above max int64 -> overflow error", "9223372036854775808", 0, domain.ErrCodeOverflow},
		{"below min int64 -> overflow error", "-9223372036854775809", 0, domain.ErrCodeOverflow},
	}
}

func TestParseMicros_ValidAndInvalidInputs(t *testing.T) {
	t.Parallel()
	for _, tc := range parseMicrosCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := domain.ParseMicros(tc.input)
			if tc.wantCode != "" {
				if !domain.IsCode(err, tc.wantCode) {
					t.Fatalf("got err=%v, want code %s", err, tc.wantCode)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %d err=%v, want %d nil", got, err, tc.want)
			}
		})
	}
}

func TestMicros_FormatDecimalAndString(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		value       domain.Micros
		wantRaw     string
		wantDecimal string
	}{
		{"zero -> 0.000000", 0, "0", "0.000000"},
		{"one dollar -> 1.000000", 1_000_000, "1000000", "1.000000"},
		{"sub-dollar negative -> -0.000005", -5, "-5", "-0.000005"},
		{"max int64 -> exact decimal", domain.Micros(math.MaxInt64), "9223372036854775807", "9223372036854.775807"},
		{"min int64 -> exact decimal", domain.Micros(math.MinInt64), "-9223372036854775808", "-9223372036854.775808"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.value.String(); got != tc.wantRaw {
				t.Fatalf("String() got %q, want %q", got, tc.wantRaw)
			}
			if got := tc.value.FormatDecimal(); got != tc.wantDecimal {
				t.Fatalf("FormatDecimal() got %q, want %q", got, tc.wantDecimal)
			}
		})
	}
}

type arithmeticCase struct {
	name, op string
	a, b     domain.Micros
	want     domain.Micros
	wantCode domain.ErrorCode
}

func arithmeticCases() []arithmeticCase {
	maxV, minV := domain.Micros(math.MaxInt64), domain.Micros(math.MinInt64)
	return []arithmeticCase{
		{"add normal -> sum", "add", 1_000_000, -250_000, 750_000, ""},
		{"add max+0 -> max", "add", maxV, 0, maxV, ""},
		{"add max+min -> -1", "add", maxV, minV, -1, ""},
		{"add max+1 -> overflow", "add", maxV, 1, 0, domain.ErrCodeOverflow},
		{"add min-1 -> overflow", "add", minV, -1, 0, domain.ErrCodeOverflow},
		{"sub normal -> diff", "sub", 500_000, 750_000, -250_000, ""},
		{"sub min-min -> 0", "sub", minV, minV, 0, ""},
		{"sub -1-min -> max", "sub", -1, minV, maxV, ""},
		{"sub 0-min -> overflow", "sub", 0, minV, 0, domain.ErrCodeOverflow},
		{"sub min-1 -> overflow", "sub", minV, 1, 0, domain.ErrCodeOverflow},
		{"sub max-(-1) -> overflow", "sub", maxV, -1, 0, domain.ErrCodeOverflow},
		{"mul zero -> 0", "mul", maxV, 0, 0, ""},
		{"mul normal -> product", "mul", -1_000_000, 3, -3_000_000, ""},
		{"mul min*-1 -> overflow", "mul", minV, -1, 0, domain.ErrCodeOverflow},
		{"mul -1*min -> overflow", "mul", -1, minV, 0, domain.ErrCodeOverflow},
		{"mul max*2 -> overflow", "mul", maxV, 2, 0, domain.ErrCodeOverflow},
		{"mul min*2 -> overflow", "mul", minV, 2, 0, domain.ErrCodeOverflow},
		{"abs negative -> positive", "abs", -42, 0, 42, ""},
		{"abs min -> overflow", "abs", minV, 0, 0, domain.ErrCodeOverflow},
	}
}

func TestCheckedArithmetic_BoundariesAndOverflows(t *testing.T) {
	t.Parallel()
	for _, tc := range arithmeticCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := runArithmeticOp(tc.op, tc.a, tc.b)
			if tc.wantCode != "" {
				if !domain.IsCode(err, tc.wantCode) {
					t.Fatalf("got err=%v, want code %s", err, tc.wantCode)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %d err=%v, want %d nil", got, err, tc.want)
			}
		})
	}
}

func runArithmeticOp(op string, a, b domain.Micros) (domain.Micros, error) {
	switch op {
	case "add":
		return domain.AddChecked(a, b)
	case "sub":
		return domain.SubChecked(a, b)
	case "mul":
		return domain.MulChecked(a, b)
	default:
		return domain.AbsChecked(a)
	}
}

func TestCurrencyBuckets_PartitioningAndValidation(t *testing.T) {
	t.Parallel()
	buckets := domain.NewCurrencyBuckets()
	if err := buckets.Apply("USD", domain.LedgerDeltas{Gross: 10_000_000, Fee: -300_000}); err != nil {
		t.Fatalf("unexpected USD apply error: %v", err)
	}
	if err := buckets.Apply("EUR", domain.LedgerDeltas{Gross: 5_000_000, Reserve: -500_000}); err != nil {
		t.Fatalf("unexpected EUR apply error: %v", err)
	}
	if err := buckets.Apply("usd", domain.LedgerDeltas{Gross: 1}); !domain.IsCode(err, domain.ErrCodeValidation) {
		t.Fatalf("lowercase currency got err=%v, want VALIDATION_ERROR", err)
	}
	curs := buckets.Currencies()
	if len(curs) != 2 || curs[0] != "EUR" || curs[1] != "USD" {
		t.Fatalf("got currencies %v, want [EUR USD]", curs)
	}
	usdNet, err := buckets.Get("USD").NetMicros()
	if err != nil || usdNet != 9_700_000 {
		t.Fatalf("USD net got %d err=%v, want 9700000 nil", usdNet, err)
	}
	eurNet, err := buckets.Get("EUR").NetMicros()
	if err != nil || eurNet != 4_500_000 {
		t.Fatalf("EUR net got %d err=%v, want 4500000 nil", eurNet, err)
	}
}

func TestCurrencyBuckets_AtomicOverflowRejection(t *testing.T) {
	t.Parallel()
	buckets := domain.NewCurrencyBuckets()
	_ = buckets.Apply("USD", domain.LedgerDeltas{Gross: 100, Fee: domain.Micros(math.MaxInt64)})
	err := buckets.Apply("USD", domain.LedgerDeltas{Gross: 50, Fee: 1})
	if !domain.IsCode(err, domain.ErrCodeOverflow) {
		t.Fatalf("got err=%v, want OVERFLOW_ERROR", err)
	}
	if got := buckets.Get("USD").Gross; got != 100 {
		t.Fatalf("partial mutation leaked: gross=%d, want 100", got)
	}
}

func TestMoneyArithmetic_RejectsCrossCurrency(t *testing.T) {
	t.Parallel()
	usd := domain.Money{Amount: 1_000_000, Currency: "USD"}
	eur := domain.Money{Amount: 1_000_000, Currency: "EUR"}
	if _, err := domain.AddMoneyChecked(usd, eur); !domain.IsCode(err, domain.ErrCodeValidation) {
		t.Fatalf("add mismatch got err=%v, want VALIDATION_ERROR", err)
	}
	if _, err := domain.SubMoneyChecked(usd, eur); !domain.IsCode(err, domain.ErrCodeValidation) {
		t.Fatalf("sub mismatch got err=%v, want VALIDATION_ERROR", err)
	}
	sum, err := domain.AddMoneyChecked(usd, domain.Money{Amount: 500_000, Currency: "USD"})
	if err != nil || sum.Amount != 1_500_000 || sum.Currency != "USD" {
		t.Fatalf("same-currency add got %+v err=%v", sum, err)
	}
}
