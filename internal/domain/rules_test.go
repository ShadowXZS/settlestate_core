package domain_test

import (
	"math"
	"testing"
	"time"

	"settlestate-core/internal/domain"
)

func TestRuleConfig_Validation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		mutate   func(*domain.RuleConfig)
		wantCode domain.ErrorCode
	}{
		{"valid config -> ok", func(*domain.RuleConfig) {}, ""},
		{"empty version -> validation", func(r *domain.RuleConfig) { r.RuleVersionID = "" }, domain.ErrCodeValidation},
		{"bad currency -> validation", func(r *domain.RuleConfig) { r.Currency = "us" }, domain.ErrCodeValidation},
		{"negative tolerance -> validation", func(r *domain.RuleConfig) { r.ToleranceMicros = -1 }, domain.ErrCodeValidation},
		{"negative threshold -> validation", func(r *domain.RuleConfig) { r.ApprovalThresholdMicros = -1 }, domain.ErrCodeValidation},
		{"bad cutoff format -> validation", func(r *domain.RuleConfig) { r.CutoffTimeLocal = "25:00" }, domain.ErrCodeValidation},
		{"bad cutoff separator -> validation", func(r *domain.RuleConfig) { r.CutoffTimeLocal = "1700" }, domain.ErrCodeValidation},
		{"bad timezone -> validation", func(r *domain.RuleConfig) { r.CutoffTimezone = "Mars/Olympus" }, domain.ErrCodeValidation},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := defaultRuleConfig()
			tc.mutate(&cfg)
			err := cfg.Validate()
			if tc.wantCode == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantCode != "" && !domain.IsCode(err, tc.wantCode) {
				t.Fatalf("got err=%v, want code %s", err, tc.wantCode)
			}
		})
	}
}

func TestRuleConfig_ToleranceAndRecommendedState(t *testing.T) {
	t.Parallel()
	cfg := defaultRuleConfig()
	cases := []struct {
		name      string
		variance  domain.Micros
		wantState domain.BatchState
		wantCode  domain.ErrorCode
	}{
		{"zero variance -> MATCHED", 0, domain.StateMatched, ""},
		{"exact positive tolerance -> MATCHED", 100_000, domain.StateMatched, ""},
		{"exact negative tolerance -> MATCHED", -100_000, domain.StateMatched, ""},
		{"above tolerance -> VARIANCE_HOLD", 100_001, domain.StateVarianceHold, ""},
		{"below negative tolerance -> VARIANCE_HOLD", -100_001, domain.StateVarianceHold, ""},
		{"min int64 variance -> overflow", domain.Micros(math.MinInt64), "", domain.ErrCodeOverflow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := cfg.RecommendedState(tc.variance)
			if tc.wantCode != "" {
				if !domain.IsCode(err, tc.wantCode) {
					t.Fatalf("got err=%v, want code %s", err, tc.wantCode)
				}
				return
			}
			if err != nil || got != tc.wantState {
				t.Fatalf("got %s err=%v, want %s nil", got, err, tc.wantState)
			}
		})
	}
}

func TestRuleConfig_IsAfterCutoff(t *testing.T) {
	t.Parallel()
	cfg := defaultRuleConfig()
	cfg.CutoffTimeLocal = "17:00"
	cfg.CutoffTimezone = "America/New_York"

	cases := []struct {
		name string
		at   time.Time
		want bool
	}{
		{"zero time -> false", time.Time{}, false},
		{"before EST cutoff -> false", time.Date(2026, 12, 25, 21, 59, 0, 0, time.UTC), false},
		{"exact EST cutoff -> false", time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC), false},
		{"one second after EST cutoff -> true", time.Date(2026, 12, 25, 22, 0, 1, 0, time.UTC), true},
		{"after EST cutoff -> true", time.Date(2026, 12, 25, 23, 15, 0, 0, time.UTC), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := cfg.IsAfterCutoff(tc.at)
			if err != nil || got != tc.want {
				t.Fatalf("got %t err=%v, want %t nil", got, err, tc.want)
			}
		})
	}
}

func TestClassifyRootCause_AllDiagnosticCategories(t *testing.T) {
	t.Parallel()
	cfg := defaultRuleConfig()
	beforeCutoff := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	afterCutoff := time.Date(2026, 12, 25, 23, 59, 30, 0, time.UTC)

	cases := []struct {
		name       string
		deltas     domain.LedgerDeltas
		variance   domain.Micros
		at         time.Time
		wantTag    domain.RootCauseTag
		wantReason string
	}{
		{"within tolerance -> UNCLASSIFIED empty", domain.LedgerDeltas{Fee: -10}, 50_000, beforeCutoff, domain.RootCauseUnclassified, ""},
		{"chargeback -> CHARGEBACK_DEBIT", domain.LedgerDeltas{Chargeback: -500_000}, -500_000, beforeCutoff, domain.RootCauseChargebackDebit, domain.ReasonChargebackDebit},
		{"refund -> MISSING_REFUND_LEG", domain.LedgerDeltas{Refund: -250_000}, -250_000, beforeCutoff, domain.RootCauseUnmatchedRefund, domain.ReasonMissingRefundLeg},
		{"reserve -> RESERVE_WITHHELD", domain.LedgerDeltas{Reserve: -300_000}, -300_000, beforeCutoff, domain.RootCauseReserveHold, domain.ReasonReserveWithheld},
		{"fee -> FEE_MISMATCH", domain.LedgerDeltas{Fee: -200_000}, -200_000, beforeCutoff, domain.RootCauseFeeDiscrepancy, domain.ReasonFeeMismatch},
		{"after cutoff -> CUTOFF_TIMING_DRIFT", domain.LedgerDeltas{Gross: 500_000}, 500_000, afterCutoff, domain.RootCauseTimingCutoff, domain.ReasonCutoffTimingDrift},
		{"adjustment -> UNMAPPED_ADJUSTMENT", domain.LedgerDeltas{Adjustment: 400_000}, 400_000, beforeCutoff, domain.RootCauseManualAdjustment, domain.ReasonUnmappedAdjustment},
		{"unexplained -> UNMAPPED_ADJUSTMENT", domain.LedgerDeltas{}, 400_000, beforeCutoff, domain.RootCauseUnclassified, domain.ReasonUnmappedAdjustment},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := domain.ClassifyRootCause(tc.deltas, tc.variance, tc.at, cfg)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Tag != tc.wantTag || got.ReasonCode != tc.wantReason {
				t.Fatalf("got %+v, want tag=%s reason=%q", got, tc.wantTag, tc.wantReason)
			}
		})
	}
}
