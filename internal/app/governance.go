package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"settlestate-core/internal/domain"
)

const (
	maxDecisionNoteLen = 280
	actionApprovalDec  = "APPROVAL_DECISION"
	actionPeriodLock   = "PERIOD_LOCK"
	actionBatchMutate  = "BATCH_MUTATION"
	actionShadowRun    = "SHADOW_SIMULATION"
)

type ApprovalDecisionCommand struct {
	ApprovalID, ReasonCode, Note, IdempotencyKey string
	Decision                                     ApprovalDecision
	ExpectedVersion                              int64
}
type LockPeriodCommand struct {
	PeriodKey, ReasonCode string
	TargetLockState       domain.PeriodLockState
	ExpectedVersion       int64
}

func validateActor(actor ActorContext) error {
	if strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(actor.ActorID) == "" {
		return domain.ErrUnauthorized
	}
	switch actor.Role {
	case RoleViewer, RoleReconciler, RoleApprover, RoleAdmin:
		return nil
	default:
		return domain.ErrForbidden
	}
}

func requireRole(actor ActorContext, allowed ...Role) error {
	if err := validateActor(actor); err != nil {
		return err
	}
	for _, r := range allowed {
		if actor.Role == r {
			return nil
		}
	}
	return domain.ErrForbidden
}

func ensurePeriodOpen(ctx context.Context, periods PeriodRepository, tenantID, periodKey string) error {
	rec, err := periods.Get(ctx, tenantID, periodKey)
	if err != nil {
		return err
	}
	if rec.TenantID != tenantID {
		return domain.NewTenantNotFound()
	}
	if rec.LockState == domain.PeriodSoft || rec.LockState == domain.PeriodHard {
		return domain.NewPeriodLocked(periodKey, string(rec.LockState))
	}
	return nil
}

// requiresMakerChecker enforces dual approval when non-zero absDelta meets or exceeds threshold.
func requiresMakerChecker(absDelta domain.Micros, rule domain.RuleConfig, flagEnabled bool) bool {
	if !flagEnabled || absDelta == 0 {
		return false
	}
	return rule.RequiresApproval(absDelta) || absDelta == rule.ApprovalThresholdMicros
}

func hashCanonicalFields(fields ...string) string {
	var b strings.Builder
	for _, f := range fields {
		b.WriteString(strconv.Itoa(len(f)))
		b.WriteByte(':')
		b.WriteString(f)
		b.WriteByte('|')
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func (s *Service) recordDenial(ctx context.Context, actor ActorContext, action, batchID, periodKey, idemKey string, err error) {
	if err == nil || strings.TrimSpace(actor.TenantID) == "" {
		return
	}
	code := domain.ErrCodeInternal
	if de, ok := domain.AsDomainError(err); ok {
		code = de.Code
	}
	if code == domain.ErrCodeTenantNotFound {
		batchID = ""
	}
	_ = s.audit.Append(ctx, actor.TenantID, AuditEntry{
		TenantID: actor.TenantID, BatchID: batchID, PeriodKey: periodKey,
		ActorID: actor.ActorID, ActorRole: string(actor.Role), Action: action,
		Outcome: AuditOutcomeRejected, ErrorCode: code,
		CorrelationID: actor.CorrelationID, IdempotencyKey: idemKey, RecordedAt: s.clock.NowUTC(),
	})
}

func validateDecisionCmd(cmd ApprovalDecisionCommand) error {
	if strings.TrimSpace(cmd.ApprovalID) == "" || strings.TrimSpace(cmd.IdempotencyKey) == "" || strings.TrimSpace(cmd.ReasonCode) == "" {
		return domain.NewValidationError("approval_id, idempotency_key, and reason_code are required")
	}
	if cmd.Decision != DecisionApprove && cmd.Decision != DecisionReject {
		return domain.NewValidationError("decision must be APPROVE or REJECT")
	}
	if len(cmd.Note) > maxDecisionNoteLen {
		return domain.NewValidationError("decision note exceeds max length")
	}
	return nil
}

// DecideApproval resolves a Maker-Checker request while strictly enforcing SoD.
func (s *Service) DecideApproval(ctx context.Context, actor ActorContext, cmd ApprovalDecisionCommand) (ApprovalRecord, error) {
	if err := requireRole(actor, RoleApprover, RoleAdmin); err != nil {
		s.recordDenial(ctx, actor, actionApprovalDec, "", "", cmd.IdempotencyKey, err)
		return ApprovalRecord{}, err
	}
	if err := validateDecisionCmd(cmd); err != nil {
		return ApprovalRecord{}, err
	}
	reqHash := hashCanonicalFields("DECIDE", actor.TenantID, cmd.ApprovalID, string(cmd.Decision), cmd.ReasonCode, cmd.Note)
	var out ApprovalRecord
	err := s.uow.WithinTx(ctx, actor.TenantID, func(txCtx context.Context, tx TxRepos) error {
		var txErr error
		out, txErr = s.applyApprovalDecision(txCtx, tx, actor, cmd, reqHash)
		return txErr
	})
	if err != nil {
		s.recordDenial(ctx, actor, actionApprovalDec, "", "", cmd.IdempotencyKey, err)
		return ApprovalRecord{}, err
	}
	return out, nil
}

func (s *Service) applyApprovalDecision(ctx context.Context, tx TxRepos, actor ActorContext, cmd ApprovalDecisionCommand, reqHash string) (ApprovalRecord, error) {
	appr, err := tx.Approvals.GetForUpdate(ctx, actor.TenantID, cmd.ApprovalID)
	if err != nil || appr.TenantID != actor.TenantID {
		return ApprovalRecord{}, domain.NewTenantNotFound()
	}
	if appr.Status != ApprovalPending || (cmd.ExpectedVersion > 0 && appr.Version != cmd.ExpectedVersion) {
		return ApprovalRecord{}, domain.ErrOptimisticConflict
	}
	if appr.MakerActorID == actor.ActorID {
		return ApprovalRecord{}, domain.NewSoDViolation()
	}
	now := s.clock.NowUTC()
	appr.CheckerActorID, appr.DecisionReasonCode, appr.DecisionNote = actor.ActorID, cmd.ReasonCode, cmd.Note
	appr.DecidedAt, appr.Version = now, appr.Version+1
	if cmd.Decision == DecisionReject {
		appr.Status = ApprovalRejected
		return s.persistApprovalDecision(ctx, tx, actor, appr, cmd.IdempotencyKey, "APPROVAL_REJECTED", now)
	}
	if err := s.executeApprovedTransition(ctx, tx, actor, appr, cmd.IdempotencyKey, reqHash); err != nil {
		return ApprovalRecord{}, err
	}
	appr.Status = ApprovalApproved
	return s.persistApprovalDecision(ctx, tx, actor, appr, cmd.IdempotencyKey, "APPROVAL_APPROVED", now)
}

func (s *Service) executeApprovedTransition(ctx context.Context, tx TxRepos, actor ActorContext, appr ApprovalRecord, idemKey, reqHash string) error {
	if err := ensurePeriodOpen(ctx, tx.Periods, actor.TenantID, appr.PeriodKey); err != nil {
		return err
	}
	batch, err := tx.Batches.GetForUpdate(ctx, actor.TenantID, appr.BatchID)
	if err != nil || batch.TenantID != actor.TenantID {
		return domain.NewTenantNotFound()
	}
	rule, err := tx.Rules.Get(ctx, actor.TenantID, batch.RuleVersionID)
	if err != nil || rule.TenantID != actor.TenantID {
		return domain.NewTenantNotFound()
	}
	cmd := TransitionCommand{
		BatchID: appr.BatchID, IdempotencyKey: idemKey, TargetState: appr.ToState,
		ReasonCode: appr.ReasonCode, RootCauseTag: appr.RootCauseTag, Deltas: appr.Deltas,
	}
	_, _, err = s.commitBatchStep(ctx, tx, actor, batch, rule.Config, cmd, EventTypeApprovalExecuted, reqHash)
	return err
}

func (s *Service) persistApprovalDecision(ctx context.Context, tx TxRepos, actor ActorContext, appr ApprovalRecord, idemKey, action string, now time.Time) (ApprovalRecord, error) {
	if err := tx.Approvals.Update(ctx, actor.TenantID, appr); err != nil {
		return ApprovalRecord{}, err
	}
	return appr, tx.Audit.Append(ctx, actor.TenantID, AuditEntry{
		TenantID: actor.TenantID, BatchID: appr.BatchID, PeriodKey: appr.PeriodKey, ActorID: actor.ActorID,
		ActorRole: string(actor.Role), Action: action, FromState: appr.FromState, ToState: appr.ToState,
		Outcome: AuditOutcomeAllowed, ReasonCode: appr.DecisionReasonCode, CorrelationID: actor.CorrelationID, IdempotencyKey: idemKey, RecordedAt: now,
	})
}

// LockPeriod advances an accounting period lock monotonically (admin only).
func (s *Service) LockPeriod(ctx context.Context, actor ActorContext, cmd LockPeriodCommand) (PeriodRecord, error) {
	if err := requireRole(actor, RoleAdmin); err != nil {
		s.recordDenial(ctx, actor, actionPeriodLock, "", cmd.PeriodKey, "", err)
		return PeriodRecord{}, err
	}
	if strings.TrimSpace(cmd.PeriodKey) == "" || strings.TrimSpace(cmd.ReasonCode) == "" {
		return PeriodRecord{}, domain.NewValidationError("period_key and reason_code are required")
	}
	var out PeriodRecord
	err := s.uow.WithinTx(ctx, actor.TenantID, func(txCtx context.Context, tx TxRepos) error {
		var txErr error
		out, txErr = s.applyPeriodLockTx(txCtx, tx, actor, cmd)
		return txErr
	})
	if err != nil {
		s.recordDenial(ctx, actor, actionPeriodLock, "", cmd.PeriodKey, "", err)
		return PeriodRecord{}, err
	}
	return out, nil
}

func (s *Service) applyPeriodLockTx(ctx context.Context, tx TxRepos, actor ActorContext, cmd LockPeriodCommand) (PeriodRecord, error) {
	rec, err := tx.Periods.GetForUpdate(ctx, actor.TenantID, cmd.PeriodKey)
	if err != nil || rec.TenantID != actor.TenantID {
		return PeriodRecord{}, domain.NewTenantNotFound()
	}
	if cmd.ExpectedVersion > 0 && rec.Version != cmd.ExpectedVersion {
		return PeriodRecord{}, domain.ErrOptimisticConflict
	}
	if !domain.CanTransitionPeriodLock(rec.LockState, cmd.TargetLockState) {
		return PeriodRecord{}, domain.NewPeriodLocked(cmd.PeriodKey, string(rec.LockState))
	}
	now := s.clock.NowUTC()
	rec.LockState, rec.ReasonCode, rec.Version, rec.UpdatedAt = cmd.TargetLockState, cmd.ReasonCode, rec.Version+1, now
	if cmd.TargetLockState == domain.PeriodSoft {
		rec.SoftLockedAt, rec.SoftLockedByActorID = now, actor.ActorID
	} else {
		rec.HardLockedAt, rec.HardLockedByActorID = now, actor.ActorID
	}
	if err := tx.Periods.Update(ctx, actor.TenantID, rec); err != nil {
		return PeriodRecord{}, err
	}
	return rec, tx.Audit.Append(ctx, actor.TenantID, AuditEntry{
		TenantID: actor.TenantID, PeriodKey: cmd.PeriodKey, ActorID: actor.ActorID, ActorRole: string(actor.Role),
		Action: actionPeriodLock, Outcome: AuditOutcomeAllowed, ReasonCode: cmd.ReasonCode, CorrelationID: actor.CorrelationID, RecordedAt: now,
	})
}
