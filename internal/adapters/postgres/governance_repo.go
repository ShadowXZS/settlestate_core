package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

const (
	approvalColumns            = `approval_id,tenant_id,batch_id,period_key,rule_version_id,idempotency_key,request_hash_sha256,from_state,to_state,reason_code,gross_micros,fee_micros,refund_micros,chargeback_micros,reserve_micros,adjustment_micros,proposed_abs_delta_micros,approval_threshold_micros,maker_actor_id,checker_actor_id,status,decision_reason_code,decision_note,correlation_id,version,created_at,decided_at,expires_at`
	selectApprovalSQL          = `SELECT ` + approvalColumns + ` FROM pending_approvals WHERE tenant_id = $1 AND approval_id = $2`
	selectApprovalForUpdateSQL = selectApprovalSQL + ` FOR UPDATE`
	selectApprovalByIdemSQL    = `SELECT ` + approvalColumns + ` FROM pending_approvals WHERE tenant_id = $1 AND idempotency_key = $2`
	insertApprovalSQL          = `INSERT INTO pending_approvals (` + approvalColumns + `) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28)`
	updateApprovalSQL          = `UPDATE pending_approvals SET checker_actor_id=$3,status=$4,decision_reason_code=$5,decision_note=$6,version=$7,decided_at=$8 WHERE tenant_id = $1 AND approval_id = $2 AND version = $9`
	periodColumns              = `tenant_id,period_key,lock_state,soft_locked_at,soft_locked_by_actor_id,hard_locked_at,hard_locked_by_actor_id,reason_code,version,updated_at`
	selectPeriodSQL            = `SELECT ` + periodColumns + ` FROM accounting_periods WHERE tenant_id = $1 AND period_key = $2`
	selectPeriodForUpdateSQL   = selectPeriodSQL + ` FOR UPDATE`
	updatePeriodSQL            = `UPDATE accounting_periods SET lock_state=$3,soft_locked_at=$4,soft_locked_by_actor_id=$5,hard_locked_at=$6,hard_locked_by_actor_id=$7,reason_code=$8,version=$9,updated_at=$10 WHERE tenant_id = $1 AND period_key = $2 AND version = $11`
	selectRuleSQL              = `SELECT tenant_id,rule_version_id,psp_source,currency,tolerance_micros,approval_threshold_micros,cutoff_time_local,cutoff_timezone,clearing_schedule,is_active,created_by_actor_id,checksum_sha256,created_at FROM rule_configs WHERE tenant_id = $1 AND rule_version_id = $2`
)

// ApprovalRepo implements tenant-scoped Maker-Checker approval persistence.
type ApprovalRepo struct {
	pool *pgxpool.Pool
	q    querier
}

// Get fetches one approval record scoped strictly to tenantID.
func (r *ApprovalRepo) Get(ctx context.Context, tenantID, approvalID string) (app.ApprovalRecord, error) {
	return r.getWithQuery(ctx, tenantID, approvalID, selectApprovalSQL, pgx.ReadOnly)
}

// GetForUpdate fetches and row-locks an approval record for SoD decision updates.
func (r *ApprovalRepo) GetForUpdate(ctx context.Context, tenantID, approvalID string) (app.ApprovalRecord, error) {
	return r.getWithQuery(ctx, tenantID, approvalID, selectApprovalForUpdateSQL, pgx.ReadWrite)
}

func (r *ApprovalRepo) getWithQuery(ctx context.Context, tenantID, approvalID, query string, access pgx.TxAccessMode) (app.ApprovalRecord, error) {
	var rec app.ApprovalRecord
	err := runScoped(ctx, r.pool, r.q, tenantID, access, func(q querier) error {
		var sErr error
		rec, sErr = scanApproval(q.QueryRow(ctx, query, tenantID, approvalID))
		return mapPGError(sErr, "")
	})
	return rec, err
}

// GetByIdempotencyKey looks up an approval request by tenant-scoped idempotency key.
func (r *ApprovalRepo) GetByIdempotencyKey(ctx context.Context, tenantID, idempotencyKey string) (app.ApprovalRecord, bool, error) {
	var rec app.ApprovalRecord
	var found bool
	err := runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadOnly, func(q querier) error {
		ap, err := scanApproval(q.QueryRow(ctx, selectApprovalByIdemSQL, tenantID, idempotencyKey))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return mapPGError(err, "")
		}
		rec, found = ap, true
		return nil
	})
	return rec, found, err
}

// Create inserts a new Maker-Checker approval request.
func (r *ApprovalRepo) Create(ctx context.Context, tenantID string, a app.ApprovalRecord) error {
	if err := ensureRecordTenant(tenantID, a.TenantID); err != nil {
		return err
	}
	return runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadWrite, func(q querier) error {
		d := a.Deltas
		_, err := q.Exec(ctx, insertApprovalSQL, a.ApprovalID, tenantID, a.BatchID, a.PeriodKey, a.RuleVersionID, a.IdempotencyKey,
			a.RequestHashSHA256, string(a.FromState), string(a.ToState), a.ReasonCode, int64(d.Gross), int64(d.Fee), int64(d.Refund),
			int64(d.Chargeback), int64(d.Reserve), int64(d.Adjustment), int64(a.ProposedAbsDeltaMicros), int64(a.ApprovalThresholdMicros),
			a.MakerActorID, nullableString(a.CheckerActorID), string(a.Status), nullableString(a.DecisionReasonCode),
			nullableString(a.DecisionNote), a.CorrelationID, a.Version, a.CreatedAt.UTC(), nullableTime(a.DecidedAt), a.ExpiresAt.UTC())
		return mapPGError(err, a.IdempotencyKey)
	})
}

// Update persists a Maker-Checker decision with optimistic version locking.
func (r *ApprovalRepo) Update(ctx context.Context, tenantID string, a app.ApprovalRecord) error {
	if err := ensureRecordTenant(tenantID, a.TenantID); err != nil {
		return err
	}
	if a.Version <= 1 {
		return domain.ErrOptimisticConflict
	}
	return runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadWrite, func(q querier) error {
		tag, err := q.Exec(ctx, updateApprovalSQL, tenantID, a.ApprovalID, nullableString(a.CheckerActorID), string(a.Status),
			nullableString(a.DecisionReasonCode), nullableString(a.DecisionNote), a.Version, nullableTime(a.DecidedAt), a.Version-1)
		if err != nil {
			return mapPGError(err, a.IdempotencyKey)
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrOptimisticConflict
		}
		return nil
	})
}

// PeriodRepo implements tenant-scoped accounting period lock persistence.
type PeriodRepo struct {
	pool *pgxpool.Pool
	q    querier
}

// Get fetches one accounting period lock state scoped to tenantID.
func (r *PeriodRepo) Get(ctx context.Context, tenantID, periodKey string) (app.PeriodRecord, error) {
	return r.getWithQuery(ctx, tenantID, periodKey, selectPeriodSQL, pgx.ReadOnly)
}

// GetForUpdate fetches and row-locks an accounting period row inside a transaction.
func (r *PeriodRepo) GetForUpdate(ctx context.Context, tenantID, periodKey string) (app.PeriodRecord, error) {
	return r.getWithQuery(ctx, tenantID, periodKey, selectPeriodForUpdateSQL, pgx.ReadWrite)
}

func (r *PeriodRepo) getWithQuery(ctx context.Context, tenantID, periodKey, query string, access pgx.TxAccessMode) (app.PeriodRecord, error) {
	var rec app.PeriodRecord
	err := runScoped(ctx, r.pool, r.q, tenantID, access, func(q querier) error {
		var sErr error
		rec, sErr = scanPeriod(q.QueryRow(ctx, query, tenantID, periodKey))
		return mapPGError(sErr, "")
	})
	return rec, err
}

// Update advances an accounting period lock state with optimistic version locking.
func (r *PeriodRepo) Update(ctx context.Context, tenantID string, p app.PeriodRecord) error {
	if err := ensureRecordTenant(tenantID, p.TenantID); err != nil {
		return err
	}
	if p.Version <= 1 {
		return domain.ErrOptimisticConflict
	}
	return runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadWrite, func(q querier) error {
		tag, err := q.Exec(ctx, updatePeriodSQL, tenantID, p.PeriodKey, string(p.LockState), nullableTime(p.SoftLockedAt),
			nullableString(p.SoftLockedByActorID), nullableTime(p.HardLockedAt), nullableString(p.HardLockedByActorID),
			nullableString(p.ReasonCode), p.Version, p.UpdatedAt.UTC(), p.Version-1)
		if err != nil {
			return mapPGError(err, "")
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrOptimisticConflict
		}
		return nil
	})
}

// RuleRepo implements read-only access to immutable settlement rule versions.
type RuleRepo struct {
	pool *pgxpool.Pool
	q    querier
}

// Get fetches one immutable settlement rule version scoped to tenantID.
func (r *RuleRepo) Get(ctx context.Context, tenantID, ruleVersionID string) (app.RuleRecord, error) {
	var rec app.RuleRecord
	err := runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadOnly, func(q querier) error {
		var sErr error
		rec, sErr = scanRule(q.QueryRow(ctx, selectRuleSQL, tenantID, ruleVersionID))
		return mapPGError(sErr, "")
	})
	return rec, err
}

func scanApproval(row pgx.Row) (app.ApprovalRecord, error) {
	var a app.ApprovalRecord
	var fromSt, toSt, status string
	var checker, decReason, decNote sql.NullString
	var decidedAt sql.NullTime
	var cAt, eAt time.Time
	var g, f, rf, cb, rs, adj, absD, thr int64
	err := row.Scan(&a.ApprovalID, &a.TenantID, &a.BatchID, &a.PeriodKey, &a.RuleVersionID, &a.IdempotencyKey, &a.RequestHashSHA256, &fromSt, &toSt, &a.ReasonCode, &g, &f, &rf, &cb, &rs, &adj, &absD, &thr, &a.MakerActorID, &checker, &status, &decReason, &decNote, &a.CorrelationID, &a.Version, &cAt, &decidedAt, &eAt)
	if err != nil {
		return app.ApprovalRecord{}, err
	}
	a.FromState, a.ToState, a.Status = domain.BatchState(fromSt), domain.BatchState(toSt), app.ApprovalStatus(status)
	a.Deltas = domain.LedgerDeltas{Gross: domain.Micros(g), Fee: domain.Micros(f), Refund: domain.Micros(rf), Chargeback: domain.Micros(cb), Reserve: domain.Micros(rs), Adjustment: domain.Micros(adj)}
	a.ProposedAbsDeltaMicros, a.ApprovalThresholdMicros, a.CreatedAt, a.ExpiresAt = domain.Micros(absD), domain.Micros(thr), cAt.UTC(), eAt.UTC()
	if checker.Valid {
		a.CheckerActorID = checker.String
	}
	if decReason.Valid {
		a.DecisionReasonCode = decReason.String
	}
	if decNote.Valid {
		a.DecisionNote = decNote.String
	}
	if decidedAt.Valid {
		a.DecidedAt = decidedAt.Time.UTC()
	}
	return a, nil
}

func scanPeriod(row pgx.Row) (app.PeriodRecord, error) {
	var p app.PeriodRecord
	var lockSt string
	var softAt, hardAt sql.NullTime
	var softBy, hardBy, reason sql.NullString
	var uAt time.Time
	if err := row.Scan(&p.TenantID, &p.PeriodKey, &lockSt, &softAt, &softBy, &hardAt, &hardBy, &reason, &p.Version, &uAt); err != nil {
		return app.PeriodRecord{}, err
	}
	p.LockState, p.UpdatedAt = domain.PeriodLockState(lockSt), uAt.UTC()
	if softAt.Valid {
		p.SoftLockedAt = softAt.Time.UTC()
	}
	if hardAt.Valid {
		p.HardLockedAt = hardAt.Time.UTC()
	}
	if softBy.Valid {
		p.SoftLockedByActorID = softBy.String
	}
	if hardBy.Valid {
		p.HardLockedByActorID = hardBy.String
	}
	if reason.Valid {
		p.ReasonCode = reason.String
	}
	return p, nil
}

func scanRule(row pgx.Row) (app.RuleRecord, error) {
	var rec app.RuleRecord
	var cur string
	var tol, thr int64
	var cAt time.Time
	if err := row.Scan(&rec.TenantID, &rec.Config.RuleVersionID, &rec.Config.PSPSource, &cur, &tol, &thr, &rec.Config.CutoffTimeLocal, &rec.Config.CutoffTimezone, &rec.Config.ClearingSchedule, &rec.IsActive, &rec.CreatedByActorID, &rec.ChecksumSHA256, &cAt); err != nil {
		return app.RuleRecord{}, err
	}
	rec.Config.Currency, rec.Config.ToleranceMicros, rec.Config.ApprovalThresholdMicros, rec.CreatedAt = domain.Currency(cur), domain.Micros(tol), domain.Micros(thr), cAt.UTC()
	return rec, nil
}
