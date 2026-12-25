package domain_test

import (
	"errors"
	"fmt"
	"testing"

	"settlestate-core/internal/domain"
)

func TestStatusCodeFor_AllCanonicalErrorCodes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		code       domain.ErrorCode
		wantStatus int
	}{
		{domain.ErrCodeValidation, 400},
		{domain.ErrCodeUnauthorized, 401},
		{domain.ErrCodeForbidden, 403},
		{domain.ErrCodeSoDViolation, 403},
		{domain.ErrCodeShadowFlagDisabled, 403},
		{domain.ErrCodeSandboxDisabled, 403},
		{domain.ErrCodeTenantNotFound, 404},
		{domain.ErrCodeFSMInvalidTransition, 409},
		{domain.ErrCodePeriodLocked, 409},
		{domain.ErrCodeIdempotencyConflict, 409},
		{domain.ErrCodeOptimisticConflict, 409},
		{domain.ErrCodeChecksumMismatch, 409},
		{domain.ErrCodeSequenceGap, 409},
		{domain.ErrCodeOverflow, 422},
		{domain.ErrCodeInternal, 500},
		{domain.ErrorCode("UNKNOWN_CODE"), 500},
	}
	for _, tc := range cases {
		t.Run(string(tc.code), func(t *testing.T) {
			t.Parallel()
			if got := domain.StatusCodeFor(tc.code); got != tc.wantStatus {
				t.Fatalf("StatusCodeFor(%s) = %d, want %d", tc.code, got, tc.wantStatus)
			}
		})
	}
}

func TestDomainError_WrappingMatchingAndImmutability(t *testing.T) {
	t.Parallel()
	base := domain.NewValidationError("invalid payload", domain.ErrorDetail{Field: "gross_micros", Reason: "bad format"})
	tagged := base.WithCorrelationID("corr-123")
	if base.CorrelationID != "" || tagged.CorrelationID != "corr-123" {
		t.Fatalf("WithCorrelationID mutated base: base=%q tagged=%q", base.CorrelationID, tagged.CorrelationID)
	}
	details := []domain.ErrorDetail{{Field: "fee_micros", Reason: "must be integer string"}}
	cloned := base.WithDetails(details...)
	details[0].Reason = "mutated"
	if cloned.Details[0].Reason == "mutated" {
		t.Fatal("WithDetails did not clone input slice")
	}
	wrapped := fmt.Errorf("outer context: %w", domain.NewPeriodLocked("2026-11", "HARD"))
	if !domain.IsCode(wrapped, domain.ErrCodePeriodLocked) || !errors.Is(wrapped, domain.ErrPeriodLocked) {
		t.Fatalf("wrapped PeriodLocked failed errors.Is/IsCode match: %v", wrapped)
	}
}

func TestDomainError_NilReceiverSafety(t *testing.T) {
	t.Parallel()
	var nilErr *domain.DomainError
	if got := nilErr.Error(); got != "<nil>" {
		t.Fatalf("nil Error() = %q, want <nil>", got)
	}
	if got := nilErr.HTTPStatus(); got != 500 {
		t.Fatalf("nil HTTPStatus() = %d, want 500", got)
	}
	if nilErr.WithCorrelationID("c1") != nil || nilErr.WithDetails() != nil {
		t.Fatal("nil WithCorrelationID/WithDetails must return nil")
	}
	if nilErr.Is(domain.ErrValidation) {
		t.Fatal("nil DomainError must not match sentinel")
	}
}
