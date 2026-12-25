package app_test

import (
	"context"
	"testing"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

func ingestSampleBatch(t *testing.T, env *testEnv, batchID, idemKey string, expectedNet, gross domain.Micros) app.IngestBatchResult {
	t.Helper()
	actor := app.ActorContext{TenantID: "tenant_a", ActorID: "rec_1", Role: app.RoleReconciler, CorrelationID: "c1"}
	res, err := env.svc.IngestBatch(context.Background(), actor, app.IngestBatchCommand{
		IdempotencyKey: idemKey, BatchID: batchID, PSPSource: "stripe", PeriodKey: "2026-12",
		Currency: "USD", RuleVersionID: "rule_v1", ExpectedNetMicros: expectedNet,
		Deltas: domain.LedgerDeltas{Gross: gross},
	})
	if err != nil {
		t.Fatalf("ingest %s failed: %v", batchID, err)
	}
	return res
}

func TestIngestBatch_IdempotentReplayReturnsExistingBatch(t *testing.T) {
	env := newTestEnv(t, true, false)
	first := ingestSampleBatch(t, env, "b1", "idem_ing_1", 1_000_000, 1_000_000)
	if first.IdempotentReplay {
		t.Fatalf("expected fresh ingest on first call")
	}
	dup := ingestSampleBatch(t, env, "b1", "idem_ing_1", 1_000_000, 1_000_000)
	if !dup.IdempotentReplay || dup.Batch.NetMicros != 1_000_000 {
		t.Fatalf("expected idempotent replay with net=1000000, got replay=%v net=%d", dup.IdempotentReplay, dup.Batch.NetMicros)
	}
}

func TestIngestBatch_MismatchedPayloadReturnsIdempotencyConflict(t *testing.T) {
	env := newTestEnv(t, true, false)
	_ = ingestSampleBatch(t, env, "b1", "idem_ing_1", 1_000_000, 1_000_000)
	actor := app.ActorContext{TenantID: "tenant_a", ActorID: "rec_1", Role: app.RoleReconciler, CorrelationID: "c1"}
	_, err := env.svc.IngestBatch(context.Background(), actor, app.IngestBatchCommand{
		IdempotencyKey: "idem_ing_1", BatchID: "b1", PSPSource: "stripe", PeriodKey: "2026-12",
		Currency: "USD", RuleVersionID: "rule_v1", ExpectedNetMicros: 2_000_000,
		Deltas: domain.LedgerDeltas{Gross: 1_000_000},
	})
	if !domain.IsCode(err, domain.ErrCodeIdempotencyConflict) {
		t.Fatalf("expected IDEMPOTENCY_CONFLICT, got %v", err)
	}
}

func TestTransitionBatch_IllegalJumpReturnsFSMConflict(t *testing.T) {
	env := newTestEnv(t, true, false)
	_ = ingestSampleBatch(t, env, "b1", "idem_ing_1", 1_000_000, 1_000_000)
	actor := app.ActorContext{TenantID: "tenant_a", ActorID: "rec_1", Role: app.RoleReconciler, CorrelationID: "c1"}
	_, err := env.svc.TransitionBatch(context.Background(), actor, app.TransitionCommand{
		BatchID: "b1", IdempotencyKey: "idem_bad_jump", TargetState: domain.StateResolved,
		ReasonCode: "FORCE_RESOLVE", Deltas: domain.LedgerDeltas{},
	})
	if !domain.IsCode(err, domain.ErrCodeFSMInvalidTransition) {
		t.Fatalf("expected FSM_INVALID_TRANSITION, got %v", err)
	}
}

func TestTransitionBatch_StaleVersionReturnsOptimisticConflict(t *testing.T) {
	env := newTestEnv(t, true, false)
	_ = ingestSampleBatch(t, env, "b_ver", "idem_ver_1", 1_000_000, 1_000_000)
	actor := app.ActorContext{TenantID: "tenant_a", ActorID: "rec_1", Role: app.RoleReconciler, CorrelationID: "c1"}
	_, err := env.svc.TransitionBatch(context.Background(), actor, app.TransitionCommand{
		BatchID: "b_ver", IdempotencyKey: "idem_ver_2", TargetState: domain.StateMatched,
		ReasonCode: "MATCHED", ExpectedVersion: 99, Deltas: domain.LedgerDeltas{},
	})
	if !domain.IsCode(err, domain.ErrCodeOptimisticConflict) {
		t.Fatalf("expected OPTIMISTIC_CONFLICT, got %v", err)
	}
}

func TestCrossTenantIsolation_ReturnsNotFoundWithoutLeakingBatchID(t *testing.T) {
	env := newTestEnv(t, true, false)
	_ = ingestSampleBatch(t, env, "b_iso", "idem_iso_1", 500_000, 500_000)
	actorB := app.ActorContext{TenantID: "tenant_b", ActorID: "rec_2", Role: app.RoleReconciler, CorrelationID: "c2"}
	if _, err := env.svc.GetBatch(context.Background(), actorB, "b_iso"); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND on cross-tenant batch get, got %v", err)
	}
	if _, err := env.svc.ListBatchEvents(context.Background(), actorB, "b_iso", 0, 0); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND on cross-tenant events list, got %v", err)
	}
	last := env.store.audits[len(env.store.audits)-1]
	if last.BatchID != "" || last.ErrorCode != domain.ErrCodeTenantNotFound {
		t.Fatalf("audit denial leaked cross-tenant batch_id or wrong code: %+v", last)
	}
}

func TestVerifyReplay_ConfirmsZeroPermutationDrift(t *testing.T) {
	env := newTestEnv(t, true, false)
	_ = ingestSampleBatch(t, env, "b_rep", "idem_rep_1", 1_000_000, 1_200_000)
	actor := app.ActorContext{TenantID: "tenant_a", ActorID: "rec_1", Role: app.RoleReconciler, CorrelationID: "c1"}
	out, err := env.svc.VerifyReplay(context.Background(), actor, app.VerifyReplayCommand{BatchID: "b_rep", PermutationCount: 3})
	if err != nil || !out.SnapshotChecksumVerified || out.VarianceDeltaMicros != 0 {
		t.Fatalf("replay verify failed: out=%+v err=%v", out, err)
	}
}

func TestRunShadowSimulation_RespectsFlagAndPerformsZeroWrites(t *testing.T) {
	env := newTestEnv(t, true, false)
	_ = ingestSampleBatch(t, env, "b_sh", "idem_sh_1", 1_000_000, 1_200_000)
	actor := app.ActorContext{TenantID: "tenant_a", ActorID: "rec_1", Role: app.RoleReconciler, CorrelationID: "c1"}
	shadowCmd := app.ShadowRunCommand{
		BaseRuleVersionID: "rule_v1", PeriodKey: "2026-12", ToleranceMicros: 250_000,
		ApprovalThresholdMicros: 500_000, CutoffTimeLocal: "23:59", CutoffTimezone: "UTC",
	}
	if _, err := env.svc.RunShadowSimulation(context.Background(), actor, shadowCmd); !domain.IsCode(err, domain.ErrCodeShadowFlagDisabled) {
		t.Fatalf("expected SHADOW_FLAG_DISABLED, got %v", err)
	}
	env.flags.shadowReplay = true
	writesBefore := env.store.writes
	res, err := env.svc.RunShadowSimulation(context.Background(), actor, shadowCmd)
	if err != nil || res.BatchesEvaluated != 1 || res.LedgerWrites != 0 || env.store.writes != writesBefore {
		t.Fatalf("shadow run invariant failed: res=%+v writesDelta=%d err=%v", res, env.store.writes-writesBefore, err)
	}
}
