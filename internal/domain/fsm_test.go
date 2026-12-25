package domain_test

import (
	"math"
	"testing"
	"time"

	"settlestate-core/internal/domain"
)

type fsmTransitionCase struct {
	name     string
	from, to domain.BatchState
	wantCode domain.ErrorCode
}

func fsmTransitionCases() []fsmTransitionCase {
	return []fsmTransitionCase{
		{"INGESTED -> MATCHED allowed", domain.StateIngested, domain.StateMatched, ""},
		{"INGESTED -> VARIANCE_HOLD allowed", domain.StateIngested, domain.StateVarianceHold, ""},
		{"VARIANCE_HOLD -> DISPUTED allowed", domain.StateVarianceHold, domain.StateDisputed, ""},
		{"VARIANCE_HOLD -> RESOLVED allowed", domain.StateVarianceHold, domain.StateResolved, ""},
		{"DISPUTED -> RESOLVED allowed", domain.StateDisputed, domain.StateResolved, ""},
		{"INGESTED -> RESOLVED rejected", domain.StateIngested, domain.StateResolved, domain.ErrCodeFSMInvalidTransition},
		{"INGESTED -> DISPUTED rejected", domain.StateIngested, domain.StateDisputed, domain.ErrCodeFSMInvalidTransition},
		{"MATCHED -> INGESTED rejected", domain.StateMatched, domain.StateIngested, domain.ErrCodeFSMInvalidTransition},
		{"MATCHED -> RESOLVED rejected", domain.StateMatched, domain.StateResolved, domain.ErrCodeFSMInvalidTransition},
		{"VARIANCE_HOLD -> INGESTED rejected", domain.StateVarianceHold, domain.StateIngested, domain.ErrCodeFSMInvalidTransition},
		{"VARIANCE_HOLD -> MATCHED rejected", domain.StateVarianceHold, domain.StateMatched, domain.ErrCodeFSMInvalidTransition},
		{"DISPUTED -> VARIANCE_HOLD rejected", domain.StateDisputed, domain.StateVarianceHold, domain.ErrCodeFSMInvalidTransition},
		{"DISPUTED -> MATCHED rejected", domain.StateDisputed, domain.StateMatched, domain.ErrCodeFSMInvalidTransition},
		{"RESOLVED -> DISPUTED rejected", domain.StateResolved, domain.StateDisputed, domain.ErrCodeFSMInvalidTransition},
		{"RESOLVED -> VARIANCE_HOLD rejected", domain.StateResolved, domain.StateVarianceHold, domain.ErrCodeFSMInvalidTransition},
		{"RESOLVED -> INGESTED rejected", domain.StateResolved, domain.StateIngested, domain.ErrCodeFSMInvalidTransition},
		{"INGESTED -> INGESTED self rejected", domain.StateIngested, domain.StateIngested, domain.ErrCodeFSMInvalidTransition},
		{"unknown source -> validation error", domain.BatchState("BOGUS"), domain.StateMatched, domain.ErrCodeValidation},
		{"unknown target -> validation error", domain.StateIngested, domain.BatchState("BOGUS"), domain.ErrCodeValidation},
	}
}

func TestFSM_TransitionMatrixEnforcement(t *testing.T) {
	t.Parallel()
	for _, tc := range fsmTransitionCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := domain.ValidateTransition(tc.from, tc.to)
			if tc.wantCode == "" {
				if err != nil || !domain.CanTransition(tc.from, tc.to) {
					t.Fatalf("expected allowed transition, got err=%v", err)
				}
				return
			}
			if !domain.IsCode(err, tc.wantCode) {
				t.Fatalf("got err=%v, want code %s", err, tc.wantCode)
			}
		})
	}
}

func TestPeriodLock_MonotonicTransitions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		from, to domain.PeriodLockState
		want     bool
	}{
		{"OPEN -> SOFT allowed", domain.PeriodOpen, domain.PeriodSoft, true},
		{"OPEN -> HARD allowed", domain.PeriodOpen, domain.PeriodHard, true},
		{"SOFT -> HARD allowed", domain.PeriodSoft, domain.PeriodHard, true},
		{"SOFT -> OPEN rejected", domain.PeriodSoft, domain.PeriodOpen, false},
		{"HARD -> SOFT rejected", domain.PeriodHard, domain.PeriodSoft, false},
		{"HARD -> OPEN rejected", domain.PeriodHard, domain.PeriodOpen, false},
		{"OPEN -> OPEN rejected", domain.PeriodOpen, domain.PeriodOpen, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := domain.CanTransitionPeriodLock(tc.from, tc.to); got != tc.want {
				t.Fatalf("got %t, want %t", got, tc.want)
			}
		})
	}
}

func defaultRuleConfig() domain.RuleConfig {
	return domain.RuleConfig{
		RuleVersionID:           "rule_v1",
		PSPSource:               "stripe",
		Currency:                "USD",
		ToleranceMicros:         100_000,
		ApprovalThresholdMicros: 10_000_000,
		CutoffTimeLocal:         "23:59",
		CutoffTimezone:          "UTC",
		ClearingSchedule:        "T+1_BUSINESS_DAY",
	}
}

func TestStep_AppliesValidTransitionAndAudit(t *testing.T) {
	t.Parallel()
	ev := domain.TransitionEvent{
		BatchID:        "batch_01",
		TenantID:       "tenant_acme",
		IdempotencyKey: "idem_01",
		TargetState:    domain.StateDisputed,
		ReasonCode:     "CHARGEBACK_DEBIT",
		ActorID:        "actor_1",
		ActorRole:      "reconciler",
		CorrelationID:  "corr_01",
		CurrentTotals:  domain.LedgerDeltas{Gross: 100_000_000, Fee: -2_000_000},
		Deltas:         domain.LedgerDeltas{Chargeback: -15_000_000},
		ExpectedNet:    98_000_000,
		EventTimeUTC:   time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	}
	res, err := domain.Step(domain.StateVarianceHold, ev, defaultRuleConfig())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.FromState != domain.StateVarianceHold || res.NextState != domain.StateDisputed {
		t.Fatalf("unexpected states: %s -> %s", res.FromState, res.NextState)
	}
	if res.NetMicros != 83_000_000 || res.VarianceMicros != -15_000_000 {
		t.Fatalf("got net=%d variance=%d, want 83000000/-15000000", res.NetMicros, res.VarianceMicros)
	}
	if !res.RequiresApproval || res.Audit.Outcome != "PENDING_APPROVAL" {
		t.Fatalf("expected approval required, got %+v", res)
	}
	if res.RootCauseTag != domain.RootCauseChargebackDebit {
		t.Fatalf("got root cause %q, want CHARGEBACK_DEBIT", res.RootCauseTag)
	}
}

func TestStep_RejectsInvalidInputsAndOverflow(t *testing.T) {
	t.Parallel()
	rules := defaultRuleConfig()
	base := domain.TransitionEvent{
		BatchID:        "batch_01",
		TenantID:       "tenant_acme",
		IdempotencyKey: "idem_01",
		TargetState:    domain.StateResolved,
		ReasonCode:     "MANUAL_FIX",
		CurrentTotals:  domain.LedgerDeltas{Gross: domain.Micros(math.MaxInt64)},
		Deltas:         domain.LedgerDeltas{Gross: 1},
	}
	if _, err := domain.Step(domain.StateIngested, base, rules); !domain.IsCode(err, domain.ErrCodeFSMInvalidTransition) {
		t.Fatalf("illegal jump got err=%v, want FSM_INVALID_TRANSITION", err)
	}
	if _, err := domain.Step(domain.StateVarianceHold, base, rules); !domain.IsCode(err, domain.ErrCodeOverflow) {
		t.Fatalf("overflow got err=%v, want OVERFLOW_ERROR", err)
	}
	base.IdempotencyKey = "   "
	base.Deltas = domain.LedgerDeltas{}
	if _, err := domain.Step(domain.StateVarianceHold, base, rules); !domain.IsCode(err, domain.ErrCodeValidation) {
		t.Fatalf("missing idempotency got err=%v, want VALIDATION_ERROR", err)
	}
	base.IdempotencyKey = "idem_02"
	base.RootCauseTag = domain.RootCauseTag("INVALID_TAG")
	if _, err := domain.Step(domain.StateVarianceHold, base, rules); !domain.IsCode(err, domain.ErrCodeValidation) {
		t.Fatalf("invalid root cause got err=%v, want VALIDATION_ERROR", err)
	}
}
