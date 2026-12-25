package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"settlestate-core/internal/app"
)

const (
	emptyAuditMetadataJSON = `{}`

	selectLatestAuditHashSQL = `SELECT entry_hash_sha256 FROM audit_log
		WHERE tenant_id = $1 ORDER BY audit_id DESC LIMIT 1`

	insertAuditSQL = `INSERT INTO audit_log (
		tenant_id, batch_id, period_key, actor_id, actor_role, action,
		from_state, to_state, outcome, error_code, reason_code,
		correlation_id, idempotency_key, prev_hash_sha256, entry_hash_sha256,
		metadata_json, recorded_at
	) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::jsonb,$17)`
)

// AuditWriter appends tamper-evident, secret-free records to audit_log.
type AuditWriter struct {
	pool *pgxpool.Pool
	q    querier
}

// Append writes one immutable audit_log entry; updates and deletes are never issued.
func (w *AuditWriter) Append(ctx context.Context, tenantID string, entry app.AuditEntry) error {
	if err := ensureRecordTenant(tenantID, entry.TenantID); err != nil {
		return err
	}
	return runScoped(ctx, w.pool, w.q, tenantID, pgx.ReadWrite, func(q querier) error {
		prevHash, err := latestAuditHash(ctx, q, tenantID)
		if err != nil {
			return err
		}
		recordedAt := entry.RecordedAt.UTC()
		entryHash := computeAuditHash(tenantID, prevHash, entry, recordedAt)
		_, err = q.Exec(ctx, insertAuditSQL,
			tenantID, nullableString(entry.BatchID), nullableString(entry.PeriodKey),
			entry.ActorID, entry.ActorRole, entry.Action,
			nullableString(string(entry.FromState)), nullableString(string(entry.ToState)),
			entry.Outcome, nullableString(string(entry.ErrorCode)), nullableString(entry.ReasonCode),
			entry.CorrelationID, nullableString(entry.IdempotencyKey),
			nullableString(prevHash), entryHash, emptyAuditMetadataJSON, recordedAt,
		)
		return mapPGError(err, entry.IdempotencyKey)
	})
}

func latestAuditHash(ctx context.Context, q querier, tenantID string) (string, error) {
	var hash string
	err := q.QueryRow(ctx, selectLatestAuditHashSQL, tenantID).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", mapPGError(err, "")
	}
	return hash, nil
}

// computeAuditHash produces a deterministic SHA-256 hex digest over PII-free audit fields.
func computeAuditHash(tenantID, prevHash string, e app.AuditEntry, recordedAt time.Time) string {
	var b strings.Builder
	writeLenPrefixed(&b,
		tenantID, e.BatchID, e.PeriodKey, e.ActorID, e.ActorRole, e.Action,
		string(e.FromState), string(e.ToState), e.Outcome, string(e.ErrorCode),
		e.ReasonCode, e.CorrelationID, e.IdempotencyKey, prevHash,
		recordedAt.UTC().Format(time.RFC3339Nano),
	)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func writeLenPrefixed(b *strings.Builder, fields ...string) {
	for _, f := range fields {
		b.WriteString(strconv.Itoa(len(f)))
		b.WriteByte(':')
		b.WriteString(f)
		b.WriteByte('|')
	}
}
