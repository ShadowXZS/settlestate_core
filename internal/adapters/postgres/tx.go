package postgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

// setLocalTenantSQL is the parameterized transaction-local equivalent of
// SET LOCAL app.current_tenant_id = $1 (PostgreSQL disallows $1 in SET statements).
const setLocalTenantSQL = `SELECT set_config('app.current_tenant_id', $1, true)`

const (
	pgCodeUniqueViolation     = "23505"
	pgCodeCheckViolation      = "23514"
	pgCodeForeignKeyViolation = "23503"
	pgCodeInvalidTextRep      = "22P02"
	pgCodeNumericOutOfRange   = "22003"
	pgCodeSerializationFail   = "40001"
	pgCodeDeadlockDetected    = "40P01"
	pgCodeInsufficientPriv    = "42501"

	constraintEventIdem    = "uq_ledger_events_tenant_idem"
	constraintEventSeq     = "uq_ledger_events_batch_seq"
	constraintApprovalIdem = "uq_pending_approvals_tenant_idem"
	constraintApprovalSoD  = "chk_pending_approvals_sod"
)

// querier abstracts pgx.Tx and pgxpool.Pool query execution for boundary testing.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// UnitOfWork runs application work inside a single tenant-scoped ACID transaction.
type UnitOfWork struct {
	pool *pgxpool.Pool
}

// NewUnitOfWork constructs a UnitOfWork backed by pool.
func NewUnitOfWork(pool *pgxpool.Pool) *UnitOfWork {
	return &UnitOfWork{pool: pool}
}

// WithinTx starts a transaction, pins app.current_tenant_id locally, and invokes fn.
func (u *UnitOfWork) WithinTx(ctx context.Context, tenantID string, fn func(ctx context.Context, repos app.TxRepos) error) error {
	if u == nil || u.pool == nil {
		return domain.ErrInternal
	}
	if err := validateTenantID(tenantID); err != nil {
		return err
	}
	tx, err := u.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return mapPGError(err, "")
	}
	defer rollbackQuietly(ctx, tx)

	if err := setLocalTenant(ctx, tx, tenantID); err != nil {
		return err
	}
	if err := fn(ctx, txRepos(tx)); err != nil {
		return mapPGError(err, "")
	}
	if err := tx.Commit(ctx); err != nil {
		return mapPGError(err, "")
	}
	return nil
}

func txRepos(tx pgx.Tx) app.TxRepos {
	return app.TxRepos{
		Batches:   &BatchRepo{q: tx},
		Events:    &EventRepo{q: tx},
		Approvals: &ApprovalRepo{q: tx},
		Periods:   &PeriodRepo{q: tx},
		Rules:     &RuleRepo{q: tx},
		Audit:     &AuditWriter{q: tx},
	}
}

// runScoped executes fn with an active transaction pinned to tenantID.
func runScoped(ctx context.Context, pool *pgxpool.Pool, q querier, tenantID string, access pgx.TxAccessMode, fn func(querier) error) error {
	if err := validateTenantID(tenantID); err != nil {
		return err
	}
	if q != nil {
		return fn(q)
	}
	if pool == nil {
		return domain.ErrInternal
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: access})
	if err != nil {
		return mapPGError(err, "")
	}
	defer rollbackQuietly(ctx, tx)

	if err := setLocalTenant(ctx, tx, tenantID); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return mapPGError(err, "")
	}
	return nil
}

func setLocalTenant(ctx context.Context, q querier, tenantID string) error {
	if err := validateTenantID(tenantID); err != nil {
		return err
	}
	var applied string
	if err := q.QueryRow(ctx, setLocalTenantSQL, tenantID).Scan(&applied); err != nil {
		return mapPGError(err, "")
	}
	return nil
}

func validateTenantID(tenantID string) error {
	if strings.TrimSpace(tenantID) == "" {
		return domain.ErrUnauthorized
	}
	return nil
}

func ensureRecordTenant(scopeTenant, recordTenant string) error {
	if err := validateTenantID(scopeTenant); err != nil {
		return err
	}
	if recordTenant != "" && recordTenant != scopeTenant {
		return domain.NewTenantNotFound()
	}
	return nil
}

func rollbackQuietly(ctx context.Context, tx pgx.Tx) {
	if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		return
	}
}

// mapPGError converts storage errors into safe domain errors with zero SQL leakage.
func mapPGError(err error, idempotencyKey string) error {
	return mapPGErrorWithSeq(err, idempotencyKey, 0)
}

func mapPGErrorWithSeq(err error, idempotencyKey string, seq int64) error {
	if err == nil {
		return nil
	}
	if de, ok := domain.AsDomainError(err); ok {
		return de
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.NewTenantNotFound()
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return mapPgCode(pgErr, idempotencyKey, seq)
	}
	return domain.ErrInternal
}

func mapPgCode(pgErr *pgconn.PgError, idempotencyKey string, seq int64) error {
	switch pgErr.Code {
	case pgCodeUniqueViolation:
		return mapUniqueViolation(pgErr.ConstraintName, idempotencyKey, seq)
	case pgCodeCheckViolation:
		if pgErr.ConstraintName == constraintApprovalSoD {
			return domain.NewSoDViolation()
		}
		return domain.NewValidationError("record failed storage constraint validation")
	case pgCodeForeignKeyViolation:
		return domain.NewTenantNotFound()
	case pgCodeInvalidTextRep:
		return domain.NewValidationError("invalid identifier or field format")
	case pgCodeNumericOutOfRange:
		return domain.NewOverflowError("storage")
	case pgCodeSerializationFail, pgCodeDeadlockDetected:
		return domain.ErrOptimisticConflict
	case pgCodeInsufficientPriv:
		return domain.ErrForbidden
	default:
		return domain.ErrInternal
	}
}

func mapUniqueViolation(constraint, idempotencyKey string, seq int64) error {
	switch constraint {
	case constraintEventIdem, constraintApprovalIdem:
		if strings.TrimSpace(idempotencyKey) != "" {
			return domain.NewIdempotencyConflict(idempotencyKey)
		}
		return domain.ErrIdempotencyConflict
	case constraintEventSeq:
		return domain.NewSequenceGap(seq, seq)
	default:
		return domain.ErrOptimisticConflict
	}
}

func nullableString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func nullableTime(t time.Time) sql.NullTime {
	if t.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: t.UTC(), Valid: true}
}
