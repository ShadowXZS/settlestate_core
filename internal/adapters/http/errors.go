// Package http implements SettleState Core's zero-trust HTTP/JSON transport adapter.
package http

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"settlestate-core/internal/domain"
)

const (
	maxRequestBodyBytes  int64 = 1 << 20
	defaultPageLimit           = 50
	maxPageLimit               = 100
	headerContentType          = "Content-Type"
	headerNoSniff              = "X-Content-Type-Options"
	headerCacheControl         = "Cache-Control"
	headerReferrerPolicy       = "Referrer-Policy"
	headerCorrelationID        = "X-Correlation-ID"
	jsonContentType            = "application/json; charset=utf-8"
	ndjsonContentType          = "application/x-ndjson; charset=utf-8"
	metricsContentType         = "text/plain; version=0.0.4; charset=utf-8"
)

// ErrorResponse matches the canonical error envelope in api/openapi.yaml.
type ErrorResponse struct {
	Code          string               `json:"code"`
	Message       string               `json:"message"`
	Retryable     bool                 `json:"retryable"`
	CorrelationID string               `json:"correlation_id"`
	Details       []domain.ErrorDetail `json:"details,omitempty"`
}

type deltasDTO struct {
	GrossMicros      string `json:"gross_micros"`
	FeeMicros        string `json:"fee_micros"`
	RefundMicros     string `json:"refund_micros"`
	ChargebackMicros string `json:"chargeback_micros"`
	ReserveMicros    string `json:"reserve_micros"`
	AdjustmentMicros string `json:"adjustment_micros"`
}

type wireDeltas struct {
	GrossMicros      json.RawMessage `json:"gross_micros"`
	FeeMicros        json.RawMessage `json:"fee_micros"`
	RefundMicros     json.RawMessage `json:"refund_micros"`
	ChargebackMicros json.RawMessage `json:"chargeback_micros"`
	ReserveMicros    json.RawMessage `json:"reserve_micros"`
	AdjustmentMicros json.RawMessage `json:"adjustment_micros"`
}

func toDeltasDTO(d domain.LedgerDeltas) deltasDTO {
	return deltasDTO{d.Gross.String(), d.Fee.String(), d.Refund.String(), d.Chargeback.String(), d.Reserve.String(), d.Adjustment.String()}
}

func (w wireDeltas) toDomain() (domain.LedgerDeltas, error) {
	var out domain.LedgerDeltas
	fields := []struct {
		name string
		raw  json.RawMessage
		dst  *domain.Micros
	}{
		{"deltas.gross_micros", w.GrossMicros, &out.Gross},
		{"deltas.fee_micros", w.FeeMicros, &out.Fee},
		{"deltas.refund_micros", w.RefundMicros, &out.Refund},
		{"deltas.chargeback_micros", w.ChargebackMicros, &out.Chargeback},
		{"deltas.reserve_micros", w.ReserveMicros, &out.Reserve},
		{"deltas.adjustment_micros", w.AdjustmentMicros, &out.Adjustment},
	}
	for _, f := range fields {
		v, err := parseMicrosJSON(f.raw, f.name)
		if err != nil {
			return domain.LedgerDeltas{}, err
		}
		*f.dst = v
	}
	return out, nil
}

// NewMakerCheckerDisabledError returns a typed 403 error when the flag is off.
func NewMakerCheckerDisabledError() *domain.DomainError {
	return &domain.DomainError{Code: domain.ErrCodeForbidden, Category: domain.CategoryFeatureDisabled, Message: "maker-checker approvals are disabled by feature flag"}
}

func setSecurityHeaders(w http.ResponseWriter, corrID, contentType string) {
	h := w.Header()
	h.Set(headerContentType, contentType)
	h.Set(headerNoSniff, "nosniff")
	h.Set(headerCacheControl, "no-store")
	h.Set(headerReferrerPolicy, "no-referrer")
	if corrID != "" {
		h.Set(headerCorrelationID, corrID)
	}
}

// WriteJSON serializes payload with strict security and cache headers.
func WriteJSON(w http.ResponseWriter, status int, corrID string, payload any) {
	setSecurityHeaders(w, corrID, jsonContentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// WriteError maps domain errors to safe, zero-PII HTTP JSON error envelopes.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	de, ok := domain.AsDomainError(err)
	if !ok || de == nil {
		de = domain.ErrInternal
	}
	corrID := CorrelationIDFromContext(r.Context())
	if corrID == "" {
		corrID = de.CorrelationID
	}
	WriteJSON(w, domain.StatusCodeFor(de.Code), corrID, ErrorResponse{string(de.Code), de.Message, de.Retryable, corrID, de.Details})
}

func respond(w http.ResponseWriter, r *http.Request, status int, payload any, err error) {
	if err != nil {
		WriteError(w, r, err)
		return
	}
	WriteJSON(w, status, CorrelationIDFromContext(r.Context()), payload)
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if ct := strings.TrimSpace(r.Header.Get(headerContentType)); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			return domain.NewValidationError("content-type must be application/json")
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return domain.NewValidationError("invalid JSON request payload")
	}
	var trailing struct{}
	if err := dec.Decode(&trailing); err != io.EOF {
		return domain.NewValidationError("request body must contain a single JSON object")
	}
	return nil
}

// parseMicrosJSON enforces canonical base-10 integer strings and rejects JSON numbers.
func parseMicrosJSON(raw json.RawMessage, field string) (domain.Micros, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' || trimmed[len(trimmed)-1] != '"' {
		return 0, domain.NewValidationError("monetary amount must be a canonical integer string",
			domain.ErrorDetail{Field: field, Reason: "must be a JSON string matching ^-?(0|[1-9][0-9]{0,18})$"})
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return 0, domain.NewValidationError("monetary amount must be a canonical integer string",
			domain.ErrorDetail{Field: field, Reason: "invalid string encoding"})
	}
	val, err := domain.ParseMicros(s)
	if err != nil {
		if de, ok := domain.AsDomainError(err); ok && de.Code == domain.ErrCodeValidation {
			return 0, de.WithDetails(domain.ErrorDetail{Field: field, Reason: "must match ^-?(0|[1-9][0-9]{0,18})$"})
		}
		return 0, err
	}
	return val, nil
}

func parseLimitQuery(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return defaultPageLimit, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || v > maxPageLimit {
		return 0, domain.NewValidationError("invalid limit query parameter", domain.ErrorDetail{Field: "limit", Reason: "must be integer 1..100"})
	}
	return v, nil
}

func parseOptionalPositiveInt64(r *http.Request, key string) (int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 1 {
		return 0, domain.NewValidationError("invalid query parameter", domain.ErrorDetail{Field: key, Reason: "must be a positive integer"})
	}
	return v, nil
}

func parseOptionalBoolQuery(r *http.Request, key string) (bool, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, domain.NewValidationError("invalid boolean query parameter", domain.ErrorDetail{Field: key, Reason: "must be true or false"})
	}
	return v, nil
}

func nullableStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullableTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return &s
}

func formatUTC(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
