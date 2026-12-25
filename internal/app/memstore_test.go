package app_test

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

type fixedClock struct{ now time.Time }
func (c fixedClock) NowUTC() time.Time { return c.now }

type seqIDGen struct {
	mu  sync.Mutex
	seq int
}
func (g *seqIDGen) NewID(prefix string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seq++
	return fmt.Sprintf("%s_%d", prefix, g.seq)
}

type fakeFlags struct{ makerChecker, shadowReplay bool }
func (f *fakeFlags) MakerCheckerEnabled() bool { return f.makerChecker }
func (f *fakeFlags) ShadowReplayEnabled() bool { return f.shadowReplay }

type memStore struct {
	mu        sync.Mutex
	batches   map[string]app.BatchRecord
	events    map[string][]app.LedgerEventRecord
	eventsByK map[string]app.LedgerEventRecord
	approvals map[string]app.ApprovalRecord
	apprByK   map[string]app.ApprovalRecord
	periods   map[string]app.PeriodRecord
	rules     map[string]app.RuleRecord
	audits    []app.AuditEntry
	writes    int
}

func key2(a, b string) string { return a + "\x00" + b }

func newMemStore() *memStore {
	return &memStore{
		batches:   make(map[string]app.BatchRecord),
		events:    make(map[string][]app.LedgerEventRecord),
		eventsByK: make(map[string]app.LedgerEventRecord),
		approvals: make(map[string]app.ApprovalRecord),
		apprByK:   make(map[string]app.ApprovalRecord),
		periods:   make(map[string]app.PeriodRecord),
		rules:     make(map[string]app.RuleRecord),
	}
}

func (m *memStore) WithinTx(ctx context.Context, tenantID string, fn func(context.Context, app.TxRepos) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tenantID == "" {
		return domain.ErrUnauthorized
	}
	return fn(ctx, app.TxRepos{
		Batches: m, Events: m, Approvals: approvalRepoAdapter{m},
		Periods: periodRepoAdapter{m}, Rules: ruleRepoAdapter{m}, Audit: auditAdapter{m},
	})
}

func (m *memStore) Get(_ context.Context, tenantID, batchID string) (app.BatchRecord, error) {
	b, ok := m.batches[key2(tenantID, batchID)]
	if !ok {
		return app.BatchRecord{}, domain.NewTenantNotFound()
	}
	return b, nil
}

func (m *memStore) GetForUpdate(ctx context.Context, tenantID, batchID string) (app.BatchRecord, error) {
	return m.Get(ctx, tenantID, batchID)
}
func (m *memStore) List(_ context.Context, tenantID string, filter app.BatchFilter) (app.BatchPage, error) {
	var all []app.BatchRecord
	for _, b := range m.batches {
		if b.TenantID == tenantID && (filter.PeriodKey == "" || b.PeriodKey == filter.PeriodKey) && (filter.State == "" || b.State == filter.State) {
			all = append(all, b)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].BatchID < all[j].BatchID })
	start := 0
	if filter.Cursor != "" {
		start, _ = strconv.Atoi(filter.Cursor)
	}
	if start >= len(all) {
		return app.BatchPage{}, nil
	}
	end := len(all)
	if filter.Limit > 0 && start+filter.Limit < end {
		end = start + filter.Limit
	}
	next := ""
	if end < len(all) {
		next = strconv.Itoa(end)
	}
	return app.BatchPage{Items: all[start:end], NextCursor: next}, nil
}
func (m *memStore) Create(_ context.Context, tenantID string, b app.BatchRecord) error {
	m.writes++
	m.batches[key2(tenantID, b.BatchID)] = b
	return nil
}
func (m *memStore) Update(_ context.Context, tenantID string, b app.BatchRecord) error {
	m.writes++
	m.batches[key2(tenantID, b.BatchID)] = b
	return nil
}
func (m *memStore) GetByIdempotencyKey(_ context.Context, tenantID, k string) (app.LedgerEventRecord, bool, error) {
	ev, ok := m.eventsByK[key2(tenantID, k)]
	return ev, ok, nil
}

func (m *memStore) GetLatest(_ context.Context, tenantID, batchID string) (app.LedgerEventRecord, bool, error) {
	list := m.events[key2(tenantID, batchID)]
	if len(list) == 0 {
		return app.LedgerEventRecord{}, false, nil
	}
	return list[len(list)-1], true, nil
}

func (m *memStore) ListByBatch(_ context.Context, tenantID, batchID string, fromSeq, upToSeq int64) ([]app.LedgerEventRecord, error) {
	var out []app.LedgerEventRecord
	for _, ev := range m.events[key2(tenantID, batchID)] {
		if (fromSeq == 0 || ev.Event.SequenceNum >= fromSeq) && (upToSeq == 0 || ev.Event.SequenceNum <= upToSeq) {
			out = append(out, ev)
		}
	}
	return out, nil
}

func (m *memStore) Append(_ context.Context, tenantID string, rec app.LedgerEventRecord) error {
	m.writes++
	bk := key2(tenantID, rec.Event.BatchID)
	m.events[bk] = append(m.events[bk], rec)
	m.eventsByK[key2(tenantID, rec.Event.IdempotencyKey)] = rec
	return nil
}

type approvalRepoAdapter struct{ s *memStore }

func (a approvalRepoAdapter) Get(_ context.Context, tenantID, id string) (app.ApprovalRecord, error) {
	rec, ok := a.s.approvals[key2(tenantID, id)]
	if !ok {
		return app.ApprovalRecord{}, domain.NewTenantNotFound()
	}
	return rec, nil
}
func (a approvalRepoAdapter) GetForUpdate(ctx context.Context, t, id string) (app.ApprovalRecord, error) {
	return a.Get(ctx, t, id)
}
func (a approvalRepoAdapter) GetByIdempotencyKey(_ context.Context, tenantID, k string) (app.ApprovalRecord, bool, error) {
	rec, ok := a.s.apprByK[key2(tenantID, k)]
	return rec, ok, nil
}
func (a approvalRepoAdapter) Create(_ context.Context, tenantID string, rec app.ApprovalRecord) error {
	a.s.writes++
	a.s.approvals[key2(tenantID, rec.ApprovalID)] = rec
	a.s.apprByK[key2(tenantID, rec.IdempotencyKey)] = rec
	return nil
}
func (a approvalRepoAdapter) Update(_ context.Context, tenantID string, rec app.ApprovalRecord) error {
	a.s.writes++
	a.s.approvals[key2(tenantID, rec.ApprovalID)] = rec
	a.s.apprByK[key2(tenantID, rec.IdempotencyKey)] = rec
	return nil
}

type periodRepoAdapter struct{ s *memStore }

func (p periodRepoAdapter) Get(_ context.Context, tenantID, periodKey string) (app.PeriodRecord, error) {
	rec, ok := p.s.periods[key2(tenantID, periodKey)]
	if !ok {
		return app.PeriodRecord{}, domain.NewTenantNotFound()
	}
	return rec, nil
}
func (p periodRepoAdapter) GetForUpdate(ctx context.Context, t, pk string) (app.PeriodRecord, error) {
	return p.Get(ctx, t, pk)
}
func (p periodRepoAdapter) Update(_ context.Context, tenantID string, rec app.PeriodRecord) error {
	p.s.writes++
	p.s.periods[key2(tenantID, rec.PeriodKey)] = rec
	return nil
}

type ruleRepoAdapter struct{ s *memStore }

func (r ruleRepoAdapter) Get(_ context.Context, tenantID, id string) (app.RuleRecord, error) {
	rec, ok := r.s.rules[key2(tenantID, id)]
	if !ok {
		return app.RuleRecord{}, domain.NewTenantNotFound()
	}
	return rec, nil
}

type auditAdapter struct{ s *memStore }

func (a auditAdapter) Append(_ context.Context, _ string, entry app.AuditEntry) error {
	a.s.audits = append(a.s.audits, entry)
	return nil
}

type testEnv struct {
	svc   *app.Service
	store *memStore
	flags *fakeFlags
}

func newTestEnv(t *testing.T, makerChecker, shadowReplay bool) *testEnv {
	t.Helper()
	store := newMemStore()
	flags := &fakeFlags{makerChecker: makerChecker, shadowReplay: shadowReplay}
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	svc, err := app.NewService(app.Deps{
		UoW: store, Batches: store, Events: store,
		Approvals: approvalRepoAdapter{store}, Periods: periodRepoAdapter{store},
		Rules: ruleRepoAdapter{store}, Audit: auditAdapter{store},
		Clock: fixedClock{now}, IDs: &seqIDGen{}, Flags: flags,
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	store.periods[key2("tenant_a", "2026-12")] = app.PeriodRecord{
		TenantID: "tenant_a", PeriodKey: "2026-12", LockState: domain.PeriodOpen, Version: 1, UpdatedAt: now,
	}
	store.rules[key2("tenant_a", "rule_v1")] = app.RuleRecord{
		TenantID: "tenant_a", IsActive: true, CreatedAt: now,
		Config: domain.RuleConfig{
			RuleVersionID: "rule_v1", PSPSource: "stripe", Currency: "USD",
			ToleranceMicros: 100_000, ApprovalThresholdMicros: 500_000,
			CutoffTimeLocal: "23:59", CutoffTimezone: "UTC", ClearingSchedule: "T+1",
		},
	}
	return &testEnv{svc: svc, store: store, flags: flags}
}
