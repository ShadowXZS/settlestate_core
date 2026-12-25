package http

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"settlestate-core/internal/app"
	"settlestate-core/internal/config"
	"settlestate-core/internal/domain"
)

// ReadinessChecker abstracts database connectivity and migration verification.
type ReadinessChecker interface {
	CheckReady(ctx context.Context) error
}

// ApprovalFilter specifies bounded tenant-scoped approval list filters.
type ApprovalFilter struct {
	Status           app.ApprovalStatus
	BatchID          string
	ExcludeMakerSelf bool
	ActorID          string
	Cursor           string
	Limit            int
}

// ApprovalPage holds one paginated slice of approval records.
type ApprovalPage struct {
	Items      []app.ApprovalRecord
	Total      int64
	NextCursor string
}

// RuleFilter specifies tenant-scoped immutable rule query filters.
type RuleFilter struct {
	PSPSource  string
	Currency   domain.Currency
	ActiveOnly bool
}

// AuditFilter specifies bounded tenant-scoped append-only audit query filters.
type AuditFilter struct {
	BatchID, PeriodKey, ActorID, Action, ReasonCode, Cursor string
	From, To                                                time.Time
	Limit                                                   int
}

// StoredAuditEntry represents an append-only audit row read back from storage.
type StoredAuditEntry struct {
	AuditID         int64
	Entry           app.AuditEntry
	PrevHashSHA256  string
	EntryHashSHA256 string
}

// AuditPage holds one bounded audit page plus hash-chain verification status.
type AuditPage struct {
	Items         []StoredAuditEntry
	ChainVerified bool
	NextCursor    string
}

// SandboxStatus captures synthetic tenant mode and reset timestamp.
type SandboxStatus struct {
	Enabled    bool
	ActiveMode string
	TenantID   string
	ResetAt    time.Time
}

// Optional read/governance store ports for routes not yet exposed on *app.Service.
type BatchLister interface {
	List(ctx context.Context, tenantID string, filter app.BatchFilter) (app.BatchPage, error)
}
type ApprovalLister interface {
	List(ctx context.Context, tenantID string, filter ApprovalFilter) (ApprovalPage, error)
}
type RuleStore interface {
	List(ctx context.Context, tenantID string, filter RuleFilter) ([]app.RuleRecord, error)
	Get(ctx context.Context, tenantID, ruleVersionID string) (app.RuleRecord, error)
	Create(ctx context.Context, tenantID string, rec app.RuleRecord) error
}
type PeriodLister interface {
	List(ctx context.Context, tenantID string, lockState domain.PeriodLockState) ([]app.PeriodRecord, error)
	Get(ctx context.Context, tenantID, periodKey string) (app.PeriodRecord, error)
}
type AuditReader interface {
	List(ctx context.Context, tenantID string, filter AuditFilter) (AuditPage, error)
}
type SandboxController interface {
	Status(ctx context.Context, tenantID string) (SandboxStatus, error)
	Reset(ctx context.Context, tenantID string) (SandboxStatus, error)
}

// Metrics tracks low-cardinality HTTP counters for /metrics exposition.
type Metrics struct {
	requestsTotal atomic.Int64
	errors4xx     atomic.Int64
	errors5xx     atomic.Int64
}

func (m *Metrics) record(status int) {
	m.requestsTotal.Add(1)
	if status >= 400 && status < 500 {
		m.errors4xx.Add(1)
	} else if status >= 500 {
		m.errors5xx.Add(1)
	}
}

func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w, CorrelationIDFromContext(r.Context()), metricsContentType)
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w,
		"# HELP settlestate_http_requests_total Total HTTP requests handled.\n# TYPE settlestate_http_requests_total counter\nsettlestate_http_requests_total %d\n# HELP settlestate_http_errors_4xx_total Total 4xx responses.\n# TYPE settlestate_http_errors_4xx_total counter\nsettlestate_http_errors_4xx_total %d\n# HELP settlestate_http_errors_5xx_total Total 5xx responses.\n# TYPE settlestate_http_errors_5xx_total counter\nsettlestate_http_errors_5xx_total %d\n",
		m.requestsTotal.Load(), m.errors4xx.Load(), m.errors5xx.Load(),
	)
}

// Deps holds all dependencies injected into NewRouter.
type Deps struct {
	Service        *app.Service
	Batches        BatchLister
	Approvals      ApprovalLister
	Rules          RuleStore
	Periods        PeriodLister
	Audit          AuditReader
	Sandbox        SandboxController
	Readiness      ReadinessChecker
	MetricsHandler http.Handler
	Auth           AuthConfig
	Flags          app.FeatureFlags
	Logger         *slog.Logger
}

// NewRouter builds the complete zero-trust HTTP handler matching api/openapi.yaml.
func NewRouter(deps Deps) (http.Handler, error) {
	if deps.Service == nil {
		return nil, domain.NewValidationError("application service is required")
	}
	if deps.Auth.Mode == config.AuthModeAPIKey && (deps.Auth.Pepper.Reveal() == "" || deps.Auth.Keys == nil) {
		return nil, domain.NewValidationError("api_key auth mode requires pepper and key store")
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	metrics := &Metrics{}
	mux := http.NewServeMux()
	registerOpsRoutes(mux, deps.Readiness, deps.MetricsHandler, metrics)
	bh := &batchesHandler{svc: deps.Service, batches: deps.Batches}
	gh := &governanceHandler{
		svc: deps.Service, approvals: deps.Approvals, rules: deps.Rules,
		periods: deps.Periods, audit: deps.Audit, sandbox: deps.Sandbox, flags: deps.Flags,
	}
	registerBatchRoutes(mux, bh, authMiddleware(deps.Auth))
	registerGovernanceRoutes(mux, gh, authMiddleware(deps.Auth), deps.Flags)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, domain.NewTenantNotFound())
	})
	return correlationIDMiddleware(loggingMiddleware(logger, metrics)(mux)), nil
}

func registerOpsRoutes(mux *http.ServeMux, ready ReadinessChecker, customMetrics http.Handler, metrics *Metrics) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, CorrelationIDFromContext(r.Context()), map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		corrID := CorrelationIDFromContext(r.Context())
		if ready == nil || ready.CheckReady(r.Context()) != nil {
			WriteJSON(w, http.StatusServiceUnavailable, corrID, ErrorResponse{
				Code: string(domain.ErrCodeInternal), Message: "service not ready", Retryable: true, CorrelationID: corrID,
			})
			return
		}
		WriteJSON(w, http.StatusOK, corrID, map[string]string{
			"status": "ready", "db": "connected", "migrations": "applied",
		})
	})
	if customMetrics != nil {
		mux.Handle("GET /metrics", customMetrics)
	} else {
		mux.Handle("GET /metrics", metrics)
	}
}

func chain(h http.HandlerFunc, mws ...func(http.Handler) http.Handler) http.Handler {
	var out http.Handler = h
	for i := len(mws) - 1; i >= 0; i-- {
		out = mws[i](out)
	}
	return out
}

func registerBatchRoutes(mux *http.ServeMux, h *batchesHandler, auth func(http.Handler) http.Handler) {
	all := requireRoles(app.RoleViewer, app.RoleReconciler, app.RoleApprover, app.RoleAdmin)
	mut := requireRoles(app.RoleReconciler, app.RoleAdmin)
	mux.Handle("GET /v1/batches", chain(h.listBatches, auth, all))
	mux.Handle("POST /v1/batches", chain(h.ingestBatch, auth, mut))
	mux.Handle("GET /v1/batches/{batch_id}", chain(h.getBatch, auth, all))
	mux.Handle("POST /v1/batches/{batch_id}/transitions", chain(h.transitionBatch, auth, mut))
	mux.Handle("GET /v1/batches/{batch_id}/events", chain(h.listBatchEvents, auth, all))
	mux.Handle("GET /v1/batches/{batch_id}/replay", chain(h.getReplay, auth, all))
	mux.Handle("POST /v1/batches/{batch_id}/replay/verify", chain(h.verifyReplay, auth, all))
}

func registerGovernanceRoutes(mux *http.ServeMux, h *governanceHandler, auth func(http.Handler) http.Handler, flags app.FeatureFlags) {
	all := requireRoles(app.RoleViewer, app.RoleReconciler, app.RoleApprover, app.RoleAdmin)
	approver := requireRoles(app.RoleApprover, app.RoleAdmin)
	admin := requireRoles(app.RoleAdmin)
	sim := requireRoles(app.RoleReconciler, app.RoleApprover, app.RoleAdmin)
	mc := requireMakerCheckerFlag(flags)

	mux.Handle("POST /v1/shadow-runs", chain(h.runShadowSimulation, auth, sim))
	mux.Handle("GET /v1/approvals", chain(h.listApprovals, auth, approver, mc))
	mux.Handle("GET /v1/approvals/{approval_id}", chain(h.getApproval, auth, approver, mc))
	mux.Handle("POST /v1/approvals/{approval_id}/decision", chain(h.decideApproval, auth, approver, mc))
	mux.Handle("GET /v1/rules", chain(h.listRules, auth, all))
	mux.Handle("POST /v1/rules", chain(h.createRule, auth, admin))
	mux.Handle("GET /v1/rules/{rule_version_id}", chain(h.getRule, auth, all))
	mux.Handle("GET /v1/periods", chain(h.listPeriods, auth, all))
	mux.Handle("GET /v1/periods/{period_key}", chain(h.getPeriod, auth, all))
	mux.Handle("PATCH /v1/periods/{period_key}/lock", chain(h.lockPeriod, auth, admin))
	mux.Handle("GET /v1/audit-logs", chain(h.listAuditLogs, auth, approver))
	mux.Handle("GET /v1/sandbox/status", chain(h.sandboxStatus, auth, all))
	mux.Handle("POST /v1/sandbox/reset", chain(h.sandboxReset, auth, admin))
}
