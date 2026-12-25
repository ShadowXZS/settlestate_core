// Package postgres implements ACID, tenant-isolated PostgreSQL persistence ports.
package postgres

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

const (
	DefaultMaxConns          int32 = 16
	DefaultMinConns          int32 = 2
	DefaultMaxConnLifetime         = 30 * time.Minute
	DefaultMaxConnIdleTime         = 5 * time.Minute
	DefaultHealthCheckPeriod       = 30 * time.Second
	DefaultConnectTimeout          = 5 * time.Second
	expectedCoreTableCount         = 6
)

const readinessTablesSQL = `
SELECT COUNT(*)
FROM information_schema.tables
WHERE table_schema = 'public'
  AND table_name = ANY($1::text[])`

var requiredCoreTables = []string{
	"rule_configs",
	"accounting_periods",
	"batches",
	"ledger_events",
	"pending_approvals",
	"audit_log",
}

// Compile-time port conformance assertions.
var (
	_ app.UnitOfWork         = (*UnitOfWork)(nil)
	_ app.BatchRepository    = (*BatchRepo)(nil)
	_ app.EventRepository    = (*EventRepo)(nil)
	_ app.ApprovalRepository = (*ApprovalRepo)(nil)
	_ app.PeriodRepository   = (*PeriodRepo)(nil)
	_ app.RuleRepository     = (*RuleRepo)(nil)
	_ app.AuditWriter        = (*AuditWriter)(nil)
)

// PoolConfig configures connection pooling without leaking credentials.
type PoolConfig struct {
	DatabaseURL       string
	MaxConns          int32
	MinConns          int32
	MaxConnLifetime   time.Duration
	MaxConnIdleTime   time.Duration
	HealthCheckPeriod time.Duration
	ConnectTimeout    time.Duration
}

// ApplyDefaults fills zero-valued pool fields with safe bounded defaults.
func (c PoolConfig) ApplyDefaults() PoolConfig {
	if c.MaxConns <= 0 {
		c.MaxConns = DefaultMaxConns
	}
	if c.MinConns < 0 {
		c.MinConns = 0
	}
	if c.MinConns == 0 {
		c.MinConns = minInt32(DefaultMinConns, c.MaxConns)
	}
	if c.MinConns > c.MaxConns {
		c.MinConns = c.MaxConns
	}
	if c.MaxConnLifetime <= 0 {
		c.MaxConnLifetime = DefaultMaxConnLifetime
	}
	if c.MaxConnIdleTime <= 0 {
		c.MaxConnIdleTime = DefaultMaxConnIdleTime
	}
	if c.HealthCheckPeriod <= 0 {
		c.HealthCheckPeriod = DefaultHealthCheckPeriod
	}
	if c.ConnectTimeout <= 0 {
		c.ConnectTimeout = DefaultConnectTimeout
	}
	return c
}

// NewPool creates a validated pgxpool.Pool and verifies initial connectivity.
func NewPool(ctx context.Context, cfg PoolConfig) (*pgxpool.Pool, error) {
	cfg = cfg.ApplyDefaults()
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return nil, domain.NewValidationError("database URL is required")
	}
	poolCfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, domain.NewValidationError("invalid database connection configuration")
	}
	poolCfg.MaxConns = cfg.MaxConns
	poolCfg.MinConns = cfg.MinConns
	poolCfg.MaxConnLifetime = cfg.MaxConnLifetime
	poolCfg.MaxConnIdleTime = cfg.MaxConnIdleTime
	poolCfg.HealthCheckPeriod = cfg.HealthCheckPeriod
	poolCfg.ConnConfig.ConnectTimeout = cfg.ConnectTimeout

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, domain.ErrInternal
	}
	pingCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, domain.ErrInternal
	}
	return pool, nil
}

// CheckReadiness verifies database connectivity and presence of core schema tables.
func CheckReadiness(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return domain.ErrInternal
	}
	if err := pool.Ping(ctx); err != nil {
		return domain.ErrInternal
	}
	return CheckSchemaReady(ctx, pool)
}

// CheckSchemaReady verifies all six required tenant-isolated ledger tables exist.
func CheckSchemaReady(ctx context.Context, q querier) error {
	var count int
	if err := q.QueryRow(ctx, readinessTablesSQL, requiredCoreTables).Scan(&count); err != nil {
		return mapPGError(err, "")
	}
	if count != expectedCoreTableCount {
		return domain.ErrInternal
	}
	return nil
}

// NewRepositories returns pool-backed repositories wired for app.Deps.
func NewRepositories(pool *pgxpool.Pool) app.Deps {
	return app.Deps{
		UoW:       NewUnitOfWork(pool),
		Batches:   &BatchRepo{pool: pool},
		Events:    &EventRepo{pool: pool},
		Approvals: &ApprovalRepo{pool: pool},
		Periods:   &PeriodRepo{pool: pool},
		Rules:     &RuleRepo{pool: pool},
		Audit:     &AuditWriter{pool: pool},
	}
}

func minInt32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

// Shared row decoders for batch and ledger event projections.
func scanBatch(row pgx.Row) (app.BatchRecord, error) {
	var b app.BatchRecord
	var cur, state, tag string
	var g, f, rf, cb, rs, adj, net, exp, variance int64
	var cAt, uAt time.Time
	if err := row.Scan(&b.BatchID, &b.TenantID, &b.PSPSource, &b.PeriodKey, &cur, &state, &g, &f, &rf, &cb, &rs, &adj, &net, &exp, &variance, &tag, &b.RuleVersionID, &b.LastSequenceNum, &b.ChecksumSHA256, &b.IsSynthetic, &b.Version, &cAt, &uAt); err != nil {
		return app.BatchRecord{}, err
	}
	b.Currency, b.State, b.RootCauseTag = domain.Currency(cur), domain.BatchState(state), domain.RootCauseTag(tag)
	b.Totals = domain.LedgerDeltas{Gross: domain.Micros(g), Fee: domain.Micros(f), Refund: domain.Micros(rf), Chargeback: domain.Micros(cb), Reserve: domain.Micros(rs), Adjustment: domain.Micros(adj)}
	b.NetMicros, b.ExpectedNetMicros, b.VarianceMicros, b.CreatedAt, b.UpdatedAt = domain.Micros(net), domain.Micros(exp), domain.Micros(variance), cAt.UTC(), uAt.UTC()
	return b, nil
}

func scanEvent(row pgx.Row) (app.LedgerEventRecord, error) {
	var rec app.LedgerEventRecord
	var ev domain.LedgerEvent
	var fromSt, prevH sql.NullString
	var toSt string
	var g, f, rf, cb, rs, adj, net, variance int64
	var rAt time.Time
	if err := row.Scan(&ev.EventID, &ev.TenantID, &ev.BatchID, &ev.SequenceNum, &ev.IdempotencyKey, &rec.RequestHashSHA256, &ev.EventType, &fromSt, &toSt, &ev.ReasonCode, &g, &f, &rf, &cb, &rs, &adj, &net, &variance, &ev.RuleVersionID, &ev.ActorID, &ev.ActorRole, &ev.CorrelationID, &prevH, &ev.ChecksumSHA256, &rAt); err != nil {
		return app.LedgerEventRecord{}, err
	}
	if fromSt.Valid {
		ev.FromState = domain.BatchState(fromSt.String)
	}
	if prevH.Valid {
		ev.PrevChecksumSHA256 = prevH.String
	}
	ev.ToState = domain.BatchState(toSt)
	ev.Deltas = domain.LedgerDeltas{Gross: domain.Micros(g), Fee: domain.Micros(f), Refund: domain.Micros(rf), Chargeback: domain.Micros(cb), Reserve: domain.Micros(rs), Adjustment: domain.Micros(adj)}
	ev.NetMicros, ev.VarianceMicros, rec.Event, rec.RecordedAt = domain.Micros(net), domain.Micros(variance), ev, rAt.UTC()
	return rec, nil
}

func normalizeLimit(limit, def, max int) int {
	if limit <= 0 {
		return def
	}
	if limit > max {
		return max
	}
	return limit
}
