package app

import (
	"context"
	"strings"
	"time"

	"settlestate-core/internal/domain"
)

const (
	shadowPageSize   = 50
	maxShadowBatches = 500
	maxPermutations  = 100
)

func (s *Service) queueApproval(ctx context.Context, tx TxRepos, actor ActorContext, batch BatchRecord, rule domain.RuleConfig, cmd TransitionCommand, absDelta domain.Micros, reqHash string) (TransitionOutput, error) {
	now := s.clock.NowUTC()
	stepRes, err := domain.Step(batch.State, domain.TransitionEvent{
		BatchID: batch.BatchID, TenantID: actor.TenantID, IdempotencyKey: cmd.IdempotencyKey, TargetState: cmd.TargetState,
		ReasonCode: cmd.ReasonCode, RootCauseTag: cmd.RootCauseTag, ActorID: actor.ActorID, ActorRole: string(actor.Role),
		CorrelationID: actor.CorrelationID, Deltas: cmd.Deltas, CurrentTotals: batch.Totals, ExpectedNet: batch.ExpectedNetMicros, EventTimeUTC: now,
	}, rule)
	if err != nil {
		return TransitionOutput{}, err
	}
	appr := ApprovalRecord{
		ApprovalID: s.ids.NewID("apr"), TenantID: actor.TenantID, BatchID: batch.BatchID, PeriodKey: batch.PeriodKey,
		RuleVersionID: batch.RuleVersionID, IdempotencyKey: cmd.IdempotencyKey, RequestHashSHA256: reqHash,
		FromState: batch.State, ToState: cmd.TargetState, ReasonCode: stepRes.ReasonCode, RootCauseTag: stepRes.RootCauseTag,
		Deltas: cmd.Deltas, ProposedAbsDeltaMicros: absDelta, ApprovalThresholdMicros: rule.ApprovalThresholdMicros,
		MakerActorID: actor.ActorID, Status: ApprovalPending, CorrelationID: actor.CorrelationID, Version: 1, CreatedAt: now, ExpiresAt: now.Add(approvalTTL),
	}
	if err := tx.Approvals.Create(ctx, actor.TenantID, appr); err != nil {
		return TransitionOutput{}, err
	}
	return TransitionOutput{Outcome: OutcomePendingApproval, Approval: &appr}, tx.Audit.Append(ctx, actor.TenantID, AuditEntry{
		TenantID: actor.TenantID, BatchID: batch.BatchID, PeriodKey: batch.PeriodKey, ActorID: actor.ActorID,
		ActorRole: string(actor.Role), Action: actionBatchMutate, FromState: batch.State, ToState: cmd.TargetState,
		Outcome: AuditOutcomePendingApproval, ReasonCode: stepRes.ReasonCode, CorrelationID: actor.CorrelationID, IdempotencyKey: cmd.IdempotencyKey, RecordedAt: now,
	})
}
func (s *Service) commitBatchStep(ctx context.Context, tx TxRepos, actor ActorContext, batch BatchRecord, rule domain.RuleConfig, cmd TransitionCommand, eventType, reqHash string) (BatchRecord, LedgerEventRecord, error) {
	now, seq := s.clock.NowUTC(), batch.LastSequenceNum+1
	stepRes, err := domain.Step(batch.State, domain.TransitionEvent{
		BatchID: batch.BatchID, TenantID: actor.TenantID, SequenceNum: seq, IdempotencyKey: cmd.IdempotencyKey,
		TargetState: cmd.TargetState, ReasonCode: cmd.ReasonCode, RootCauseTag: cmd.RootCauseTag, ActorID: actor.ActorID,
		ActorRole: string(actor.Role), CorrelationID: actor.CorrelationID, Deltas: cmd.Deltas, CurrentTotals: batch.Totals, ExpectedNet: batch.ExpectedNetMicros, EventTimeUTC: now,
	}, rule)
	if err != nil {
		return BatchRecord{}, LedgerEventRecord{}, err
	}
	prevHash := ""
	if latest, ok, err := tx.Events.GetLatest(ctx, actor.TenantID, batch.BatchID); err != nil {
		return BatchRecord{}, LedgerEventRecord{}, err
	} else if ok {
		prevHash = latest.Event.ChecksumSHA256
	}
	return s.persistBatchStep(ctx, tx, actor, batch, stepRes, cmd, seq, eventType, reqHash, prevHash, now)
}
func (s *Service) persistBatchStep(ctx context.Context, tx TxRepos, actor ActorContext, batch BatchRecord, res domain.TransitionResult, cmd TransitionCommand, seq int64, eventType, reqHash, prevHash string, now time.Time) (BatchRecord, LedgerEventRecord, error) {
	ev := domain.LedgerEvent{
		EventID: s.ids.NewID("evt"), TenantID: actor.TenantID, BatchID: batch.BatchID, SequenceNum: seq,
		IdempotencyKey: cmd.IdempotencyKey, EventType: eventType, FromState: batch.State, ToState: res.NextState,
		ReasonCode: res.ReasonCode, Deltas: cmd.Deltas, NetMicros: res.NetMicros, VarianceMicros: res.VarianceMicros,
		RuleVersionID: batch.RuleVersionID, ActorID: actor.ActorID, ActorRole: string(actor.Role), CorrelationID: actor.CorrelationID, PrevChecksumSHA256: prevHash,
	}
	ev.ChecksumSHA256 = domain.ComputeEventChecksum(ev)
	batch.State, batch.Totals, batch.NetMicros, batch.VarianceMicros, batch.RootCauseTag = res.NextState, res.NextTotals, res.NetMicros, res.VarianceMicros, res.RootCauseTag
	batch.LastSequenceNum, batch.Version, batch.UpdatedAt = seq, batch.Version+1, now
	batch.ChecksumSHA256 = domain.ComputeSnapshotChecksum(batch.BatchID, batch.State, batch.Totals, batch.ExpectedNetMicros, batch.NetMicros, batch.VarianceMicros, seq, ev.ChecksumSHA256)
	evRec := LedgerEventRecord{Event: ev, RequestHashSHA256: reqHash, RecordedAt: now}
	if err := tx.Batches.Update(ctx, actor.TenantID, batch); err != nil {
		return BatchRecord{}, LedgerEventRecord{}, err
	}
	if err := tx.Events.Append(ctx, actor.TenantID, evRec); err != nil {
		return BatchRecord{}, LedgerEventRecord{}, err
	}
	return batch, evRec, tx.Audit.Append(ctx, actor.TenantID, AuditEntry{
		TenantID: actor.TenantID, BatchID: batch.BatchID, PeriodKey: batch.PeriodKey, ActorID: actor.ActorID,
		ActorRole: string(actor.Role), Action: eventType, FromState: res.FromState, ToState: res.NextState,
		Outcome: AuditOutcomeAllowed, ReasonCode: res.ReasonCode, CorrelationID: actor.CorrelationID, IdempotencyKey: cmd.IdempotencyKey, RecordedAt: now,
	})
}
func (s *Service) GetBatch(ctx context.Context, actor ActorContext, batchID string) (BatchRecord, error) {
	if err := validateActor(actor); err != nil {
		return BatchRecord{}, err
	}
	b, err := s.batches.Get(ctx, actor.TenantID, batchID)
	if err != nil || b.TenantID != actor.TenantID {
		denial := domain.NewTenantNotFound()
		s.recordDenial(ctx, actor, "BATCH_READ", batchID, "", "", denial)
		return BatchRecord{}, denial
	}
	return b, nil
}
func (s *Service) GetApproval(ctx context.Context, actor ActorContext, approvalID string) (ApprovalRecord, error) {
	if err := validateActor(actor); err != nil {
		return ApprovalRecord{}, err
	}
	a, err := s.approvals.Get(ctx, actor.TenantID, approvalID)
	if err != nil || a.TenantID != actor.TenantID {
		return ApprovalRecord{}, domain.NewTenantNotFound()
	}
	return a, nil
}
func (s *Service) ListBatchEvents(ctx context.Context, actor ActorContext, batchID string, fromSeq, upToSeq int64) ([]LedgerEventRecord, error) {
	if _, err := s.GetBatch(ctx, actor, batchID); err != nil {
		return nil, err
	}
	return s.events.ListByBatch(ctx, actor.TenantID, batchID, fromSeq, upToSeq)
}
func (s *Service) VerifyReplay(ctx context.Context, actor ActorContext, cmd VerifyReplayCommand) (VerifyReplayOutput, error) {
	batch, err := s.GetBatch(ctx, actor, cmd.BatchID)
	if err != nil {
		return VerifyReplayOutput{}, err
	}
	recs, err := s.events.ListByBatch(ctx, actor.TenantID, cmd.BatchID, 0, cmd.UpToSequence)
	if err != nil {
		return VerifyReplayOutput{}, err
	}
	events, deltas := make([]domain.LedgerEvent, len(recs)), make([]domain.LedgerDeltas, len(recs))
	for i, r := range recs {
		events[i], deltas[i] = r.Event, r.Event.Deltas
	}
	res, err := domain.FoldEvents(batch.BatchID, batch.ExpectedNetMicros, events)
	if err != nil {
		return VerifyReplayOutput{}, err
	}
	snapOK := res.ChecksumVerified
	if cmd.UpToSequence == 0 || cmd.UpToSequence == batch.LastSequenceNum {
		if err := verifyBatchSnapshot(res, batch); err != nil {
			return VerifyReplayOutput{}, err
		}
		snapOK = true
	}
	out := VerifyReplayOutput{Result: res, SnapshotChecksumVerified: snapOK}
	if cmd.PermutationCount > 0 {
		perms := buildDeterministicPermutations(deltas, cmd.PermutationCount)
		drift, err := domain.VerifyPermutationInvariance(perms)
		if err != nil {
			return VerifyReplayOutput{}, err
		}
		out.PermutationsChecked, out.VarianceDeltaMicros = len(perms), drift
	}
	return out, nil
}
func verifyBatchSnapshot(res domain.ReplayResult, batch BatchRecord) error {
	if err := domain.VerifySnapshot(res, batch.Totals, batch.NetMicros, batch.State, res.FinalChecksumSHA256); err != nil {
		return err
	}
	if domain.ComputeSnapshotChecksum(batch.BatchID, res.FinalState, res.FinalTotals, batch.ExpectedNetMicros, res.FinalNetMicros, res.FinalVarianceMicros, int64(len(res.Steps)), res.FinalChecksumSHA256) != batch.ChecksumSHA256 {
		return domain.NewChecksumMismatch(int64(len(res.Steps)))
	}
	return nil
}
func buildDeterministicPermutations(deltas []domain.LedgerDeltas, count int) [][]domain.LedgerDeltas {
	if count > maxPermutations {
		count = maxPermutations
	}
	n, perms := len(deltas), make([][]domain.LedgerDeltas, 0, count)
	for p := 0; p < count; p++ {
		perm := make([]domain.LedgerDeltas, n)
		for i := 0; i < n; i++ {
			idx := (i + p) % n
			if p%2 == 1 {
				idx = n - 1 - idx
			}
			perm[i] = deltas[idx]
		}
		perms = append(perms, perm)
	}
	return perms
}
func (s *Service) RunShadowSimulation(ctx context.Context, actor ActorContext, cmd ShadowRunCommand) (ShadowRunResult, error) {
	if err := requireRole(actor, RoleReconciler, RoleApprover, RoleAdmin); err != nil {
		s.recordDenial(ctx, actor, actionShadowRun, "", cmd.PeriodKey, "", err)
		return ShadowRunResult{}, err
	}
	if !s.flags.ShadowReplayEnabled() {
		s.recordDenial(ctx, actor, actionShadowRun, "", cmd.PeriodKey, "", domain.ErrShadowFlagDisabled)
		return ShadowRunResult{}, domain.ErrShadowFlagDisabled
	}
	if strings.TrimSpace(cmd.BaseRuleVersionID) == "" {
		return ShadowRunResult{}, domain.NewValidationError("base_rule_version_id is required")
	}
	base, err := s.rules.Get(ctx, actor.TenantID, cmd.BaseRuleVersionID)
	if err != nil || base.TenantID != actor.TenantID {
		return ShadowRunResult{}, domain.NewTenantNotFound()
	}
	schedule := cmd.ClearingSchedule
	if strings.TrimSpace(schedule) == "" {
		schedule = base.Config.ClearingSchedule
	}
	draft := domain.RuleConfig{
		RuleVersionID: "shadow:" + base.Config.RuleVersionID, PSPSource: base.Config.PSPSource, Currency: base.Config.Currency,
		ToleranceMicros: cmd.ToleranceMicros, ApprovalThresholdMicros: cmd.ApprovalThresholdMicros,
		CutoffTimeLocal: cmd.CutoffTimeLocal, CutoffTimezone: cmd.CutoffTimezone, ClearingSchedule: schedule,
	}
	if err := draft.Validate(); err != nil {
		return ShadowRunResult{}, err
	}
	return s.scanShadowBatches(ctx, actor.TenantID, cmd.PeriodKey, draft)
}
func (s *Service) scanShadowBatches(ctx context.Context, tenantID, periodKey string, draft domain.RuleConfig) (ShadowRunResult, error) {
	res, cursor := ShadowRunResult{LedgerWrites: 0, Diffs: make([]ShadowBatchDiff, 0)}, ""
	for res.BatchesEvaluated < maxShadowBatches {
		if err := ctx.Err(); err != nil {
			return ShadowRunResult{}, err
		}
		limit := shadowPageSize
		if rem := maxShadowBatches - int(res.BatchesEvaluated); rem < limit {
			limit = rem
		}
		page, err := s.batches.List(ctx, tenantID, BatchFilter{PeriodKey: periodKey, Cursor: cursor, Limit: limit})
		if err != nil || len(page.Items) == 0 {
			return res, err
		}
		for _, b := range page.Items {
			if err := evalShadowBatch(&res, b, tenantID, draft, s.flags.MakerCheckerEnabled()); err != nil {
				return ShadowRunResult{}, err
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	return res, nil
}
func evalShadowBatch(res *ShadowRunResult, b BatchRecord, tenantID string, draft domain.RuleConfig, mcOn bool) error {
	if b.TenantID != tenantID {
		return domain.NewTenantNotFound()
	}
	simState, err := draft.RecommendedState(b.VarianceMicros)
	if err != nil {
		return err
	}
	absVar, err := domain.AbsChecked(b.VarianceMicros)
	if err != nil {
		return err
	}
	res.BatchesEvaluated++
	if simState != b.State {
		res.StateFlips++
	}
	res.Diffs = append(res.Diffs, ShadowBatchDiff{b.BatchID, b.State, simState, b.VarianceMicros, requiresMakerChecker(absVar, draft, mcOn)})
	return nil
}
