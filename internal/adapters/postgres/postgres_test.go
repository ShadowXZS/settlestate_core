package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

type stubRow struct{ scanFn func(dest ...any) error }

func (r stubRow) Scan(dest ...any) error { return r.scanFn(dest...) }

type stubQuerier struct {
	lastSQL  string
	lastArgs []any
	execErr  error
	execTag  pgconn.CommandTag
	rowFn    func(sql string, args ...any) pgx.Row
	rowsFn   func(sql string, args ...any) (pgx.Rows, error)
}

func (s *stubQuerier) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	s.lastSQL, s.lastArgs = sql, args
	return s.execTag, s.execErr
}

func (s *stubQuerier) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	s.lastSQL, s.lastArgs = sql, args
	return s.rowsFn(sql, args...)
}

func (s *stubQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	s.lastSQL, s.lastArgs = sql, args
	if s.rowFn != nil {
		return s.rowFn(sql, args...)
	}
	return stubRow{func(dest ...any) error { return pgx.ErrNoRows }}
}

type stubRows struct {
	idx, total int
	closed     bool
	err        error
	scanFn     func(idx int, dest ...any) error
}

func (r *stubRows) Close()                                       { r.closed = true }
func (r *stubRows) Err() error                                   { return r.err }
func (r *stubRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *stubRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *stubRows) Values() ([]any, error)                       { return nil, nil }
func (r *stubRows) RawValues() [][]byte                          { return nil }
func (r *stubRows) Conn() *pgx.Conn                              { return nil }
func (r *stubRows) Next() bool {
	if r.idx >= r.total {
		return false
	}
	r.idx++
	return true
}
func (r *stubRows) Scan(dest ...any) error { return r.scanFn(r.idx, dest...) }

func TestSetLocalTenant_ParameterizedAndFailClosed(t *testing.T) {
	q := &stubQuerier{
		rowFn: func(_ string, args ...any) pgx.Row {
			return stubRow{func(dest ...any) error {
				*dest[0].(*string) = args[0].(string)
				return nil
			}}
		},
	}
	if err := setLocalTenant(context.Background(), q, "   "); !domain.IsCode(err, domain.ErrCodeUnauthorized) {
		t.Fatalf("expected UNAUTHORIZED for blank tenant, got %v", err)
	}
	injected := "tenant_a'; DROP TABLE batches; --"
	if err := setLocalTenant(context.Background(), q, injected); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if q.lastSQL != setLocalTenantSQL || !strings.Contains(q.lastSQL, "$1") || strings.Contains(q.lastSQL, injected) {
		t.Fatalf("tenant ID must be bound as $1, got sql=%q", q.lastSQL)
	}
	if len(q.lastArgs) != 1 || q.lastArgs[0] != injected {
		t.Fatalf("unexpected bound args: %+v", q.lastArgs)
	}
}

func TestMapPGError_DomainCodesAndZeroSQLBias(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		idemKey  string
		seq      int64
		wantCode domain.ErrorCode
		wantHTTP int
	}{
		{"not found", pgx.ErrNoRows, "", 0, domain.ErrCodeTenantNotFound, 404},
		{"event idem conflict", &pgconn.PgError{Code: pgCodeUniqueViolation, ConstraintName: constraintEventIdem, Detail: "Key (acct_num)=(4111-SECRET) exists"}, "idem-1", 0, domain.ErrCodeIdempotencyConflict, 409},
		{"approval idem conflict", &pgconn.PgError{Code: pgCodeUniqueViolation, ConstraintName: constraintApprovalIdem, Detail: "raw sql detail"}, "idem-2", 0, domain.ErrCodeIdempotencyConflict, 409},
		{"sequence duplicate", &pgconn.PgError{Code: pgCodeUniqueViolation, ConstraintName: constraintEventSeq, Detail: "raw sql detail"}, "", 4, domain.ErrCodeSequenceGap, 409},
		{"sod check violation", &pgconn.PgError{Code: pgCodeCheckViolation, ConstraintName: constraintApprovalSoD}, "", 0, domain.ErrCodeSoDViolation, 403},
		{"fk anti enumeration", &pgconn.PgError{Code: pgCodeForeignKeyViolation, Detail: "tenant_b exists"}, "", 0, domain.ErrCodeTenantNotFound, 404},
		{"numeric overflow", &pgconn.PgError{Code: pgCodeNumericOutOfRange}, "", 0, domain.ErrCodeOverflow, 422},
		{"serialization retry", &pgconn.PgError{Code: pgCodeSerializationFail}, "", 0, domain.ErrCodeOptimisticConflict, 409},
		{"rls privilege denied", &pgconn.PgError{Code: pgCodeInsufficientPriv}, "", 0, domain.ErrCodeForbidden, 403},
		{"unknown pg error redacted", &pgconn.PgError{Code: "XX000", Message: "SELECT secret_token FROM raw_stmt", Detail: "4111111111111111"}, "", 0, domain.ErrCodeInternal, 500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mapped := mapPGErrorWithSeq(tc.err, tc.idemKey, tc.seq)
			de, ok := domain.AsDomainError(mapped)
			if !ok || de.Code != tc.wantCode || de.HTTPStatus() != tc.wantHTTP {
				t.Fatalf("got %+v (ok=%v), want code=%s status=%d", de, ok, tc.wantCode, tc.wantHTTP)
			}
			for _, forbidden := range []string{"4111", "secret_token", "raw_stmt", "raw sql detail", "tenant_b", constraintEventIdem} {
				if strings.Contains(de.Error(), forbidden) {
					t.Fatalf("mapped error leaked internal token %q: %s", forbidden, de.Error())
				}
			}
		})
	}
}

func TestCrossTenantGuardsAndNotFoundMapping(t *testing.T) {
	q := &stubQuerier{}
	batchRepo := &BatchRepo{q: q}
	eventRepo := &EventRepo{q: q}
	approvalRepo := &ApprovalRepo{q: q}
	periodRepo := &PeriodRepo{q: q}
	auditWriter := &AuditWriter{q: q}
	ctx := context.Background()

	if _, err := batchRepo.Get(ctx, "tenant_a", "b1"); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND on missing batch, got %v", err)
	}
	if !strings.Contains(q.lastSQL, "tenant_id = $1") {
		t.Fatalf("expected explicit tenant_id predicate, got %q", q.lastSQL)
	}
	if err := batchRepo.Create(ctx, "tenant_a", app.BatchRecord{TenantID: "tenant_b"}); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND on cross-tenant batch create, got %v", err)
	}
	if err := eventRepo.Append(ctx, "tenant_a", app.LedgerEventRecord{Event: domain.LedgerEvent{TenantID: "tenant_b"}}); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND on cross-tenant event append, got %v", err)
	}
	if err := approvalRepo.Create(ctx, "tenant_a", app.ApprovalRecord{TenantID: "tenant_b"}); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND on cross-tenant approval create, got %v", err)
	}
	if err := periodRepo.Update(ctx, "tenant_a", app.PeriodRecord{TenantID: "tenant_b", Version: 2}); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND on cross-tenant period update, got %v", err)
	}
	if err := auditWriter.Append(ctx, "tenant_a", app.AuditEntry{TenantID: "tenant_b"}); !domain.IsCode(err, domain.ErrCodeTenantNotFound) {
		t.Fatalf("expected TENANT_NOT_FOUND on cross-tenant audit append, got %v", err)
	}
}

func TestStreamForShadow_BoundedAndClosesRows(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	rows := &stubRows{
		total: 2,
		scanFn: func(idx int, dest ...any) error {
			*dest[0].(*string) = "evt"
			*dest[1].(*string) = "tenant_a"
			*dest[2].(*string) = "b1"
			*dest[3].(*int64) = int64(idx)
			*dest[8].(*string) = string(domain.StateIngested)
			*dest[24].(*time.Time) = now
			return nil
		},
	}
	q := &stubQuerier{rowsFn: func(_ string, _ ...any) (pgx.Rows, error) { return rows, nil }}
	repo := &EventRepo{q: q}
	var seen []int64
	err := repo.StreamForShadow(context.Background(), "tenant_a", "2026-12", 999999, func(rec app.LedgerEventRecord) error {
		seen = append(seen, rec.Event.SequenceNum)
		return nil
	})
	if err != nil || !rows.closed || len(seen) != 2 {
		t.Fatalf("stream failed: err=%v closed=%v seen=%v", err, rows.closed, seen)
	}
	if got := q.lastArgs[2].(int); got != maxShadowStreamLimit {
		t.Fatalf("expected limit clamped to %d, got %d", maxShadowStreamLimit, got)
	}
}

func TestAppendOnlyAndBatchQueryInvariants(t *testing.T) {
	for _, stmt := range []string{selectEventByIdemSQL, selectLatestEventSQL, insertEventSQL, shadowStreamSQL, selectLatestAuditHashSQL, insertAuditSQL} {
		upper := strings.ToUpper(stmt)
		if strings.Contains(upper, "UPDATE ") || strings.Contains(upper, "DELETE ") {
			t.Fatalf("forbidden mutating statement targeting append-only table: %s", stmt)
		}
		if !strings.Contains(stmt, "tenant_id = $1") && !strings.Contains(upper, "INSERT INTO") {
			t.Fatalf("missing tenant_id predicate in query: %s", stmt)
		}
	}
	if !strings.Contains(selectBatchForUpdateSQL, "FOR UPDATE") || !strings.Contains(selectApprovalForUpdateSQL, "FOR UPDATE") || !strings.Contains(selectPeriodForUpdateSQL, "FOR UPDATE") {
		t.Fatalf("expected FOR UPDATE locking on batch, approval, and period lock queries")
	}
	query, args := buildBatchListQuery("tenant_a", app.BatchFilter{PeriodKey: "2026-12", State: domain.StateVarianceHold, Cursor: "b10"}, 25)
	if !strings.Contains(query, "tenant_id = $1") || !strings.Contains(query, "LIMIT $5") || len(args) != 5 {
		t.Fatalf("unexpected batch list query=%q args=%+v", query, args)
	}
}

func TestComputeAuditHash_Deterministic(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	entry := app.AuditEntry{
		TenantID: "tenant_a", BatchID: "b1", PeriodKey: "2026-12",
		ActorID: "actor_1", ActorRole: string(app.RoleReconciler),
		Action: app.EventTypeStateTransition, FromState: domain.StateIngested,
		ToState: domain.StateMatched, Outcome: app.AuditOutcomeAllowed,
		ReasonCode: "OK", CorrelationID: "corr_1", IdempotencyKey: "idem_1",
	}
	h1 := computeAuditHash("tenant_a", "", entry, now)
	h2 := computeAuditHash("tenant_a", "", entry, now)
	h3 := computeAuditHash("tenant_a", h1, entry, now)
	if len(h1) != 64 || h1 != h2 || h1 == h3 {
		t.Fatalf("unexpected audit hash behavior: len=%d h1=%s h2=%s h3=%s", len(h1), h1, h2, h3)
	}
}
