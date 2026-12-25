// Package app orchestrates SettleState Core use-cases over pure domain rules and ports.
package app

import (
	"context"
	"time"

	"settlestate-core/internal/domain"
)

type Role string
const (
	RoleViewer     Role = "viewer"
	RoleReconciler Role = "reconciler"
	RoleApprover   Role = "approver"
	RoleAdmin      Role = "admin"
)
type ApprovalStatus string
const (
	ApprovalPending  ApprovalStatus = "PENDING"
	ApprovalApproved ApprovalStatus = "APPROVED"
	ApprovalRejected ApprovalStatus = "REJECTED"
	ApprovalExpired  ApprovalStatus = "EXPIRED"
)
type ApprovalDecision string
const (
	DecisionApprove ApprovalDecision = "APPROVE"
	DecisionReject  ApprovalDecision = "REJECT"
)
type TransitionOutcome string
const (
	OutcomeApplied         TransitionOutcome = "APPLIED"
	OutcomePendingApproval TransitionOutcome = "PENDING_APPROVAL"
)

const (
	EventTypeBatchIngested      = "BATCH_INGESTED"
	EventTypeStateTransition    = "STATE_TRANSITION"
	EventTypeApprovalExecuted   = "APPROVAL_EXECUTED"
	AuditOutcomeAllowed         = "ALLOWED"
	AuditOutcomeRejected        = "REJECTED"
	AuditOutcomePendingApproval = "PENDING_APPROVAL"
)

// ActorContext carries verified server-side tenant, identity, and correlation metadata.
type ActorContext struct {
	TenantID, ActorID, CorrelationID string
	Role                             Role
}

// BatchRecord is the application representation of a settlement batch projection.
type BatchRecord struct {
	BatchID, TenantID, PSPSource, PeriodKey string
	Currency                                domain.Currency
	State                                   domain.BatchState
	Totals                                  domain.LedgerDeltas
	NetMicros, ExpectedNetMicros            domain.Micros
	VarianceMicros                          domain.Micros
	RootCauseTag                            domain.RootCauseTag
	RuleVersionID, ChecksumSHA256           string
	LastSequenceNum, Version                int64
	IsSynthetic                             bool
	CreatedAt, UpdatedAt                    time.Time
}

// LedgerEventRecord wraps a pure domain.LedgerEvent with storage metadata.
type LedgerEventRecord struct {
	Event             domain.LedgerEvent
	RequestHashSHA256 string
	RecordedAt        time.Time
}

// ApprovalRecord represents a Maker-Checker approval request.
type ApprovalRecord struct {
	ApprovalID, TenantID, BatchID, PeriodKey        string
	RuleVersionID, IdempotencyKey                   string
	RequestHashSHA256                               string
	FromState, ToState                              domain.BatchState
	ReasonCode                                      string
	RootCauseTag                                    domain.RootCauseTag
	Deltas                                          domain.LedgerDeltas
	ProposedAbsDeltaMicros, ApprovalThresholdMicros domain.Micros
	MakerActorID, CheckerActorID                    string
	Status                                          ApprovalStatus
	DecisionReasonCode, DecisionNote, CorrelationID string
	Version                                         int64
	CreatedAt, DecidedAt, ExpiresAt                 time.Time
}

// PeriodRecord represents a tenant-scoped accounting period lock state.
type PeriodRecord struct {
	TenantID, PeriodKey                      string
	LockState                                domain.PeriodLockState
	SoftLockedAt, HardLockedAt, UpdatedAt    time.Time
	SoftLockedByActorID, HardLockedByActorID string
	ReasonCode                               string
	Version                                  int64
}

// RuleRecord pairs an immutable domain.RuleConfig with tenant metadata.
type RuleRecord struct {
	TenantID, CreatedByActorID, ChecksumSHA256 string
	Config                                     domain.RuleConfig
	IsActive                                   bool
	CreatedAt                                  time.Time
}

// AuditEntry is a secret-free, PII-free append-only audit record.
type AuditEntry struct {
	TenantID, BatchID, PeriodKey  string
	ActorID, ActorRole, Action    string
	FromState, ToState            domain.BatchState
	Outcome                       string
	ErrorCode                     domain.ErrorCode
	ReasonCode, CorrelationID     string
	IdempotencyKey                string
	RecordedAt                    time.Time
}

// BatchFilter specifies tenant-scoped pagination parameters for batch reads.
type BatchFilter struct {
	PeriodKey, Cursor string
	State             domain.BatchState
	Limit             int
}

// BatchPage holds one bounded page of settlement batches.
type BatchPage struct {
	Items      []BatchRecord
	NextCursor string
}

// BatchRepository defines tenant-scoped settlement batch persistence.
type BatchRepository interface {
	Get(ctx context.Context, tenantID, batchID string) (BatchRecord, error)
	GetForUpdate(ctx context.Context, tenantID, batchID string) (BatchRecord, error)
	List(ctx context.Context, tenantID string, filter BatchFilter) (BatchPage, error)
	Create(ctx context.Context, tenantID string, batch BatchRecord) error
	Update(ctx context.Context, tenantID string, batch BatchRecord) error
}

// EventRepository defines append-only, sequence-ordered ledger event persistence.
type EventRepository interface {
	GetByIdempotencyKey(ctx context.Context, tenantID, idempotencyKey string) (LedgerEventRecord, bool, error)
	GetLatest(ctx context.Context, tenantID, batchID string) (LedgerEventRecord, bool, error)
	ListByBatch(ctx context.Context, tenantID, batchID string, fromSeq, upToSeq int64) ([]LedgerEventRecord, error)
	Append(ctx context.Context, tenantID string, rec LedgerEventRecord) error
}

// ApprovalRepository defines tenant-scoped Maker-Checker approval persistence.
type ApprovalRepository interface {
	Get(ctx context.Context, tenantID, approvalID string) (ApprovalRecord, error)
	GetForUpdate(ctx context.Context, tenantID, approvalID string) (ApprovalRecord, error)
	GetByIdempotencyKey(ctx context.Context, tenantID, idempotencyKey string) (ApprovalRecord, bool, error)
	Create(ctx context.Context, tenantID string, rec ApprovalRecord) error
	Update(ctx context.Context, tenantID string, rec ApprovalRecord) error
}

// PeriodRepository defines tenant-scoped accounting period lock persistence.
type PeriodRepository interface {
	Get(ctx context.Context, tenantID, periodKey string) (PeriodRecord, error)
	GetForUpdate(ctx context.Context, tenantID, periodKey string) (PeriodRecord, error)
	Update(ctx context.Context, tenantID string, rec PeriodRecord) error
}

// RuleRepository defines read-only access to immutable settlement rule versions.
type RuleRepository interface {
	Get(ctx context.Context, tenantID, ruleVersionID string) (RuleRecord, error)
}

// AuditWriter defines the append-only audit trail sink.
type AuditWriter interface {
	Append(ctx context.Context, tenantID string, entry AuditEntry) error
}

// TxRepos bundles transactional repositories bound to a single tenant scope.
type TxRepos struct {
	Batches   BatchRepository
	Events    EventRepository
	Approvals ApprovalRepository
	Periods   PeriodRepository
	Rules     RuleRepository
	Audit     AuditWriter
}

// UnitOfWork executes fn atomically inside a tenant-scoped transaction.
type UnitOfWork interface {
	WithinTx(ctx context.Context, tenantID string, fn func(ctx context.Context, repos TxRepos) error) error
}

// Clock provides UTC timestamps outside the pure domain package.
type Clock interface{ NowUTC() time.Time }

// IDGenerator produces identifiers outside the pure domain package.
type IDGenerator interface{ NewID(prefix string) string }

// FeatureFlags exposes runtime kill-switch state to application orchestration.
type FeatureFlags interface {
	MakerCheckerEnabled() bool
	ShadowReplayEnabled() bool
}

type Deps struct {
	UoW       UnitOfWork
	Batches   BatchRepository
	Events    EventRepository
	Approvals ApprovalRepository
	Periods   PeriodRepository
	Rules     RuleRepository
	Audit     AuditWriter
	Clock     Clock
	IDs       IDGenerator
	Flags     FeatureFlags
}
type VerifyReplayCommand struct {
	BatchID                       string
	UpToSequence                  int64
	PermutationCount              int
}
type VerifyReplayOutput struct {
	Result                   domain.ReplayResult
	PermutationsChecked      int
	VarianceDeltaMicros      domain.Micros
	SnapshotChecksumVerified bool
}
type ShadowRunCommand struct {
	BaseRuleVersionID, PeriodKey, CutoffTimeLocal, CutoffTimezone, ClearingSchedule string
	ToleranceMicros, ApprovalThresholdMicros                                        domain.Micros
}
type ShadowBatchDiff struct {
	BatchID                      string
	CurrentState, SimulatedState domain.BatchState
	VarianceMicros               domain.Micros
	WouldRequireApproval         bool
}
type ShadowRunResult struct {
	BatchesEvaluated, StateFlips int64
	LedgerWrites                 int
	Diffs                        []ShadowBatchDiff
}
