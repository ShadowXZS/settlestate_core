package app_test

import (
	"context"
	"testing"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

func seedHoldBatch(t *testing.T, env *testEnv, batchID string) {
	t.Helper()
	rec := app.ActorContext{TenantID: "tenant_a", ActorID: "maker_1", Role: app.RoleReconciler, CorrelationID: "seed"}
	_, err := env.svc.IngestBatch(context.Background(), rec, app.IngestBatchCommand{
		IdempotencyKey: "ing_" + batchID, BatchID: batchID, PSPSource: "stripe", PeriodKey: "2026-12",
		Currency: "USD", RuleVersionID: "rule_v1", ExpectedNetMicros: 1_000_000,
		Deltas: domain.LedgerDeltas{Gross: 1_000_000},
	})
	if err != nil {
		t.Fatalf("seed ingest failed: %v", err)
	}
	_, err = env.svc.TransitionBatch(context.Background(), rec, app.TransitionCommand{
		BatchID: batchID, IdempotencyKey: "hold_" + batchID, TargetState: domain.StateVarianceHold,
		ReasonCode: "FEE_MISMATCH", Deltas: domain.LedgerDeltas{Fee: -200_000},
	})
	if err != nil {
		t.Fatalf("seed hold failed: %v", err)
	}
}

func TestRBAC_Denials(t *testing.T) {
	env := newTestEnv(t, true, true)
	cases := []struct {
		name string
		role app.Role
		run  func(app.ActorContext) error
	}{
		{"viewer cannot ingest", app.RoleViewer, func(a app.ActorContext) error {
			_, err := env.svc.IngestBatch(context.Background(), a, app.IngestBatchCommand{IdempotencyKey: "k1"})
			return err
		}},
		{"approver cannot ingest", app.RoleApprover, func(a app.ActorContext) error {
			_, err := env.svc.IngestBatch(context.Background(), a, app.IngestBatchCommand{IdempotencyKey: "k2"})
			return err
		}},
		{"reconciler cannot decide approval", app.RoleReconciler, func(a app.ActorContext) error {
			_, err := env.svc.DecideApproval(context.Background(), a, app.ApprovalDecisionCommand{ApprovalID: "a1"})
			return err
		}},
		{"reconciler cannot lock period", app.RoleReconciler, func(a app.ActorContext) error {
			_, err := env.svc.LockPeriod(context.Background(), a, app.LockPeriodCommand{PeriodKey: "2026-12"})
			return err
		}},
		{"viewer cannot run shadow sim", app.RoleViewer, func(a app.ActorContext) error {
			_, err := env.svc.RunShadowSimulation(context.Background(), a, app.ShadowRunCommand{BaseRuleVersionID: "rule_v1"})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			actor := app.ActorContext{TenantID: "tenant_a", ActorID: "u1", Role: tc.role, CorrelationID: "c1"}
			if err := tc.run(actor); !domain.IsCode(err, domain.ErrCodeForbidden) {
				t.Fatalf("expected FORBIDDEN, got %v", err)
			}
		})
	}
}

func TestMakerChecker_ThresholdAndSoD(t *testing.T) {
	cases := []struct {
		name         string
		delta        domain.Micros
		flagEnabled  bool
		wantOutcome  app.TransitionOutcome
	}{
		{"below threshold applies", -499_999, true, app.OutcomeApplied},
		{"exact threshold queues", -500_000, true, app.OutcomePendingApproval},
		{"above threshold queues", -750_000, true, app.OutcomePendingApproval},
		{"kill switch bypasses queue", -750_000, false, app.OutcomeApplied},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, tc.flagEnabled, false)
			seedHoldBatch(t, env, "b_mc")
			maker := app.ActorContext{TenantID: "tenant_a", ActorID: "maker_1", Role: app.RoleAdmin, CorrelationID: "c_mc"}
			out, err := env.svc.TransitionBatch(context.Background(), maker, app.TransitionCommand{
				BatchID: "b_mc", IdempotencyKey: "adj_mc", TargetState: domain.StateDisputed,
				ReasonCode: "MANUAL_ADJUSTMENT", Deltas: domain.LedgerDeltas{Adjustment: tc.delta},
			})
			if err != nil || out.Outcome != tc.wantOutcome {
				t.Fatalf("got outcome=%q err=%v, want %q", out.Outcome, err, tc.wantOutcome)
			}
			if tc.wantOutcome != app.OutcomePendingApproval {
				return
			}
			verifyMakerCheckerFlow(t, env.svc, maker, out.Approval.ApprovalID)
		})
	}
}

func verifyMakerCheckerFlow(t *testing.T, svc *app.Service, maker app.ActorContext, apprID string) {
	t.Helper()
	if err := decide(svc, maker, apprID, "dec_self"); !domain.IsCode(err, domain.ErrCodeSoDViolation) {
		t.Fatalf("expected SOD_VIOLATION on self-approval, got %v", err)
	}
	checker := app.ActorContext{TenantID: "tenant_a", ActorID: "checker_2", Role: app.RoleApprover, CorrelationID: "c_chk"}
	if err := decide(svc, checker, apprID, "dec_ok"); err != nil {
		t.Fatalf("checker approval failed: %v", err)
	}
	tenantB := app.ActorContext{TenantID: "tenant_b", ActorID: "checker_b", Role: app.RoleApprover, CorrelationID: "c_b"}
	if _, err := svc.GetApproval(context.Background(), tenantB, apprID); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND for cross-tenant approval lookup, got %v", err)
	}
}

func decide(svc *app.Service, actor app.ActorContext, id, idemKey string) error {
	_, err := svc.DecideApproval(context.Background(), actor, app.ApprovalDecisionCommand{
		ApprovalID: id, Decision: app.DecisionApprove, ReasonCode: "EVIDENCE_VERIFIED",
		ExpectedVersion: 1, IdempotencyKey: idemKey,
	})
	return err
}

func TestPeriodLocks_SoftHardAndMonotonic(t *testing.T) {
	for _, lockState := range []domain.PeriodLockState{domain.PeriodSoft, domain.PeriodHard} {
		t.Run("lock_"+string(lockState), func(t *testing.T) {
			env := newTestEnv(t, true, false)
			admin := app.ActorContext{TenantID: "tenant_a", ActorID: "admin_1", Role: app.RoleAdmin, CorrelationID: "c_lk"}
			rec := app.ActorContext{TenantID: "tenant_a", ActorID: "rec_1", Role: app.RoleReconciler, CorrelationID: "c_rec"}
			seedHoldBatch(t, env, "b_lk")
			_, err := env.svc.LockPeriod(context.Background(), admin, app.LockPeriodCommand{
				PeriodKey: "2026-12", TargetLockState: lockState, ReasonCode: "MONTH_CLOSE", ExpectedVersion: 1,
			})
			if err != nil {
				t.Fatalf("lock period failed: %v", err)
			}
			_, err = env.svc.TransitionBatch(context.Background(), rec, app.TransitionCommand{
				BatchID: "b_lk", IdempotencyKey: "mut_locked", TargetState: domain.StateDisputed,
				ReasonCode: "CHARGEBACK_DEBIT", Deltas: domain.LedgerDeltas{Chargeback: -100},
			})
			if !domain.IsCode(err, domain.ErrCodePeriodLocked) {
				t.Fatalf("expected PERIOD_LOCKED, got %v", err)
			}
			if lockState == domain.PeriodHard {
				_, err = env.svc.LockPeriod(context.Background(), admin, app.LockPeriodCommand{
					PeriodKey: "2026-12", TargetLockState: domain.PeriodSoft, ReasonCode: "REOPEN", ExpectedVersion: 2,
				})
				if !domain.IsCode(err, domain.ErrCodePeriodLocked) {
					t.Fatalf("expected PERIOD_LOCKED on HARD->SOFT downgrade, got %v", err)
				}
			}
		})
	}
}
