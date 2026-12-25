package app

import (
	"context"
	"strings"
	"time"

	"settlestate-core/internal/domain"
)

const approvalTTL = 24 * time.Hour

// Service orchestrates settlement ingestion, FSM transitions, governance, and replay.
type Service struct {
	uow       UnitOfWork
	batches   BatchRepository
	events    EventRepository
	approvals ApprovalRepository
	periods   PeriodRepository
	rules     RuleRepository
	audit     AuditWriter
	clock     Clock
	ids       IDGenerator
	flags     FeatureFlags
}

// NewService validates required ports and returns an initialized Service.
func NewService(d Deps) (*Service, error) {
	if d.UoW == nil || d.Batches == nil || d.Events == nil || d.Approvals == nil ||
		d.Periods == nil || d.Rules == nil || d.Audit == nil || d.Clock == nil || d.IDs == nil || d.Flags == nil {
		return nil, domain.NewValidationError("all application service ports are required")
	}
	return &Service{d.UoW, d.Batches, d.Events, d.Approvals, d.Periods, d.Rules, d.Audit, d.Clock, d.IDs, d.Flags}, nil
}

type IngestBatchCommand struct {
	IdempotencyKey, BatchID, PSPSource, PeriodKey, RuleVersionID string
	Currency                                                     domain.Currency
	ExpectedNetMicros                                            domain.Micros
	Deltas                                                       domain.LedgerDeltas
	IsSynthetic                                                  bool
}

type IngestBatchResult struct {
	Batch            BatchRecord
	Event            LedgerEventRecord
	IdempotentReplay bool
}

type TransitionCommand struct {
	BatchID, IdempotencyKey, ReasonCode string
	TargetState                         domain.BatchState
	RootCauseTag                        domain.RootCauseTag
	ExpectedVersion                     int64
	Deltas                              domain.LedgerDeltas
}

type TransitionOutput struct {
	Outcome          TransitionOutcome
	Batch            *BatchRecord
	Event            *LedgerEventRecord
	Approval         *ApprovalRecord
	IdempotentReplay bool
}

func validateIngestCmd(cmd IngestBatchCommand) error {
	if strings.TrimSpace(cmd.IdempotencyKey) == "" || strings.TrimSpace(cmd.BatchID) == "" ||
		strings.TrimSpace(cmd.PSPSource) == "" || strings.TrimSpace(cmd.PeriodKey) == "" || strings.TrimSpace(cmd.RuleVersionID) == "" {
		return domain.NewValidationError("missing required batch ingestion field")
	}
	_, err := domain.ParseCurrency(string(cmd.Currency))
	return err
}

func ingestHash(tenantID string, cmd IngestBatchCommand) string {
	d := cmd.Deltas
	return hashCanonicalFields("INGEST", tenantID, cmd.BatchID, cmd.PSPSource, cmd.PeriodKey, string(cmd.Currency),
		cmd.RuleVersionID, cmd.ExpectedNetMicros.String(), d.Gross.String(), d.Fee.String(),
		d.Refund.String(), d.Chargeback.String(), d.Reserve.String(), d.Adjustment.String())
}

func transitionHash(tenantID string, cmd TransitionCommand) string {
	d := cmd.Deltas
	return hashCanonicalFields("TRANSITION", tenantID, cmd.BatchID, string(cmd.TargetState), cmd.ReasonCode, string(cmd.RootCauseTag),
		d.Gross.String(), d.Fee.String(), d.Refund.String(), d.Chargeback.String(), d.Reserve.String(), d.Adjustment.String())
}

// IngestBatch creates a settlement batch and sequence-1 ledger event atomically.
func (s *Service) IngestBatch(ctx context.Context, actor ActorContext, cmd IngestBatchCommand) (IngestBatchResult, error) {
	if err := requireRole(actor, RoleReconciler, RoleAdmin); err != nil {
		s.recordDenial(ctx, actor, actionBatchMutate, cmd.BatchID, cmd.PeriodKey, cmd.IdempotencyKey, err)
		return IngestBatchResult{}, err
	}
	if err := validateIngestCmd(cmd); err != nil {
		return IngestBatchResult{}, err
	}
	reqHash := ingestHash(actor.TenantID, cmd)
	var out IngestBatchResult
	err := s.uow.WithinTx(ctx, actor.TenantID, func(txCtx context.Context, tx TxRepos) error {
		var txErr error
		out, txErr = s.runIngestTx(txCtx, tx, actor, cmd, reqHash)
		return txErr
	})
	if err != nil {
		s.recordDenial(ctx, actor, actionBatchMutate, cmd.BatchID, cmd.PeriodKey, cmd.IdempotencyKey, err)
		return IngestBatchResult{}, err
	}
	return out, nil
}

func (s *Service) runIngestTx(ctx context.Context, tx TxRepos, actor ActorContext, cmd IngestBatchCommand, reqHash string) (IngestBatchResult, error) {
	if prev, found, err := tx.Events.GetByIdempotencyKey(ctx, actor.TenantID, cmd.IdempotencyKey); err != nil {
		return IngestBatchResult{}, err
	} else if found {
		if prev.RequestHashSHA256 != reqHash {
			return IngestBatchResult{}, domain.NewIdempotencyConflict(cmd.IdempotencyKey)
		}
		batch, err := tx.Batches.Get(ctx, actor.TenantID, prev.Event.BatchID)
		return IngestBatchResult{Batch: batch, Event: prev, IdempotentReplay: true}, err
	}
	if err := ensurePeriodOpen(ctx, tx.Periods, actor.TenantID, cmd.PeriodKey); err != nil {
		return IngestBatchResult{}, err
	}
	rule, err := tx.Rules.Get(ctx, actor.TenantID, cmd.RuleVersionID)
	if err != nil || rule.TenantID != actor.TenantID {
		return IngestBatchResult{}, domain.NewTenantNotFound()
	}
	return s.persistIngest(ctx, tx, actor, cmd, rule.Config, reqHash)
}

func (s *Service) persistIngest(ctx context.Context, tx TxRepos, actor ActorContext, cmd IngestBatchCommand, rule domain.RuleConfig, reqHash string) (IngestBatchResult, error) {
	net, err := cmd.Deltas.NetMicros()
	if err != nil {
		return IngestBatchResult{}, err
	}
	variance, err := domain.VarianceMicros(net, cmd.ExpectedNetMicros)
	if err != nil {
		return IngestBatchResult{}, err
	}
	now := s.clock.NowUTC()
	attr, err := domain.ClassifyRootCause(cmd.Deltas, variance, now, rule)
	if err != nil {
		return IngestBatchResult{}, err
	}
	ev := domain.LedgerEvent{
		EventID: s.ids.NewID("evt"), TenantID: actor.TenantID, BatchID: cmd.BatchID, SequenceNum: 1,
		IdempotencyKey: cmd.IdempotencyKey, EventType: EventTypeBatchIngested, ToState: domain.StateIngested,
		ReasonCode: EventTypeBatchIngested, Deltas: cmd.Deltas, NetMicros: net, VarianceMicros: variance,
		RuleVersionID: cmd.RuleVersionID, ActorID: actor.ActorID, ActorRole: string(actor.Role), CorrelationID: actor.CorrelationID,
	}
	ev.ChecksumSHA256 = domain.ComputeEventChecksum(ev)
	batch := BatchRecord{
		BatchID: cmd.BatchID, TenantID: actor.TenantID, PSPSource: cmd.PSPSource, PeriodKey: cmd.PeriodKey,
		Currency: cmd.Currency, State: domain.StateIngested, Totals: cmd.Deltas, NetMicros: net, ExpectedNetMicros: cmd.ExpectedNetMicros,
		VarianceMicros: variance, RootCauseTag: attr.Tag, RuleVersionID: cmd.RuleVersionID, LastSequenceNum: 1, IsSynthetic: cmd.IsSynthetic, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	batch.ChecksumSHA256 = domain.ComputeSnapshotChecksum(batch.BatchID, batch.State, batch.Totals, batch.ExpectedNetMicros, net, variance, 1, ev.ChecksumSHA256)
	evRec := LedgerEventRecord{Event: ev, RequestHashSHA256: reqHash, RecordedAt: now}
	if err := tx.Batches.Create(ctx, actor.TenantID, batch); err != nil {
		return IngestBatchResult{}, err
	}
	if err := tx.Events.Append(ctx, actor.TenantID, evRec); err != nil {
		return IngestBatchResult{}, err
	}
	return IngestBatchResult{Batch: batch, Event: evRec}, tx.Audit.Append(ctx, actor.TenantID, AuditEntry{
		TenantID: actor.TenantID, BatchID: batch.BatchID, PeriodKey: batch.PeriodKey, ActorID: actor.ActorID,
		ActorRole: string(actor.Role), Action: EventTypeBatchIngested, ToState: domain.StateIngested,
		Outcome: AuditOutcomeAllowed, ReasonCode: EventTypeBatchIngested, CorrelationID: actor.CorrelationID, IdempotencyKey: cmd.IdempotencyKey, RecordedAt: now,
	})
}

// TransitionBatch executes an FSM step or queues it for Maker-Checker review.
func (s *Service) TransitionBatch(ctx context.Context, actor ActorContext, cmd TransitionCommand) (TransitionOutput, error) {
	if err := requireRole(actor, RoleReconciler, RoleAdmin); err != nil {
		s.recordDenial(ctx, actor, actionBatchMutate, cmd.BatchID, "", cmd.IdempotencyKey, err)
		return TransitionOutput{}, err
	}
	if strings.TrimSpace(cmd.BatchID) == "" || strings.TrimSpace(cmd.IdempotencyKey) == "" {
		return TransitionOutput{}, domain.NewValidationError("batch_id and idempotency_key are required")
	}
	reqHash := transitionHash(actor.TenantID, cmd)
	var out TransitionOutput
	err := s.uow.WithinTx(ctx, actor.TenantID, func(txCtx context.Context, tx TxRepos) error {
		var txErr error
		out, txErr = s.runTransitionTx(txCtx, tx, actor, cmd, reqHash)
		return txErr
	})
	if err != nil {
		s.recordDenial(ctx, actor, actionBatchMutate, cmd.BatchID, "", cmd.IdempotencyKey, err)
		return TransitionOutput{}, err
	}
	return out, nil
}

func (s *Service) runTransitionTx(ctx context.Context, tx TxRepos, actor ActorContext, cmd TransitionCommand, reqHash string) (TransitionOutput, error) {
	if prev, ok, err := s.lookupTransitionReplay(ctx, tx, actor.TenantID, cmd.IdempotencyKey, reqHash); err != nil || ok {
		return prev, err
	}
	batch, err := tx.Batches.GetForUpdate(ctx, actor.TenantID, cmd.BatchID)
	if err != nil || batch.TenantID != actor.TenantID {
		return TransitionOutput{}, domain.NewTenantNotFound()
	}
	if cmd.ExpectedVersion > 0 && batch.Version != cmd.ExpectedVersion {
		return TransitionOutput{}, domain.ErrOptimisticConflict
	}
	if err := ensurePeriodOpen(ctx, tx.Periods, actor.TenantID, batch.PeriodKey); err != nil {
		return TransitionOutput{}, err
	}
	rule, err := tx.Rules.Get(ctx, actor.TenantID, batch.RuleVersionID)
	if err != nil || rule.TenantID != actor.TenantID {
		return TransitionOutput{}, domain.NewTenantNotFound()
	}
	deltaNet, err := cmd.Deltas.NetMicros()
	if err != nil {
		return TransitionOutput{}, err
	}
	absDelta, err := domain.AbsChecked(deltaNet)
	if err != nil {
		return TransitionOutput{}, err
	}
	if requiresMakerChecker(absDelta, rule.Config, s.flags.MakerCheckerEnabled()) {
		return s.queueApproval(ctx, tx, actor, batch, rule.Config, cmd, absDelta, reqHash)
	}
	nextBatch, evRec, err := s.commitBatchStep(ctx, tx, actor, batch, rule.Config, cmd, EventTypeStateTransition, reqHash)
	if err != nil {
		return TransitionOutput{}, err
	}
	return TransitionOutput{Outcome: OutcomeApplied, Batch: &nextBatch, Event: &evRec}, nil
}

func (s *Service) lookupTransitionReplay(ctx context.Context, tx TxRepos, tenantID, idemKey, reqHash string) (TransitionOutput, bool, error) {
	if ev, found, err := tx.Events.GetByIdempotencyKey(ctx, tenantID, idemKey); err != nil {
		return TransitionOutput{}, false, err
	} else if found {
		if ev.RequestHashSHA256 != reqHash {
			return TransitionOutput{}, false, domain.NewIdempotencyConflict(idemKey)
		}
		batch, err := tx.Batches.Get(ctx, tenantID, ev.Event.BatchID)
		return TransitionOutput{Outcome: OutcomeApplied, Batch: &batch, Event: &ev, IdempotentReplay: true}, true, err
	}
	if ap, found, err := tx.Approvals.GetByIdempotencyKey(ctx, tenantID, idemKey); err != nil {
		return TransitionOutput{}, false, err
	} else if found {
		if ap.RequestHashSHA256 != reqHash {
			return TransitionOutput{}, false, domain.NewIdempotencyConflict(idemKey)
		}
		return TransitionOutput{Outcome: OutcomePendingApproval, Approval: &ap, IdempotentReplay: true}, true, nil
	}
	return TransitionOutput{}, false, nil
}
