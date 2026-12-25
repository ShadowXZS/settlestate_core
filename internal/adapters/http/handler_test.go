package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	httpadapter "settlestate-core/internal/adapters/http"
	"settlestate-core/internal/app"
	"settlestate-core/internal/config"
	"settlestate-core/internal/domain"
)

const (
	testPepper  = config.Secret("test-pepper-secret-0123456789")
	tenantA     = "tenant_alpha"
	tenantB     = "tenant_beta"
	periodOpen  = "2026-12"
	periodSoft  = "2026-11"
	ruleV1      = "rule_v1"
	keyViewerA  = "sk_viewer_alpha_secret"
	keyReconA   = "sk_recon_alpha_secret"
	keyApprA    = "sk_approver_alpha_secret"
	keyAdminA   = "sk_admin_alpha_secret"
	keyAdminB   = "sk_admin_beta_secret"
	validDeltas = `{"gross_micros":"100000000","fee_micros":"-2000000","refund_micros":"0","chargeback_micros":"0","reserve_micros":"0","adjustment_micros":"0"}`
)

type fixedClock struct{ now time.Time }

func (c fixedClock) NowUTC() time.Time { return c.now }

type seqIDs struct {
	mu  sync.Mutex
	seq int
}

func (g *seqIDs) NewID(prefix string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seq++
	return fmt.Sprintf("%s_%d", prefix, g.seq)
}

type fakeFlags struct{ mc, shadow bool }

func (f *fakeFlags) MakerCheckerEnabled() bool { return f.mc }
func (f *fakeFlags) ShadowReplayEnabled() bool { return f.shadow }

type fakeReady struct{ err error }

func (r fakeReady) CheckReady(context.Context) error { return r.err }

type memKeyStore struct {
	entries map[string]httpadapter.APIKeyPrincipal
}

func (s memKeyStore) LookupByHash(_ context.Context, hash string) (httpadapter.APIKeyPrincipal, bool, error) {
	for stored, p := range s.entries {
		if httpadapter.ConstantTimeHashEqual(stored, hash) {
			return p, true, nil
		}
	}
	return httpadapter.APIKeyPrincipal{}, false, nil
}

type memStore struct {
	mu        sync.Mutex
	batches   map[string]app.BatchRecord
	events    map[string][]app.LedgerEventRecord
	eventsByK map[string]app.LedgerEventRecord
	approvals map[string]app.ApprovalRecord
	apprByK   map[string]app.ApprovalRecord
	periods   map[string]app.PeriodRecord
	rules     map[string]app.RuleRecord
	audits    []httpadapter.StoredAuditEntry
}

func k2(a, b string) string { return a + "\x00" + b }

func newMemStore() *memStore {
	return &memStore{
		batches: make(map[string]app.BatchRecord), events: make(map[string][]app.LedgerEventRecord),
		eventsByK: make(map[string]app.LedgerEventRecord), approvals: make(map[string]app.ApprovalRecord),
		apprByK: make(map[string]app.ApprovalRecord), periods: make(map[string]app.PeriodRecord),
		rules: make(map[string]app.RuleRecord),
	}
}

func (m *memStore) WithinTx(ctx context.Context, tenantID string, fn func(context.Context, app.TxRepos) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tenantID == "" {
		return domain.ErrUnauthorized
	}
	return fn(ctx, app.TxRepos{Batches: m, Events: m, Approvals: apprAdapter{m}, Periods: periodAdapter{m}, Rules: ruleAdapter{m}, Audit: auditAdapter{m}})
}

func (m *memStore) Get(_ context.Context, t, id string) (app.BatchRecord, error) {
	b, ok := m.batches[k2(t, id)]
	if !ok {
		return app.BatchRecord{}, domain.NewTenantNotFound()
	}
	return b, nil
}
func (m *memStore) GetForUpdate(ctx context.Context, t, id string) (app.BatchRecord, error) {
	return m.Get(ctx, t, id)
}
func (m *memStore) List(_ context.Context, t string, f app.BatchFilter) (app.BatchPage, error) {
	var out []app.BatchRecord
	for _, b := range m.batches {
		if b.TenantID == t && (f.PeriodKey == "" || b.PeriodKey == f.PeriodKey) && (f.State == "" || b.State == f.State) {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BatchID < out[j].BatchID })
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return app.BatchPage{Items: out}, nil
}
func (m *memStore) Create(_ context.Context, t string, b app.BatchRecord) error {
	m.batches[k2(t, b.BatchID)] = b
	return nil
}
func (m *memStore) Update(_ context.Context, t string, b app.BatchRecord) error {
	m.batches[k2(t, b.BatchID)] = b
	return nil
}
func (m *memStore) GetByIdempotencyKey(_ context.Context, t, k string) (app.LedgerEventRecord, bool, error) {
	r, ok := m.eventsByK[k2(t, k)]
	return r, ok, nil
}
func (m *memStore) GetLatest(_ context.Context, t, id string) (app.LedgerEventRecord, bool, error) {
	l := m.events[k2(t, id)]
	if len(l) == 0 {
		return app.LedgerEventRecord{}, false, nil
	}
	return l[len(l)-1], true, nil
}
func (m *memStore) ListByBatch(_ context.Context, t, id string, from, upTo int64) ([]app.LedgerEventRecord, error) {
	var out []app.LedgerEventRecord
	for _, r := range m.events[k2(t, id)] {
		if (from == 0 || r.Event.SequenceNum >= from) && (upTo == 0 || r.Event.SequenceNum <= upTo) {
			out = append(out, r)
		}
	}
	return out, nil
}
func (m *memStore) Append(_ context.Context, t string, r app.LedgerEventRecord) error {
	m.events[k2(t, r.Event.BatchID)] = append(m.events[k2(t, r.Event.BatchID)], r)
	m.eventsByK[k2(t, r.Event.IdempotencyKey)] = r
	return nil
}

type apprAdapter struct{ m *memStore }

func (a apprAdapter) Get(_ context.Context, t, id string) (app.ApprovalRecord, error) {
	v, ok := a.m.approvals[k2(t, id)]
	if !ok {
		return app.ApprovalRecord{}, domain.NewTenantNotFound()
	}
	return v, nil
}
func (a apprAdapter) GetForUpdate(ctx context.Context, t, id string) (app.ApprovalRecord, error) {
	return a.Get(ctx, t, id)
}
func (a apprAdapter) GetByIdempotencyKey(_ context.Context, t, k string) (app.ApprovalRecord, bool, error) {
	v, ok := a.m.apprByK[k2(t, k)]
	return v, ok, nil
}
func (a apprAdapter) Create(_ context.Context, t string, r app.ApprovalRecord) error {
	a.m.approvals[k2(t, r.ApprovalID)] = r
	a.m.apprByK[k2(t, r.IdempotencyKey)] = r
	return nil
}
func (a apprAdapter) Update(_ context.Context, t string, r app.ApprovalRecord) error {
	a.m.approvals[k2(t, r.ApprovalID)] = r
	return nil
}
func (a apprAdapter) List(_ context.Context, t string, f httpadapter.ApprovalFilter) (httpadapter.ApprovalPage, error) {
	var out []app.ApprovalRecord
	for _, v := range a.m.approvals {
		if v.TenantID != t || (f.Status != "" && v.Status != f.Status) || (f.ExcludeMakerSelf && v.MakerActorID == f.ActorID) {
			continue
		}
		out = append(out, v)
	}
	return httpadapter.ApprovalPage{Items: out, Total: int64(len(out))}, nil
}

type periodAdapter struct{ m *memStore }

func (p periodAdapter) Get(_ context.Context, t, k string) (app.PeriodRecord, error) {
	v, ok := p.m.periods[k2(t, k)]
	if !ok {
		return app.PeriodRecord{}, domain.NewTenantNotFound()
	}
	return v, nil
}
func (p periodAdapter) GetForUpdate(ctx context.Context, t, k string) (app.PeriodRecord, error) {
	return p.Get(ctx, t, k)
}
func (p periodAdapter) Update(_ context.Context, t string, r app.PeriodRecord) error {
	p.m.periods[k2(t, r.PeriodKey)] = r
	return nil
}
func (p periodAdapter) List(_ context.Context, t string, ls domain.PeriodLockState) ([]app.PeriodRecord, error) {
	var out []app.PeriodRecord
	for _, v := range p.m.periods {
		if v.TenantID == t && (ls == "" || v.LockState == ls) {
			out = append(out, v)
		}
	}
	return out, nil
}

type ruleAdapter struct{ m *memStore }

func (r ruleAdapter) Get(_ context.Context, t, id string) (app.RuleRecord, error) {
	v, ok := r.m.rules[k2(t, id)]
	if !ok {
		return app.RuleRecord{}, domain.NewTenantNotFound()
	}
	return v, nil
}
func (r ruleAdapter) List(_ context.Context, t string, _ httpadapter.RuleFilter) ([]app.RuleRecord, error) {
	var out []app.RuleRecord
	for _, v := range r.m.rules {
		if v.TenantID == t {
			out = append(out, v)
		}
	}
	return out, nil
}
func (r ruleAdapter) Create(_ context.Context, t string, rec app.RuleRecord) error {
	r.m.rules[k2(t, rec.Config.RuleVersionID)] = rec
	return nil
}

type auditAdapter struct{ m *memStore }

func (a auditAdapter) Append(_ context.Context, _ string, e app.AuditEntry) error {
	a.m.audits = append(a.m.audits, httpadapter.StoredAuditEntry{AuditID: int64(len(a.m.audits) + 1), Entry: e, EntryHashSHA256: strings.Repeat("a", 64)})
	return nil
}
func (a auditAdapter) List(_ context.Context, t string, _ httpadapter.AuditFilter) (httpadapter.AuditPage, error) {
	var out []httpadapter.StoredAuditEntry
	for _, v := range a.m.audits {
		if v.Entry.TenantID == t {
			out = append(out, v)
		}
	}
	return httpadapter.AuditPage{Items: out, ChainVerified: true}, nil
}

type testEnv struct {
	handler http.Handler
	store   *memStore
	logs    *bytes.Buffer
	flags   *fakeFlags
}

func newTestEnv(t *testing.T, mcOn, shadowOn bool, readyErr error) *testEnv {
	t.Helper()
	store := newMemStore()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for _, tid := range []string{tenantA, tenantB} {
		store.periods[k2(tid, periodOpen)] = app.PeriodRecord{TenantID: tid, PeriodKey: periodOpen, LockState: domain.PeriodOpen, Version: 1, UpdatedAt: now}
		store.periods[k2(tid, periodSoft)] = app.PeriodRecord{TenantID: tid, PeriodKey: periodSoft, LockState: domain.PeriodSoft, Version: 1, UpdatedAt: now}
		store.rules[k2(tid, ruleV1)] = app.RuleRecord{
			TenantID: tid, CreatedByActorID: "seed", ChecksumSHA256: strings.Repeat("b", 64), IsActive: true, CreatedAt: now,
			Config: domain.RuleConfig{RuleVersionID: ruleV1, PSPSource: "stripe", Currency: "USD", ToleranceMicros: 500_000, ApprovalThresholdMicros: 5_000_000, CutoffTimeLocal: "23:59", CutoffTimezone: "UTC", ClearingSchedule: "T+1"},
		}
	}
	flags := &fakeFlags{mc: mcOn, shadow: shadowOn}
	svc, err := app.NewService(app.Deps{
		UoW: store, Batches: store, Events: store, Approvals: apprAdapter{store}, Periods: periodAdapter{store},
		Rules: ruleAdapter{store}, Audit: auditAdapter{store}, Clock: fixedClock{now}, IDs: &seqIDs{}, Flags: flags,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	keys := memKeyStore{entries: map[string]httpadapter.APIKeyPrincipal{
		httpadapter.HashAPIKey(keyViewerA, testPepper): {TenantID: tenantA, ActorID: "viewer_a", Role: app.RoleViewer},
		httpadapter.HashAPIKey(keyReconA, testPepper):  {TenantID: tenantA, ActorID: "recon_a", Role: app.RoleReconciler},
		httpadapter.HashAPIKey(keyApprA, testPepper):   {TenantID: tenantA, ActorID: "appr_a", Role: app.RoleApprover},
		httpadapter.HashAPIKey(keyAdminA, testPepper):  {TenantID: tenantA, ActorID: "admin_a", Role: app.RoleAdmin},
		httpadapter.HashAPIKey(keyAdminB, testPepper):  {TenantID: tenantB, ActorID: "admin_b", Role: app.RoleAdmin},
	}}
	var logs bytes.Buffer
	h, err := httpadapter.NewRouter(httpadapter.Deps{
		Service: svc, Batches: store, Approvals: apprAdapter{store}, Rules: ruleAdapter{store}, Periods: periodAdapter{store},
		Audit: auditAdapter{store}, Readiness: fakeReady{readyErr},
		Auth:  httpadapter.AuthConfig{Mode: config.AuthModeAPIKey, Pepper: testPepper, Keys: keys},
		Flags: flags, Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return &testEnv{handler: h, store: store, logs: &logs, flags: flags}
}

func (e *testEnv) do(method, path, apiKey, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("X-API-Key", apiKey)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func decodeErr(t *testing.T, rec *httptest.ResponseRecorder) httpadapter.ErrorResponse {
	t.Helper()
	var env httpadapter.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v (%s)", err, rec.Body.String())
	}
	if env.CorrelationID == "" {
		t.Fatalf("missing correlation_id in error envelope")
	}
	return env
}

func ingestPayload(batchID, periodKey, expectedNet string) string {
	return fmt.Sprintf(`{"idempotency_key":"idem_%s","batch_id":"%s","psp_source":"stripe","period_key":"%s","currency":"USD","rule_version_id":"%s","expected_net_micros":%s,"deltas":%s}`, batchID, batchID, periodKey, ruleV1, expectedNet, validDeltas)
}

func TestOpsAndAuthZeroSecretLeak(t *testing.T) {
	env := newTestEnv(t, true, false, nil)
	if rec := env.do("GET", "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("healthz got %d", rec.Code)
	}
	if rec := env.do("GET", "/readyz", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("readyz got %d", rec.Code)
	}
	if rec := env.do("GET", "/metrics", "", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "settlestate_http_requests_total") {
		t.Fatalf("metrics unexpected: %d %s", rec.Code, rec.Body.String())
	}
	envDown := newTestEnv(t, true, false, errors.New("db down"))
	if rec := envDown.do("GET", "/readyz", "", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz down got %d", rec.Code)
	}
	for _, badKey := range []string{"", "sk_invalid_secret_999"} {
		rec := env.do("GET", "/v1/batches", badKey, "")
		if rec.Code != http.StatusUnauthorized || decodeErr(t, rec).Code != string(domain.ErrCodeUnauthorized) {
			t.Fatalf("bad key %q got %d %s", badKey, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), testPepper.Reveal()) || (badKey != "" && strings.Contains(rec.Body.String(), badKey)) {
			t.Fatalf("secret leaked in response: %s", rec.Body.String())
		}
	}
	if strings.Contains(env.logs.String(), testPepper.Reveal()) || strings.Contains(env.logs.String(), "sk_invalid_secret_999") {
		t.Fatalf("secret leaked in logs: %s", env.logs.String())
	}
	req := httptest.NewRequest("GET", "/v1/batches", nil)
	req.Header.Set("X-API-Key", keyViewerA)
	req.Header.Set("X-Tenant-Id", tenantB)
	req.Header.Set("X-Role", "admin")
	req.Header.Set("X-Correlation-ID", "bad\r\ninjection")
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("X-Correlation-ID"), "req_") {
		t.Fatalf("spoofed header or unsafe correlation id mishandled: %d %q", rec.Code, rec.Header().Get("X-Correlation-ID"))
	}
}

func TestMicrosJSONValidationTable(t *testing.T) {
	env := newTestEnv(t, true, false, nil)
	cases := []struct {
		name string
		net  string
		want int
		code string
	}{
		{"float number", `12.5`, http.StatusBadRequest, string(domain.ErrCodeValidation)},
		{"integer number", `125000000`, http.StatusBadRequest, string(domain.ErrCodeValidation)},
		{"leading zero", `"0123"`, http.StatusBadRequest, string(domain.ErrCodeValidation)},
		{"negative zero", `"-0"`, http.StatusBadRequest, string(domain.ErrCodeValidation)},
		{"decimal string", `"12.50"`, http.StatusBadRequest, string(domain.ErrCodeValidation)},
		{"alpha string", `"abc"`, http.StatusBadRequest, string(domain.ErrCodeValidation)},
		{"20-digit invalid", `"99999999999999999999"`, http.StatusBadRequest, string(domain.ErrCodeValidation)},
		{"overflow int64", `"9223372036854775808"`, http.StatusUnprocessableEntity, string(domain.ErrCodeOverflow)},
		{"canonical string", `"98000000"`, http.StatusCreated, ""},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.do("POST", "/v1/batches", keyReconA, ingestPayload(fmt.Sprintf("b_%d", i), periodOpen, tc.net))
			if rec.Code != tc.want {
				t.Fatalf("got %d want %d body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.code != "" && decodeErr(t, rec).Code != tc.code {
				t.Fatalf("got code %s want %s", decodeErr(t, rec).Code, tc.code)
			}
			if tc.want == http.StatusCreated && !strings.Contains(rec.Body.String(), `"net_micros":"98000000"`) {
				t.Fatalf("net_micros not serialized as string: %s", rec.Body.String())
			}
		})
	}
}

func TestCrossTenantIsolationAndConflicts(t *testing.T) {
	env := newTestEnv(t, true, false, nil)
	if rec := env.do("POST", "/v1/batches", keyReconA, ingestPayload("b_iso", periodOpen, `"98000000"`)); rec.Code != http.StatusCreated {
		t.Fatalf("ingest failed: %d %s", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/v1/batches/b_iso", ""},
		{"GET", "/v1/batches/b_iso/events", ""},
		{"GET", "/v1/batches/b_iso/replay", ""},
		{"POST", "/v1/batches/b_iso/transitions", `{"idempotency_key":"xt_1","target_state":"MATCHED","reason_code":"OK","deltas":{"gross_micros":"0","fee_micros":"0","refund_micros":"0","chargeback_micros":"0","reserve_micros":"0","adjustment_micros":"0"}}`},
		{"GET", "/v1/rules/rule_nonexistent", ""},
		{"GET", "/v1/periods/2099-01", ""},
	} {
		rec := env.do(tc.method, tc.path, keyAdminB, tc.body)
		if rec.Code != http.StatusNotFound || decodeErr(t, rec).Code != string(domain.ErrCodeTenantNotFound) {
			t.Fatalf("%s %s cross-tenant expected 404 TENANT_NOT_FOUND, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	// Illegal FSM transition -> 409 FSM_INVALID_TRANSITION.
	badFSM := env.do("POST", "/v1/batches/b_iso/transitions", keyReconA, `{"idempotency_key":"fsm_1","target_state":"RESOLVED","reason_code":"JUMP","deltas":{"gross_micros":"0","fee_micros":"0","refund_micros":"0","chargeback_micros":"0","reserve_micros":"0","adjustment_micros":"0"}}`)
	if badFSM.Code != http.StatusConflict || decodeErr(t, badFSM).Code != string(domain.ErrCodeFSMInvalidTransition) {
		t.Fatalf("expected 409 FSM_INVALID_TRANSITION, got %d %s", badFSM.Code, badFSM.Body.String())
	}
	// Soft-locked period mutation -> 409 PERIOD_LOCKED.
	locked := env.do("POST", "/v1/batches", keyReconA, ingestPayload("b_lock", periodSoft, `"98000000"`))
	if locked.Code != http.StatusConflict || decodeErr(t, locked).Code != string(domain.ErrCodePeriodLocked) {
		t.Fatalf("expected 409 PERIOD_LOCKED, got %d %s", locked.Code, locked.Body.String())
	}
}

func TestRBACMakerCheckerAndFeatureFlags(t *testing.T) {
	env := newTestEnv(t, true, false, nil)
	rbacCases := []struct{ method, path, key, body string }{
		{"POST", "/v1/batches", keyViewerA, ingestPayload("b_r1", periodOpen, `"98000000"`)},
		{"POST", "/v1/batches", keyApprA, ingestPayload("b_r2", periodOpen, `"98000000"`)},
		{"GET", "/v1/approvals", keyViewerA, ""},
		{"GET", "/v1/approvals", keyReconA, ""},
		{"PATCH", "/v1/periods/2026-12/lock", keyReconA, `{"target_lock_state":"SOFT","reason_code":"CLOSE","expected_version":1}`},
		{"PATCH", "/v1/periods/2026-12/lock", keyApprA, `{"target_lock_state":"SOFT","reason_code":"CLOSE","expected_version":1}`},
		{"GET", "/v1/audit-logs", keyViewerA, ""},
		{"POST", "/v1/sandbox/reset", keyReconA, `{}`},
	}
	for _, tc := range rbacCases {
		rec := env.do(tc.method, tc.path, tc.key, tc.body)
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Code != string(domain.ErrCodeForbidden) {
			t.Fatalf("RBAC %s %s expected 403 FORBIDDEN, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	// Shadow flag off -> 403 SHADOW_FLAG_DISABLED.
	shOff := env.do("POST", "/v1/shadow-runs", keyReconA, `{"base_rule_version_id":"rule_v1","tolerance_micros":"100000","approval_threshold_micros":"5000000","cutoff_time_local":"23:59","cutoff_timezone":"UTC"}`)
	if shOff.Code != http.StatusForbidden || decodeErr(t, shOff).Code != string(domain.ErrCodeShadowFlagDisabled) {
		t.Fatalf("expected 403 SHADOW_FLAG_DISABLED, got %d %s", shOff.Code, shOff.Body.String())
	}
	// Maker-Checker flag off -> /v1/approvals returns typed 403 disabled error.
	envNoMC := newTestEnv(t, false, true, nil)
	mcOff := envNoMC.do("GET", "/v1/approvals", keyApprA, "")
	if mcOff.Code != http.StatusForbidden || !strings.Contains(decodeErr(t, mcOff).Message, "disabled by feature flag") {
		t.Fatalf("expected typed MC disabled error, got %d %s", mcOff.Code, mcOff.Body.String())
	}
	shOn := envNoMC.do("POST", "/v1/shadow-runs", keyReconA, `{"base_rule_version_id":"rule_v1","tolerance_micros":"100000","approval_threshold_micros":"5000000","cutoff_time_local":"23:59","cutoff_timezone":"UTC"}`)
	if shOn.Code != http.StatusOK || !strings.Contains(shOn.Body.String(), `"ledger_writes":0`) {
		t.Fatalf("expected shadow run 200 with 0 ledger writes, got %d %s", shOn.Code, shOn.Body.String())
	}
	// Audit NDJSON export for approver.
	auditRec := env.do("GET", "/v1/audit-logs?format=ndjson", keyApprA, "")
	if auditRec.Code != http.StatusOK || !strings.HasPrefix(auditRec.Header().Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("audit export unexpected: %d %q", auditRec.Code, auditRec.Header().Get("Content-Type"))
	}
	// Sandbox disabled when unconfigured.
	sbRec := env.do("POST", "/v1/sandbox/reset", keyAdminA, `{}`)
	if sbRec.Code != http.StatusForbidden || decodeErr(t, sbRec).Code != string(domain.ErrCodeSandboxDisabled) {
		t.Fatalf("expected 403 SANDBOX_DISABLED, got %d %s", sbRec.Code, sbRec.Body.String())
	}
}

func TestMakerCheckerSoDAndUnknownFields(t *testing.T) {
	env := newTestEnv(t, true, false, nil)
	if rec := env.do("POST", "/v1/batches", keyAdminA, ingestPayload("b_mc", periodOpen, `"98000000"`)); rec.Code != http.StatusCreated {
		t.Fatalf("ingest failed: %d %s", rec.Code, rec.Body.String())
	}
	// Unknown JSON field rejected with 400.
	unk := env.do("POST", "/v1/batches", keyAdminA, `{"batch_id":"x","unexpected":true}`)
	if unk.Code != http.StatusBadRequest || decodeErr(t, unk).Code != string(domain.ErrCodeValidation) {
		t.Fatalf("unknown field expected 400, got %d %s", unk.Code, unk.Body.String())
	}
	// Delta above threshold (5_000_000) queues 202 PENDING_APPROVAL.
	tr := env.do("POST", "/v1/batches/b_mc/transitions", keyAdminA, `{"idempotency_key":"mc_tr","target_state":"VARIANCE_HOLD","reason_code":"FEE_DISCREPANCY","deltas":{"gross_micros":"0","fee_micros":"-6000000","refund_micros":"0","chargeback_micros":"0","reserve_micros":"0","adjustment_micros":"0"}}`)
	if tr.Code != http.StatusAccepted {
		t.Fatalf("expected 202 PENDING_APPROVAL, got %d %s", tr.Code, tr.Body.String())
	}
	var trOut struct {
		Approval struct {
			ApprovalID string `json:"approval_id"`
		} `json:"approval"`
	}
	if err := json.Unmarshal(tr.Body.Bytes(), &trOut); err != nil || trOut.Approval.ApprovalID == "" {
		t.Fatalf("missing approval_id: %v %s", err, tr.Body.String())
	}
	// Self-approval by maker (admin_a) rejected with 403 SOD_VIOLATION.
	decBody := `{"decision":"APPROVE","reason_code":"EVIDENCE_VERIFIED","expected_version":1,"idempotency_key":"dec_1"}`
	sod := env.do("POST", "/v1/approvals/"+trOut.Approval.ApprovalID+"/decision", keyAdminA, decBody)
	if sod.Code != http.StatusForbidden || decodeErr(t, sod).Code != string(domain.ErrCodeSoDViolation) {
		t.Fatalf("expected 403 SOD_VIOLATION, got %d %s", sod.Code, sod.Body.String())
	}
	// Distinct approver (appr_a) succeeds.
	ok := env.do("POST", "/v1/approvals/"+trOut.Approval.ApprovalID+"/decision", keyApprA, `{"decision":"APPROVE","reason_code":"EVIDENCE_VERIFIED","expected_version":1,"idempotency_key":"dec_2"}`)
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"status":"APPROVED"`) {
		t.Fatalf("expected 200 APPROVED, got %d %s", ok.Code, ok.Body.String())
	}
	// Replay verify returns 200 with zero variance delta.
	rv := env.do("POST", "/v1/batches/b_mc/replay/verify", keyViewerA, `{"permutation_count":4}`)
	if rv.Code != http.StatusOK || !strings.Contains(rv.Body.String(), `"variance_delta_micros":"0"`) {
		t.Fatalf("expected replay verify 200, got %d %s", rv.Code, rv.Body.String())
	}
}
