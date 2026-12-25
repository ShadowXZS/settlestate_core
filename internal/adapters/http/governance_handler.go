package http

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

type governanceHandler struct {
	svc       *app.Service
	approvals ApprovalLister
	rules     RuleStore
	periods   PeriodLister
	audit     AuditReader
	sandbox   SandboxController
	flags     app.FeatureFlags
}

type approvalDTO struct {
	ApprovalID     string `json:"approval_id"`
	TenantID       string `json:"tenant_id"`
	BatchID        string `json:"batch_id"`
	PeriodKey      string `json:"period_key"`
	RuleVersionID  string `json:"rule_version_id"`
	IdempotencyKey string `json:"idempotency_key"`
	FromState      string `json:"from_state"`
	ToState        string `json:"to_state"`
	ReasonCode     string `json:"reason_code"`
	deltasDTO
	ProposedAbsDeltaMicros  string  `json:"proposed_abs_delta_micros"`
	ApprovalThresholdMicros string  `json:"approval_threshold_micros"`
	MakerActorID            string  `json:"maker_actor_id"`
	CheckerActorID          *string `json:"checker_actor_id"`
	Status                  string  `json:"status"`
	DecisionReasonCode      *string `json:"decision_reason_code"`
	DecisionNote            *string `json:"decision_note"`
	CorrelationID           string  `json:"correlation_id"`
	Version                 int64   `json:"version"`
	CreatedAt               string  `json:"created_at"`
	DecidedAt               *string `json:"decided_at"`
	ExpiresAt               string  `json:"expires_at"`
}

type ruleConfigDTO struct {
	TenantID                string  `json:"tenant_id"`
	RuleVersionID           string  `json:"rule_version_id"`
	PSPSource               string  `json:"psp_source"`
	Currency                string  `json:"currency"`
	ToleranceMicros         string  `json:"tolerance_micros"`
	ApprovalThresholdMicros string  `json:"approval_threshold_micros"`
	CutoffTimeLocal         string  `json:"cutoff_time_local"`
	CutoffTimezone          string  `json:"cutoff_timezone"`
	ClearingSchedule        string  `json:"clearing_schedule"`
	EffectiveFrom           string  `json:"effective_from"`
	EffectiveTo             *string `json:"effective_to"`
	IsActive                bool    `json:"is_active"`
	CreatedByActorID        string  `json:"created_by_actor_id"`
	ChecksumSHA256          string  `json:"checksum_sha256"`
	CreatedAt               string  `json:"created_at"`
}

type periodDTO struct {
	TenantID            string  `json:"tenant_id"`
	PeriodKey           string  `json:"period_key"`
	LockState           string  `json:"lock_state"`
	SoftLockedAt        *string `json:"soft_locked_at"`
	SoftLockedByActorID *string `json:"soft_locked_by_actor_id"`
	HardLockedAt        *string `json:"hard_locked_at"`
	HardLockedByActorID *string `json:"hard_locked_by_actor_id"`
	ReasonCode          *string `json:"reason_code"`
	Version             int64   `json:"version"`
	UpdatedAt           string  `json:"updated_at"`
}

type auditEntryDTO struct {
	AuditID        int64   `json:"audit_id"`
	TenantID       string  `json:"tenant_id"`
	BatchID        *string `json:"batch_id"`
	PeriodKey      *string `json:"period_key"`
	ActorID        string  `json:"actor_id"`
	ActorRole      string  `json:"actor_role"`
	Action         string  `json:"action"`
	FromState      *string `json:"from_state"`
	ToState        *string `json:"to_state"`
	Outcome        string  `json:"outcome"`
	ErrorCode      *string `json:"error_code"`
	ReasonCode     *string `json:"reason_code"`
	CorrelationID  string  `json:"correlation_id"`
	IdempotencyKey *string `json:"idempotency_key"`
	PrevHashSHA256 *string `json:"prev_hash_sha256"`
	EntryHash      string  `json:"entry_hash_sha256"`
	RecordedAt     string  `json:"recorded_at"`
}

type shadowBatchDiffDTO struct {
	BatchID              string `json:"batch_id"`
	CurrentState         string `json:"current_state"`
	SimulatedState       string `json:"simulated_state"`
	VarianceMicros       string `json:"variance_micros"`
	WouldRequireApproval bool   `json:"would_require_approval"`
}

type shadowRunResp struct {
	BatchesEvaluated int64                `json:"batches_evaluated"`
	StateFlips       int64                `json:"state_flips"`
	LedgerWrites     int                  `json:"ledger_writes"`
	Diffs            []shadowBatchDiffDTO `json:"diffs"`
}

type sandboxStatusDTO struct {
	SandboxEnabled bool    `json:"sandbox_enabled"`
	ActiveMode     string  `json:"active_mode"`
	TenantID       string  `json:"tenant_id"`
	ResetAt        *string `json:"reset_at"`
}

type approvalListResp struct {
	Items      []approvalDTO `json:"items"`
	Total      int64         `json:"total"`
	NextCursor *string       `json:"next_cursor"`
}

type ruleListResp struct {
	Items []ruleConfigDTO `json:"items"`
}
type periodListResp struct {
	Items []periodDTO `json:"items"`
}
type auditListResp struct {
	Items         []auditEntryDTO `json:"items"`
	ChainVerified bool            `json:"chain_verified"`
	NextCursor    *string         `json:"next_cursor"`
}

func (h *governanceHandler) listApprovals(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.approvals == nil {
		WriteError(w, r, domain.ErrInternal)
		return
	}
	limit, err := parseLimitQuery(r)
	excl, bErr := parseOptionalBoolQuery(r, "exclude_maker_self")
	if err == nil {
		err = bErr
	}
	if err != nil {
		WriteError(w, r, err)
		return
	}
	page, err := h.approvals.List(r.Context(), actor.TenantID, ApprovalFilter{Status: app.ApprovalStatus(strings.TrimSpace(r.URL.Query().Get("status"))), BatchID: strings.TrimSpace(r.URL.Query().Get("batch_id")), ExcludeMakerSelf: excl, ActorID: actor.ActorID, Cursor: strings.TrimSpace(r.URL.Query().Get("cursor")), Limit: limit})
	items := make([]approvalDTO, len(page.Items))
	for i, a := range page.Items {
		items[i] = toApprovalDTO(a)
	}
	respond(w, r, http.StatusOK, approvalListResp{items, page.Total, nullableStr(page.NextCursor)}, err)
}

func (h *governanceHandler) getApproval(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	a, err := h.svc.GetApproval(r.Context(), actor, r.PathValue("approval_id"))
	respond(w, r, http.StatusOK, toApprovalDTO(a), err)
}

func (h *governanceHandler) decideApproval(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Decision        string `json:"decision"`
		ReasonCode      string `json:"reason_code"`
		Note            string `json:"note"`
		ExpectedVersion int64  `json:"expected_version"`
		IdempotencyKey  string `json:"idempotency_key"`
	}
	if err := decodeStrictJSON(w, r, &body); err != nil {
		WriteError(w, r, err)
		return
	}
	a, err := h.svc.DecideApproval(r.Context(), actor, app.ApprovalDecisionCommand{ApprovalID: r.PathValue("approval_id"), Decision: app.ApprovalDecision(body.Decision), ReasonCode: body.ReasonCode, Note: body.Note, ExpectedVersion: body.ExpectedVersion, IdempotencyKey: body.IdempotencyKey})
	respond(w, r, http.StatusOK, toApprovalDTO(a), err)
}

func (h *governanceHandler) listRules(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.rules == nil {
		WriteError(w, r, domain.ErrInternal)
		return
	}
	activeOnly, err := parseOptionalBoolQuery(r, "active_only")
	var cur domain.Currency
	if err == nil {
		if raw := strings.TrimSpace(r.URL.Query().Get("currency")); raw != "" {
			cur, err = domain.ParseCurrency(raw)
		}
	}
	if err != nil {
		WriteError(w, r, err)
		return
	}
	recs, err := h.rules.List(r.Context(), actor.TenantID, RuleFilter{PSPSource: strings.TrimSpace(r.URL.Query().Get("psp_source")), Currency: cur, ActiveOnly: activeOnly})
	items := make([]ruleConfigDTO, len(recs))
	for i, rec := range recs {
		items[i] = toRuleDTO(rec)
	}
	respond(w, r, http.StatusOK, ruleListResp{items}, err)
}

func (h *governanceHandler) createRule(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.rules == nil {
		WriteError(w, r, domain.ErrInternal)
		return
	}
	rec, err := decodeCreateRuleReq(w, r, actor)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	respond(w, r, http.StatusCreated, toRuleDTO(rec), h.rules.Create(r.Context(), actor.TenantID, rec))
}

func decodeCreateRuleReq(w http.ResponseWriter, r *http.Request, actor app.ActorContext) (app.RuleRecord, error) {
	var req struct {
		RuleVersionID           string          `json:"rule_version_id"`
		PSPSource               string          `json:"psp_source"`
		Currency                string          `json:"currency"`
		ToleranceMicros         json.RawMessage `json:"tolerance_micros"`
		ApprovalThresholdMicros json.RawMessage `json:"approval_threshold_micros"`
		CutoffTimeLocal         string          `json:"cutoff_time_local"`
		CutoffTimezone          string          `json:"cutoff_timezone"`
		ClearingSchedule        string          `json:"clearing_schedule"`
		EffectiveFrom           string          `json:"effective_from"`
		EffectiveTo             *string         `json:"effective_to"`
	}
	if err := decodeStrictJSON(w, r, &req); err != nil {
		return app.RuleRecord{}, err
	}
	tol, err := parseMicrosJSON(req.ToleranceMicros, "tolerance_micros")
	if err != nil {
		return app.RuleRecord{}, err
	}
	thr, err := parseMicrosJSON(req.ApprovalThresholdMicros, "approval_threshold_micros")
	if err != nil {
		return app.RuleRecord{}, err
	}
	cur, err := domain.ParseCurrency(req.Currency)
	if err != nil {
		return app.RuleRecord{}, err
	}
	parsed, err := time.Parse(time.RFC3339, req.EffectiveFrom)
	if err != nil {
		return app.RuleRecord{}, domain.NewValidationError("effective_from must be RFC3339")
	}
	cfg := domain.RuleConfig{RuleVersionID: req.RuleVersionID, PSPSource: req.PSPSource, Currency: cur, ToleranceMicros: tol, ApprovalThresholdMicros: thr, CutoffTimeLocal: req.CutoffTimeLocal, CutoffTimezone: req.CutoffTimezone, ClearingSchedule: req.ClearingSchedule}
	if err := cfg.Validate(); err != nil {
		return app.RuleRecord{}, err
	}
	sum := sha256.Sum256([]byte(actor.TenantID + "|" + cfg.RuleVersionID + "|" + tol.String() + "|" + thr.String()))
	return app.RuleRecord{TenantID: actor.TenantID, CreatedByActorID: actor.ActorID, ChecksumSHA256: hex.EncodeToString(sum[:]), Config: cfg, IsActive: true, CreatedAt: parsed.UTC()}, nil
}

func (h *governanceHandler) getRule(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.rules == nil {
		WriteError(w, r, domain.ErrInternal)
		return
	}
	rec, err := h.rules.Get(r.Context(), actor.TenantID, r.PathValue("rule_version_id"))
	if err != nil || rec.TenantID != actor.TenantID {
		err = domain.NewTenantNotFound()
	}
	respond(w, r, http.StatusOK, toRuleDTO(rec), err)
}

func (h *governanceHandler) runShadowSimulation(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.flags != nil && !h.flags.ShadowReplayEnabled() {
		WriteError(w, r, domain.ErrShadowFlagDisabled)
		return
	}
	var req struct {
		BaseRuleVersionID       string          `json:"base_rule_version_id"`
		PeriodKey               string          `json:"period_key"`
		ToleranceMicros         json.RawMessage `json:"tolerance_micros"`
		ApprovalThresholdMicros json.RawMessage `json:"approval_threshold_micros"`
		CutoffTimeLocal         string          `json:"cutoff_time_local"`
		CutoffTimezone          string          `json:"cutoff_timezone"`
		ClearingSchedule        string          `json:"clearing_schedule"`
	}
	if err := decodeStrictJSON(w, r, &req); err != nil {
		WriteError(w, r, err)
		return
	}
	tol, err := parseMicrosJSON(req.ToleranceMicros, "tolerance_micros")
	if err != nil {
		WriteError(w, r, err)
		return
	}
	thr, err := parseMicrosJSON(req.ApprovalThresholdMicros, "approval_threshold_micros")
	if err != nil {
		WriteError(w, r, err)
		return
	}
	res, err := h.svc.RunShadowSimulation(r.Context(), actor, app.ShadowRunCommand{BaseRuleVersionID: req.BaseRuleVersionID, PeriodKey: req.PeriodKey, CutoffTimeLocal: req.CutoffTimeLocal, CutoffTimezone: req.CutoffTimezone, ClearingSchedule: req.ClearingSchedule, ToleranceMicros: tol, ApprovalThresholdMicros: thr})
	diffs := make([]shadowBatchDiffDTO, len(res.Diffs))
	for i, d := range res.Diffs {
		diffs[i] = shadowBatchDiffDTO{d.BatchID, string(d.CurrentState), string(d.SimulatedState), d.VarianceMicros.String(), d.WouldRequireApproval}
	}
	respond(w, r, http.StatusOK, shadowRunResp{res.BatchesEvaluated, res.StateFlips, 0, diffs}, err)
}

func (h *governanceHandler) listPeriods(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.periods == nil {
		WriteError(w, r, domain.ErrInternal)
		return
	}
	recs, err := h.periods.List(r.Context(), actor.TenantID, domain.PeriodLockState(strings.TrimSpace(r.URL.Query().Get("lock_state"))))
	items := make([]periodDTO, len(recs))
	for i, p := range recs {
		items[i] = toPeriodDTO(p)
	}
	respond(w, r, http.StatusOK, periodListResp{items}, err)
}

func (h *governanceHandler) getPeriod(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.periods == nil {
		WriteError(w, r, domain.ErrInternal)
		return
	}
	rec, err := h.periods.Get(r.Context(), actor.TenantID, r.PathValue("period_key"))
	if err != nil || rec.TenantID != actor.TenantID {
		err = domain.NewTenantNotFound()
	}
	respond(w, r, http.StatusOK, toPeriodDTO(rec), err)
}

func (h *governanceHandler) lockPeriod(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var req struct {
		TargetLockState string `json:"target_lock_state"`
		ReasonCode      string `json:"reason_code"`
		ExpectedVersion int64  `json:"expected_version"`
	}
	if err := decodeStrictJSON(w, r, &req); err != nil {
		WriteError(w, r, err)
		return
	}
	rec, err := h.svc.LockPeriod(r.Context(), actor, app.LockPeriodCommand{PeriodKey: r.PathValue("period_key"), ReasonCode: req.ReasonCode, TargetLockState: domain.PeriodLockState(req.TargetLockState), ExpectedVersion: req.ExpectedVersion})
	respond(w, r, http.StatusOK, toPeriodDTO(rec), err)
}

func (h *governanceHandler) listAuditLogs(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.audit == nil {
		WriteError(w, r, domain.ErrInternal)
		return
	}
	filter, err := parseAuditFilter(r)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	page, err := h.audit.List(r.Context(), actor.TenantID, filter)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	items := make([]auditEntryDTO, len(page.Items))
	for i, row := range page.Items {
		items[i] = toAuditDTO(row)
	}
	if strings.EqualFold(r.URL.Query().Get("format"), "ndjson") {
		setSecurityHeaders(w, actor.CorrelationID, ndjsonContentType)
		w.WriteHeader(http.StatusOK)
		enc := json.NewEncoder(w)
		for _, item := range items {
			_ = enc.Encode(item)
		}
		return
	}
	WriteJSON(w, http.StatusOK, actor.CorrelationID, auditListResp{items, page.ChainVerified, nullableStr(page.NextCursor)})
}

func parseAuditFilter(r *http.Request) (AuditFilter, error) {
	q := r.URL.Query()
	limit, err := parseLimitQuery(r)
	if err != nil {
		return AuditFilter{}, err
	}
	f := AuditFilter{BatchID: strings.TrimSpace(q.Get("batch_id")), PeriodKey: strings.TrimSpace(q.Get("period_key")), ActorID: strings.TrimSpace(q.Get("actor_id")), Action: strings.TrimSpace(q.Get("action")), ReasonCode: strings.TrimSpace(q.Get("reason_code")), Cursor: strings.TrimSpace(q.Get("cursor")), Limit: limit}
	for _, pair := range []struct {
		key string
		dst *time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if raw := strings.TrimSpace(q.Get(pair.key)); raw != "" {
			t, pErr := time.Parse(time.RFC3339, raw)
			if pErr != nil {
				return AuditFilter{}, domain.NewValidationError(pair.key + " must be RFC3339")
			}
			*pair.dst = t.UTC()
		}
	}
	return f, nil
}

func (h *governanceHandler) sandboxStatus(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.sandbox == nil {
		WriteJSON(w, http.StatusOK, actor.CorrelationID, sandboxStatusDTO{false, "LIVE", actor.TenantID, nil})
		return
	}
	st, err := h.sandbox.Status(r.Context(), actor.TenantID)
	respond(w, r, http.StatusOK, sandboxStatusDTO{st.Enabled, st.ActiveMode, st.TenantID, nullableTime(st.ResetAt)}, err)
}

func (h *governanceHandler) sandboxReset(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.sandbox == nil {
		WriteError(w, r, domain.ErrSandboxDisabled)
		return
	}
	st, err := h.sandbox.Reset(r.Context(), actor.TenantID)
	respond(w, r, http.StatusOK, sandboxStatusDTO{st.Enabled, st.ActiveMode, st.TenantID, nullableTime(st.ResetAt)}, err)
}

func toApprovalDTO(a app.ApprovalRecord) approvalDTO {
	return approvalDTO{a.ApprovalID, a.TenantID, a.BatchID, a.PeriodKey, a.RuleVersionID, a.IdempotencyKey, string(a.FromState), string(a.ToState), a.ReasonCode, toDeltasDTO(a.Deltas), a.ProposedAbsDeltaMicros.String(), a.ApprovalThresholdMicros.String(), a.MakerActorID, nullableStr(a.CheckerActorID), string(a.Status), nullableStr(a.DecisionReasonCode), nullableStr(a.DecisionNote), a.CorrelationID, a.Version, formatUTC(a.CreatedAt), nullableTime(a.DecidedAt), formatUTC(a.ExpiresAt)}
}

func toRuleDTO(rec app.RuleRecord) ruleConfigDTO {
	c := rec.Config
	return ruleConfigDTO{rec.TenantID, c.RuleVersionID, c.PSPSource, string(c.Currency), c.ToleranceMicros.String(), c.ApprovalThresholdMicros.String(), c.CutoffTimeLocal, c.CutoffTimezone, c.ClearingSchedule, formatUTC(rec.CreatedAt), nil, rec.IsActive, rec.CreatedByActorID, rec.ChecksumSHA256, formatUTC(rec.CreatedAt)}
}

func toPeriodDTO(p app.PeriodRecord) periodDTO {
	return periodDTO{p.TenantID, p.PeriodKey, string(p.LockState), nullableTime(p.SoftLockedAt), nullableStr(p.SoftLockedByActorID), nullableTime(p.HardLockedAt), nullableStr(p.HardLockedByActorID), nullableStr(p.ReasonCode), p.Version, formatUTC(p.UpdatedAt)}
}

func toAuditDTO(row StoredAuditEntry) auditEntryDTO {
	e := row.Entry
	return auditEntryDTO{row.AuditID, e.TenantID, nullableStr(e.BatchID), nullableStr(e.PeriodKey), e.ActorID, e.ActorRole, e.Action, nullableStr(string(e.FromState)), nullableStr(string(e.ToState)), e.Outcome, nullableStr(string(e.ErrorCode)), nullableStr(e.ReasonCode), e.CorrelationID, nullableStr(e.IdempotencyKey), nullableStr(row.PrevHashSHA256), row.EntryHashSHA256, formatUTC(e.RecordedAt)}
}
