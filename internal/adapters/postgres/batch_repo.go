package postgres

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

const (
	defaultBatchListLimit    = 50
	maxBatchListLimit        = 200
	defaultShadowStreamLimit = 500
	maxShadowStreamLimit     = 5000
	batchColumns             = `batch_id,tenant_id,psp_source,period_key,currency,state,gross_micros,fee_micros,refund_micros,chargeback_micros,reserve_micros,adjustment_micros,net_micros,expected_net_micros,variance_micros,root_cause_tag,rule_version_id,last_sequence_num,checksum_sha256,is_synthetic,version,created_at,updated_at`
	selectBatchSQL           = `SELECT ` + batchColumns + ` FROM batches WHERE tenant_id = $1 AND batch_id = $2`
	selectBatchForUpdateSQL  = selectBatchSQL + ` FOR UPDATE`
	insertBatchSQL           = `INSERT INTO batches (` + batchColumns + `) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`
	updateBatchSQL           = `UPDATE batches SET state=$3,gross_micros=$4,fee_micros=$5,refund_micros=$6,chargeback_micros=$7,reserve_micros=$8,adjustment_micros=$9,net_micros=$10,expected_net_micros=$11,variance_micros=$12,root_cause_tag=$13,rule_version_id=$14,last_sequence_num=$15,checksum_sha256=$16,version=$17,updated_at=$18 WHERE tenant_id = $1 AND batch_id = $2 AND version = $19`
	eventColumns             = `event_id,tenant_id,batch_id,sequence_num,idempotency_key,request_hash_sha256,event_type,from_state,to_state,reason_code,gross_micros,fee_micros,refund_micros,chargeback_micros,reserve_micros,adjustment_micros,net_micros,variance_micros,rule_version_id,actor_id,actor_role,correlation_id,prev_checksum_sha256,checksum_sha256,recorded_at`
	selectEventByIdemSQL     = `SELECT ` + eventColumns + ` FROM ledger_events WHERE tenant_id = $1 AND idempotency_key = $2`
	selectLatestEventSQL     = `SELECT ` + eventColumns + ` FROM ledger_events WHERE tenant_id = $1 AND batch_id = $2 ORDER BY sequence_num DESC LIMIT 1`
	insertEventSQL           = `INSERT INTO ledger_events (` + eventColumns + `) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25)`
	shadowStreamSQL          = `SELECT e.event_id,e.tenant_id,e.batch_id,e.sequence_num,e.idempotency_key,e.request_hash_sha256,e.event_type,e.from_state,e.to_state,e.reason_code,e.gross_micros,e.fee_micros,e.refund_micros,e.chargeback_micros,e.reserve_micros,e.adjustment_micros,e.net_micros,e.variance_micros,e.rule_version_id,e.actor_id,e.actor_role,e.correlation_id,e.prev_checksum_sha256,e.checksum_sha256,e.recorded_at FROM ledger_events e INNER JOIN batches b ON b.tenant_id = e.tenant_id AND b.batch_id = e.batch_id WHERE e.tenant_id = $1 AND ($2 = '' OR b.period_key = $2) ORDER BY e.recorded_at ASC, e.batch_id ASC, e.sequence_num ASC LIMIT $3`
)

// BatchRepo implements tenant-scoped settlement batch persistence.
type BatchRepo struct {
	pool *pgxpool.Pool
	q    querier
}

func (r *BatchRepo) Get(ctx context.Context, tenantID, batchID string) (app.BatchRecord, error) {
	return r.getWithQuery(ctx, tenantID, batchID, selectBatchSQL, pgx.ReadOnly)
}
func (r *BatchRepo) GetForUpdate(ctx context.Context, tenantID, batchID string) (app.BatchRecord, error) {
	return r.getWithQuery(ctx, tenantID, batchID, selectBatchForUpdateSQL, pgx.ReadWrite)
}
func (r *BatchRepo) getWithQuery(ctx context.Context, tenantID, batchID, query string, access pgx.TxAccessMode) (app.BatchRecord, error) {
	var rec app.BatchRecord
	err := runScoped(ctx, r.pool, r.q, tenantID, access, func(q querier) error {
		var sErr error
		rec, sErr = scanBatch(q.QueryRow(ctx, query, tenantID, batchID))
		return mapPGError(sErr, "")
	})
	return rec, err
}
func (r *BatchRepo) List(ctx context.Context, tenantID string, filter app.BatchFilter) (app.BatchPage, error) {
	limit := normalizeLimit(filter.Limit, defaultBatchListLimit, maxBatchListLimit)
	query, args := buildBatchListQuery(tenantID, filter, limit+1)
	var page app.BatchPage
	err := runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadOnly, func(q querier) error {
		rows, qErr := q.Query(ctx, query, args...)
		if qErr != nil {
			return mapPGError(qErr, "")
		}
		defer rows.Close()
		var sErr error
		page, sErr = collectBatches(ctx, rows, limit)
		return sErr
	})
	return page, err
}
func buildBatchListQuery(tenantID string, filter app.BatchFilter, fetchLimit int) (string, []any) {
	clauses, args := []string{"tenant_id = $1"}, []any{tenantID}
	for _, cond := range []struct{ col, val string }{{"period_key = $", filter.PeriodKey}, {"state = $", string(filter.State)}, {"batch_id > $", filter.Cursor}} {
		if cond.val != "" {
			args = append(args, cond.val)
			clauses = append(clauses, cond.col+strconv.Itoa(len(args)))
		}
	}
	args = append(args, fetchLimit)
	return `SELECT ` + batchColumns + ` FROM batches WHERE ` + strings.Join(clauses, " AND ") + ` ORDER BY batch_id ASC LIMIT $` + strconv.Itoa(len(args)), args
}
func collectBatches(ctx context.Context, rows pgx.Rows, limit int) (app.BatchPage, error) {
	items := make([]app.BatchRecord, 0, limit)
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return app.BatchPage{}, err
		}
		rec, err := scanBatch(rows)
		if err != nil {
			return app.BatchPage{}, mapPGError(err, "")
		}
		items = append(items, rec)
	}
	if err := rows.Err(); err != nil {
		return app.BatchPage{}, mapPGError(err, "")
	}
	if len(items) > limit {
		return app.BatchPage{Items: items[:limit], NextCursor: items[limit-1].BatchID}, nil
	}
	return app.BatchPage{Items: items}, nil
}
func (r *BatchRepo) Create(ctx context.Context, tenantID string, b app.BatchRecord) error {
	if err := ensureRecordTenant(tenantID, b.TenantID); err != nil {
		return err
	}
	return runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadWrite, func(q querier) error {
		d := b.Totals
		_, err := q.Exec(ctx, insertBatchSQL, b.BatchID, tenantID, b.PSPSource, b.PeriodKey, string(b.Currency), string(b.State),
			int64(d.Gross), int64(d.Fee), int64(d.Refund), int64(d.Chargeback), int64(d.Reserve), int64(d.Adjustment),
			int64(b.NetMicros), int64(b.ExpectedNetMicros), int64(b.VarianceMicros), string(b.RootCauseTag), b.RuleVersionID,
			b.LastSequenceNum, b.ChecksumSHA256, b.IsSynthetic, b.Version, b.CreatedAt.UTC(), b.UpdatedAt.UTC())
		return mapPGError(err, "")
	})
}
func (r *BatchRepo) Update(ctx context.Context, tenantID string, b app.BatchRecord) error {
	if err := ensureRecordTenant(tenantID, b.TenantID); err != nil {
		return err
	}
	if b.Version <= 1 {
		return domain.ErrOptimisticConflict
	}
	return runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadWrite, func(q querier) error {
		d := b.Totals
		tag, err := q.Exec(ctx, updateBatchSQL, tenantID, b.BatchID, string(b.State), int64(d.Gross), int64(d.Fee), int64(d.Refund),
			int64(d.Chargeback), int64(d.Reserve), int64(d.Adjustment), int64(b.NetMicros), int64(b.ExpectedNetMicros),
			int64(b.VarianceMicros), string(b.RootCauseTag), b.RuleVersionID, b.LastSequenceNum, b.ChecksumSHA256, b.Version, b.UpdatedAt.UTC(), b.Version-1)
		if err != nil {
			return mapPGError(err, "")
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrOptimisticConflict
		}
		return nil
	})
}

// EventRepo implements strictly append-only ledger_events storage.
type EventRepo struct {
	pool *pgxpool.Pool
	q    querier
}

func (r *EventRepo) GetByIdempotencyKey(ctx context.Context, tenantID, key string) (app.LedgerEventRecord, bool, error) {
	return r.getOptionalEvent(ctx, tenantID, selectEventByIdemSQL, tenantID, key)
}
func (r *EventRepo) GetLatest(ctx context.Context, tenantID, batchID string) (app.LedgerEventRecord, bool, error) {
	return r.getOptionalEvent(ctx, tenantID, selectLatestEventSQL, tenantID, batchID)
}
func (r *EventRepo) getOptionalEvent(ctx context.Context, tenantID, query string, args ...any) (app.LedgerEventRecord, bool, error) {
	var rec app.LedgerEventRecord
	var found bool
	err := runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadOnly, func(q querier) error {
		ev, err := scanEvent(q.QueryRow(ctx, query, args...))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return mapPGError(err, "")
		}
		rec, found = ev, true
		return nil
	})
	return rec, found, err
}
func (r *EventRepo) ListByBatch(ctx context.Context, tenantID, batchID string, fromSeq, upToSeq int64) ([]app.LedgerEventRecord, error) {
	clauses, args := []string{"tenant_id = $1", "batch_id = $2"}, []any{tenantID, batchID}
	if fromSeq > 0 {
		args = append(args, fromSeq)
		clauses = append(clauses, "sequence_num >= $"+strconv.Itoa(len(args)))
	}
	if upToSeq > 0 {
		args = append(args, upToSeq)
		clauses = append(clauses, "sequence_num <= $"+strconv.Itoa(len(args)))
	}
	query := `SELECT ` + eventColumns + ` FROM ledger_events WHERE ` + strings.Join(clauses, " AND ") + ` ORDER BY sequence_num ASC`
	var out []app.LedgerEventRecord
	err := runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadOnly, func(q querier) error {
		rows, qErr := q.Query(ctx, query, args...)
		if qErr != nil {
			return mapPGError(qErr, "")
		}
		defer rows.Close()
		var sErr error
		out, sErr = streamRows(ctx, rows, nil)
		return sErr
	})
	return out, err
}
func (r *EventRepo) Append(ctx context.Context, tenantID string, rec app.LedgerEventRecord) error {
	ev := rec.Event
	if err := ensureRecordTenant(tenantID, ev.TenantID); err != nil {
		return err
	}
	return runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadWrite, func(q querier) error {
		d := ev.Deltas
		_, err := q.Exec(ctx, insertEventSQL, ev.EventID, tenantID, ev.BatchID, ev.SequenceNum, ev.IdempotencyKey, rec.RequestHashSHA256,
			ev.EventType, nullableString(string(ev.FromState)), string(ev.ToState), ev.ReasonCode, int64(d.Gross), int64(d.Fee), int64(d.Refund),
			int64(d.Chargeback), int64(d.Reserve), int64(d.Adjustment), int64(ev.NetMicros), int64(ev.VarianceMicros), ev.RuleVersionID,
			ev.ActorID, ev.ActorRole, ev.CorrelationID, nullableString(ev.PrevChecksumSHA256), ev.ChecksumSHA256, rec.RecordedAt.UTC())
		return mapPGErrorWithSeq(err, ev.IdempotencyKey, ev.SequenceNum)
	})
}

// StreamForShadow streams bounded ledger_events rows for read-only shadow simulation.
func (r *EventRepo) StreamForShadow(ctx context.Context, tenantID, periodKey string, limit int, fn func(app.LedgerEventRecord) error) error {
	if fn == nil {
		return domain.NewValidationError("stream callback is required")
	}
	bounded := normalizeLimit(limit, defaultShadowStreamLimit, maxShadowStreamLimit)
	return runScoped(ctx, r.pool, r.q, tenantID, pgx.ReadOnly, func(q querier) error {
		rows, err := q.Query(ctx, shadowStreamSQL, tenantID, periodKey, bounded)
		if err != nil {
			return mapPGError(err, "")
		}
		defer rows.Close()
		_, err = streamRows(ctx, rows, fn)
		return err
	})
}
func streamRows(ctx context.Context, rows pgx.Rows, fn func(app.LedgerEventRecord) error) ([]app.LedgerEventRecord, error) {
	var out []app.LedgerEventRecord
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rec, err := scanEvent(rows)
		if err != nil {
			return nil, mapPGError(err, "")
		}
		if fn != nil {
			if err := fn(rec); err != nil {
				return nil, err
			}
			continue
		}
		out = append(out, rec)
	}
	return out, mapPGError(rows.Err(), "")
}
