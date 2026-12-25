package http

import (
	"encoding/json"
	"net/http"
	"strings"

	"settlestate-core/internal/app"
	"settlestate-core/internal/domain"
)

const (
	defaultVerifyPermutations = 8
	maxVerifyPermutations     = 100
)

type batchesHandler struct {
	svc     *app.Service
	batches BatchLister
}

type batchDTO struct {
	BatchID   string `json:"batch_id"`
	TenantID  string `json:"tenant_id"`
	PSPSource string `json:"psp_source"`
	PeriodKey string `json:"period_key"`
	Currency  string `json:"currency"`
	State     string `json:"state"`
	deltasDTO
	NetMicros         string `json:"net_micros"`
	ExpectedNetMicros string `json:"expected_net_micros"`
	VarianceMicros    string `json:"variance_micros"`
	RootCauseTag      string `json:"root_cause_tag"`
	RuleVersionID     string `json:"rule_version_id"`
	LastSequenceNum   int64  `json:"last_sequence_num"`
	ChecksumSHA256    string `json:"checksum_sha256"`
	IsSynthetic       bool   `json:"is_synthetic"`
	Version           int64  `json:"version"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

type ledgerEventDTO struct {
	EventID        string  `json:"event_id"`
	TenantID       string  `json:"tenant_id"`
	BatchID        string  `json:"batch_id"`
	SequenceNum    int64   `json:"sequence_num"`
	IdempotencyKey string  `json:"idempotency_key"`
	EventType      string  `json:"event_type"`
	FromState      *string `json:"from_state"`
	ToState        string  `json:"to_state"`
	ReasonCode     string  `json:"reason_code"`
	deltasDTO
	NetMicros          string  `json:"net_micros"`
	VarianceMicros     string  `json:"variance_micros"`
	RuleVersionID      string  `json:"rule_version_id"`
	ActorID            string  `json:"actor_id"`
	ActorRole          string  `json:"actor_role"`
	CorrelationID      string  `json:"correlation_id"`
	PrevChecksumSHA256 *string `json:"prev_checksum_sha256"`
	ChecksumSHA256     string  `json:"checksum_sha256"`
	RecordedAt         string  `json:"recorded_at"`
}

type replayStepDTO struct {
	SequenceNum     int64          `json:"sequence_num"`
	Event           ledgerEventDTO `json:"event"`
	StateBefore     deltasDTO      `json:"state_before"`
	StateAfter      deltasDTO      `json:"state_after"`
	NetMicros       string         `json:"net_micros"`
	VarianceMicros  string         `json:"variance_micros"`
	ChecksumMatches bool           `json:"checksum_matches"`
}

type replayVerificationDTO struct {
	BatchID             string `json:"batch_id"`
	PermutationsChecked int    `json:"permutations_checked"`
	VarianceDeltaMicros string `json:"variance_delta_micros"`
	ChecksumVerified    bool   `json:"checksum_verified"`
	FinalChecksumSHA256 string `json:"final_checksum_sha256"`
}

type replayResponseDTO struct {
	BatchID             string                 `json:"batch_id"`
	RuleVersionID       string                 `json:"rule_version_id"`
	Steps               []replayStepDTO        `json:"steps"`
	ChecksumVerified    bool                   `json:"checksum_verified"`
	VarianceDeltaMicros string                 `json:"variance_delta_micros"`
	PermutationResult   *replayVerificationDTO `json:"permutation_result,omitempty"`
}

type batchListResp struct {
	Items      []batchDTO `json:"items"`
	Total      int64      `json:"total"`
	NextCursor *string    `json:"next_cursor"`
}

type eventListResp struct {
	Items []ledgerEventDTO `json:"items"`
}

type transitionResp struct {
	Outcome       string          `json:"outcome"`
	Batch         *batchDTO       `json:"batch,omitempty"`
	Event         *ledgerEventDTO `json:"event,omitempty"`
	Approval      *approvalDTO    `json:"approval,omitempty"`
	CorrelationID string          `json:"correlation_id"`
}

func (h *batchesHandler) listBatches(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if h.batches == nil {
		WriteError(w, r, domain.ErrInternal)
		return
	}
	limit, err := parseLimitQuery(r)
	state := domain.BatchState(strings.TrimSpace(r.URL.Query().Get("state")))
	if err == nil && state != "" && !state.IsValid() {
		err = domain.NewValidationError("invalid state filter")
	}
	if err != nil {
		WriteError(w, r, err)
		return
	}
	page, err := h.batches.List(r.Context(), actor.TenantID, app.BatchFilter{PeriodKey: strings.TrimSpace(r.URL.Query().Get("period_key")), Cursor: strings.TrimSpace(r.URL.Query().Get("cursor")), State: state, Limit: limit})
	items := make([]batchDTO, len(page.Items))
	for i, b := range page.Items {
		items[i] = toBatchDTO(b)
	}
	respond(w, r, http.StatusOK, batchListResp{items, int64(len(items)), nullableStr(page.NextCursor)}, err)
}

func (h *batchesHandler) ingestBatch(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	cmd, err := decodeIngestCmd(w, r)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	res, err := h.svc.IngestBatch(r.Context(), actor, cmd)
	status := http.StatusCreated
	if res.IdempotentReplay {
		status = http.StatusOK
	}
	respond(w, r, status, toBatchDTO(res.Batch), err)
}

func decodeIngestCmd(w http.ResponseWriter, r *http.Request) (app.IngestBatchCommand, error) {
	var req struct {
		IdempotencyKey    string          `json:"idempotency_key"`
		BatchID           string          `json:"batch_id"`
		PSPSource         string          `json:"psp_source"`
		PeriodKey         string          `json:"period_key"`
		Currency          string          `json:"currency"`
		RuleVersionID     string          `json:"rule_version_id"`
		ExpectedNetMicros json.RawMessage `json:"expected_net_micros"`
		Deltas            wireDeltas      `json:"deltas"`
	}
	if err := decodeStrictJSON(w, r, &req); err != nil {
		return app.IngestBatchCommand{}, err
	}
	expNet, err := parseMicrosJSON(req.ExpectedNetMicros, "expected_net_micros")
	if err != nil {
		return app.IngestBatchCommand{}, err
	}
	deltas, err := req.Deltas.toDomain()
	if err != nil {
		return app.IngestBatchCommand{}, err
	}
	cur, err := domain.ParseCurrency(req.Currency)
	if err != nil {
		return app.IngestBatchCommand{}, err
	}
	return app.IngestBatchCommand{IdempotencyKey: req.IdempotencyKey, BatchID: req.BatchID, PSPSource: req.PSPSource, PeriodKey: req.PeriodKey, RuleVersionID: req.RuleVersionID, Currency: cur, ExpectedNetMicros: expNet, Deltas: deltas}, nil
}

func (h *batchesHandler) getBatch(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	b, err := h.svc.GetBatch(r.Context(), actor, r.PathValue("batch_id"))
	respond(w, r, http.StatusOK, toBatchDTO(b), err)
}

func (h *batchesHandler) transitionBatch(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var req struct {
		IdempotencyKey  string     `json:"idempotency_key"`
		TargetState     string     `json:"target_state"`
		ReasonCode      string     `json:"reason_code"`
		RootCauseTag    string     `json:"root_cause_tag"`
		ExpectedVersion int64      `json:"expected_version"`
		Deltas          wireDeltas `json:"deltas"`
	}
	if err := decodeStrictJSON(w, r, &req); err != nil {
		WriteError(w, r, err)
		return
	}
	deltas, err := req.Deltas.toDomain()
	if err != nil {
		WriteError(w, r, err)
		return
	}
	out, err := h.svc.TransitionBatch(r.Context(), actor, app.TransitionCommand{BatchID: r.PathValue("batch_id"), IdempotencyKey: req.IdempotencyKey, ReasonCode: req.ReasonCode, TargetState: domain.BatchState(req.TargetState), RootCauseTag: domain.RootCauseTag(req.RootCauseTag), ExpectedVersion: req.ExpectedVersion, Deltas: deltas})
	if err != nil {
		WriteError(w, r, err)
		return
	}
	status, resp := buildTransitionResp(actor.CorrelationID, out)
	WriteJSON(w, status, actor.CorrelationID, resp)
}

func buildTransitionResp(corrID string, out app.TransitionOutput) (int, transitionResp) {
	resp, status := transitionResp{Outcome: string(out.Outcome), CorrelationID: corrID}, http.StatusOK
	if out.Batch != nil {
		d := toBatchDTO(*out.Batch)
		resp.Batch = &d
	}
	if out.Event != nil {
		d := toLedgerEventDTO(*out.Event)
		resp.Event = &d
	}
	if out.Approval != nil {
		d := toApprovalDTO(*out.Approval)
		resp.Approval = &d
	}
	if out.Outcome == app.OutcomePendingApproval {
		status = http.StatusAccepted
	}
	return status, resp
}

func (h *batchesHandler) listBatchEvents(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	fromSeq, err := parseOptionalPositiveInt64(r, "from_sequence")
	limit, lErr := parseLimitQuery(r)
	if err == nil {
		err = lErr
	}
	if err != nil {
		WriteError(w, r, err)
		return
	}
	recs, err := h.svc.ListBatchEvents(r.Context(), actor, r.PathValue("batch_id"), fromSeq, 0)
	if len(recs) > limit {
		recs = recs[:limit]
	}
	items := make([]ledgerEventDTO, len(recs))
	for i, rec := range recs {
		items[i] = toLedgerEventDTO(rec)
	}
	respond(w, r, http.StatusOK, eventListResp{items}, err)
}

func (h *batchesHandler) getReplay(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	batchID := r.PathValue("batch_id")
	upTo, err := parseOptionalPositiveInt64(r, "up_to_sequence")
	verifyPerms, bErr := parseOptionalBoolQuery(r, "verify_permutations")
	if err == nil {
		err = bErr
	}
	if err != nil {
		WriteError(w, r, err)
		return
	}
	batch, err := h.svc.GetBatch(r.Context(), actor, batchID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	events, err := h.svc.ListBatchEvents(r.Context(), actor, batchID, 0, upTo)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	permCount := 0
	if verifyPerms {
		permCount = defaultVerifyPermutations
	}
	out, err := h.svc.VerifyReplay(r.Context(), actor, app.VerifyReplayCommand{BatchID: batchID, UpToSequence: upTo, PermutationCount: permCount})
	respond(w, r, http.StatusOK, toReplayResponseDTO(batch, events, out), err)
}

func (h *batchesHandler) verifyReplay(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var req struct {
		PermutationCount int `json:"permutation_count"`
	}
	if err := decodeStrictJSON(w, r, &req); err != nil {
		WriteError(w, r, err)
		return
	}
	if req.PermutationCount < 1 || req.PermutationCount > maxVerifyPermutations {
		WriteError(w, r, domain.NewValidationError("permutation_count must be between 1 and 100"))
		return
	}
	out, err := h.svc.VerifyReplay(r.Context(), actor, app.VerifyReplayCommand{BatchID: r.PathValue("batch_id"), PermutationCount: req.PermutationCount})
	respond(w, r, http.StatusOK, replayVerificationDTO{out.Result.BatchID, out.PermutationsChecked, out.VarianceDeltaMicros.String(), out.SnapshotChecksumVerified, out.Result.FinalChecksumSHA256}, err)
}

func toBatchDTO(b app.BatchRecord) batchDTO {
	return batchDTO{b.BatchID, b.TenantID, b.PSPSource, b.PeriodKey, string(b.Currency), string(b.State), toDeltasDTO(b.Totals), b.NetMicros.String(), b.ExpectedNetMicros.String(), b.VarianceMicros.String(), string(b.RootCauseTag), b.RuleVersionID, b.LastSequenceNum, b.ChecksumSHA256, b.IsSynthetic, b.Version, formatUTC(b.CreatedAt), formatUTC(b.UpdatedAt)}
}

func toLedgerEventDTO(rec app.LedgerEventRecord) ledgerEventDTO {
	e := rec.Event
	return ledgerEventDTO{e.EventID, e.TenantID, e.BatchID, e.SequenceNum, e.IdempotencyKey, e.EventType, nullableStr(string(e.FromState)), string(e.ToState), e.ReasonCode, toDeltasDTO(e.Deltas), e.NetMicros.String(), e.VarianceMicros.String(), e.RuleVersionID, e.ActorID, e.ActorRole, e.CorrelationID, nullableStr(e.PrevChecksumSHA256), e.ChecksumSHA256, formatUTC(rec.RecordedAt)}
}

func toReplayResponseDTO(batch app.BatchRecord, events []app.LedgerEventRecord, out app.VerifyReplayOutput) replayResponseDTO {
	steps := make([]replayStepDTO, len(out.Result.Steps))
	for i, s := range out.Result.Steps {
		var evDTO ledgerEventDTO
		if i < len(events) {
			evDTO = toLedgerEventDTO(events[i])
		}
		steps[i] = replayStepDTO{s.SequenceNum, evDTO, toDeltasDTO(s.StateBefore), toDeltasDTO(s.StateAfter), s.NetMicros.String(), s.VarianceMicros.String(), s.ChecksumMatches}
	}
	resp := replayResponseDTO{BatchID: batch.BatchID, RuleVersionID: batch.RuleVersionID, Steps: steps, ChecksumVerified: out.SnapshotChecksumVerified, VarianceDeltaMicros: out.VarianceDeltaMicros.String()}
	if out.PermutationsChecked > 0 {
		resp.PermutationResult = &replayVerificationDTO{batch.BatchID, out.PermutationsChecked, out.VarianceDeltaMicros.String(), out.SnapshotChecksumVerified, out.Result.FinalChecksumSHA256}
	}
	return resp
}
