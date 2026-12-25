// Package domain defines pure, clock-free settlement types and typed errors.
package domain

import (
	"errors"
	"fmt"
)

// ErrorCode identifies a canonical, wire-stable domain error condition.
type ErrorCode string

const (
	ErrCodeFSMInvalidTransition ErrorCode = "FSM_INVALID_TRANSITION"
	ErrCodePeriodLocked         ErrorCode = "PERIOD_LOCKED"
	ErrCodeSoDViolation         ErrorCode = "SOD_VIOLATION"
	ErrCodeIdempotencyConflict  ErrorCode = "IDEMPOTENCY_CONFLICT"
	ErrCodeOptimisticConflict   ErrorCode = "OPTIMISTIC_CONFLICT"
	ErrCodeTenantNotFound       ErrorCode = "TENANT_NOT_FOUND"
	ErrCodeOverflow             ErrorCode = "OVERFLOW_ERROR"
	ErrCodeValidation           ErrorCode = "VALIDATION_ERROR"
	ErrCodeUnauthorized         ErrorCode = "UNAUTHORIZED"
	ErrCodeForbidden            ErrorCode = "FORBIDDEN"
	ErrCodeShadowFlagDisabled   ErrorCode = "SHADOW_FLAG_DISABLED"
	ErrCodeSandboxDisabled      ErrorCode = "SANDBOX_DISABLED"
	ErrCodeChecksumMismatch     ErrorCode = "CHECKSUM_MISMATCH"
	ErrCodeSequenceGap          ErrorCode = "SEQUENCE_GAP"
	ErrCodeInternal             ErrorCode = "INTERNAL_ERROR"
)

// ErrorCategory classifies errors for transport adapters without HTTP imports.
type ErrorCategory string

const (
	CategoryValidation      ErrorCategory = "VALIDATION"
	CategoryUnauthorized    ErrorCategory = "UNAUTHORIZED"
	CategoryForbidden       ErrorCategory = "FORBIDDEN"
	CategoryNotFound        ErrorCategory = "NOT_FOUND"
	CategoryConflict        ErrorCategory = "CONFLICT"
	CategoryIntegrity       ErrorCategory = "INTEGRITY"
	CategoryFeatureDisabled ErrorCategory = "FEATURE_DISABLED"
	CategoryInternal        ErrorCategory = "INTERNAL"
)

const (
	statusBadRequest          = 400
	statusUnauthorized        = 401
	statusForbidden           = 403
	statusNotFound            = 404
	statusConflict            = 409
	statusUnprocessableEntity = 422
	statusInternalServerError = 500
)

// ErrorDetail carries a single field-level validation explanation.
type ErrorDetail struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// DomainError is a safe, structured error free of stack traces, SQL, or secrets.
type DomainError struct {
	Code          ErrorCode
	Category      ErrorCategory
	Message       string
	Retryable     bool
	CorrelationID string
	Details       []ErrorDetail
}

// Error implements the standard error interface.
func (e *DomainError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Is matches DomainError values by canonical ErrorCode.
func (e *DomainError) Is(target error) bool {
	t, ok := target.(*DomainError)
	if !ok || e == nil || t == nil {
		return false
	}
	return e.Code == t.Code
}

// HTTPStatus returns the canonical wire status code for transport adapters.
func (e *DomainError) HTTPStatus() int {
	if e == nil {
		return statusInternalServerError
	}
	return StatusCodeFor(e.Code)
}

// StatusCodeFor maps a canonical ErrorCode to its integer status code.
func StatusCodeFor(code ErrorCode) int {
	switch code {
	case ErrCodeValidation:
		return statusBadRequest
	case ErrCodeUnauthorized:
		return statusUnauthorized
	case ErrCodeForbidden, ErrCodeSoDViolation, ErrCodeShadowFlagDisabled, ErrCodeSandboxDisabled:
		return statusForbidden
	case ErrCodeTenantNotFound:
		return statusNotFound
	case ErrCodeFSMInvalidTransition, ErrCodePeriodLocked, ErrCodeIdempotencyConflict,
		ErrCodeOptimisticConflict, ErrCodeChecksumMismatch, ErrCodeSequenceGap:
		return statusConflict
	case ErrCodeOverflow:
		return statusUnprocessableEntity
	default:
		return statusInternalServerError
	}
}

// WithCorrelationID returns a shallow copy tagged with correlationID.
func (e *DomainError) WithCorrelationID(correlationID string) *DomainError {
	if e == nil {
		return nil
	}
	cp := *e
	cp.CorrelationID = correlationID
	return &cp
}

// WithDetails returns a shallow copy carrying a cloned slice of ErrorDetail.
func (e *DomainError) WithDetails(details ...ErrorDetail) *DomainError {
	if e == nil {
		return nil
	}
	cp := *e
	if len(details) > 0 {
		cp.Details = make([]ErrorDetail, len(details))
		copy(cp.Details, details)
	}
	return &cp
}

// Sentinel errors for errors.Is checks across domain and application boundaries.
var (
	ErrFSMInvalidTransition = &DomainError{Code: ErrCodeFSMInvalidTransition, Category: CategoryConflict, Message: "transition is not permitted by state matrix"}
	ErrPeriodLocked         = &DomainError{Code: ErrCodePeriodLocked, Category: CategoryConflict, Message: "accounting period is locked"}
	ErrSoDViolation         = &DomainError{Code: ErrCodeSoDViolation, Category: CategoryForbidden, Message: "maker and checker actors must be different"}
	ErrIdempotencyConflict  = &DomainError{Code: ErrCodeIdempotencyConflict, Category: CategoryConflict, Message: "idempotency key reused with different request payload"}
	ErrOptimisticConflict   = &DomainError{Code: ErrCodeOptimisticConflict, Category: CategoryConflict, Message: "record version conflict; refresh and retry", Retryable: true}
	ErrTenantNotFound       = &DomainError{Code: ErrCodeTenantNotFound, Category: CategoryNotFound, Message: "resource not found in active workspace"}
	ErrOverflow             = &DomainError{Code: ErrCodeOverflow, Category: CategoryValidation, Message: "micro-unit amount exceeds int64 range"}
	ErrValidation           = &DomainError{Code: ErrCodeValidation, Category: CategoryValidation, Message: "request failed domain validation"}
	ErrUnauthorized         = &DomainError{Code: ErrCodeUnauthorized, Category: CategoryUnauthorized, Message: "authentication credentials are missing or invalid"}
	ErrForbidden            = &DomainError{Code: ErrCodeForbidden, Category: CategoryForbidden, Message: "actor lacks permission for requested action"}
	ErrShadowFlagDisabled   = &DomainError{Code: ErrCodeShadowFlagDisabled, Category: CategoryFeatureDisabled, Message: "shadow replay is disabled by feature flag"}
	ErrSandboxDisabled      = &DomainError{Code: ErrCodeSandboxDisabled, Category: CategoryFeatureDisabled, Message: "sandbox mode is disabled in this environment"}
	ErrChecksumMismatch     = &DomainError{Code: ErrCodeChecksumMismatch, Category: CategoryIntegrity, Message: "replay integrity checksum mismatch"}
	ErrSequenceGap          = &DomainError{Code: ErrCodeSequenceGap, Category: CategoryIntegrity, Message: "ledger event sequence gap detected"}
	ErrInternal             = &DomainError{Code: ErrCodeInternal, Category: CategoryInternal, Message: "unexpected internal failure", Retryable: true}
)

// IsCode reports whether err wraps or equals a DomainError with code.
func IsCode(err error, code ErrorCode) bool {
	de, ok := AsDomainError(err)
	return ok && de.Code == code
}

// AsDomainError extracts the first *DomainError in err's unwrap chain.
func AsDomainError(err error) (*DomainError, bool) {
	var de *DomainError
	if errors.As(err, &de) {
		return de, true
	}
	return nil, false
}

// NewFSMInvalidTransition rejects an illegal state jump between two states.
func NewFSMInvalidTransition(fromState, toState string) *DomainError {
	return &DomainError{
		Code:     ErrCodeFSMInvalidTransition,
		Category: CategoryConflict,
		Message:  fmt.Sprintf("transition from %s to %s is not permitted by state matrix", fromState, toState),
	}
}

// NewPeriodLocked rejects a mutation targeting a locked accounting period.
func NewPeriodLocked(periodKey, lockState string) *DomainError {
	return &DomainError{
		Code:     ErrCodePeriodLocked,
		Category: CategoryConflict,
		Message:  fmt.Sprintf("accounting period %s is %s locked and rejects this mutation", periodKey, lockState),
	}
}

// NewSoDViolation rejects Maker-Checker self-approval or self-rejection.
func NewSoDViolation() *DomainError {
	return &DomainError{
		Code:     ErrCodeSoDViolation,
		Category: CategoryForbidden,
		Message:  "maker and checker actors must be different",
	}
}

// NewIdempotencyConflict rejects reuse of an idempotency key with altered inputs.
func NewIdempotencyConflict(idempotencyKey string) *DomainError {
	return &DomainError{
		Code:     ErrCodeIdempotencyConflict,
		Category: CategoryConflict,
		Message:  fmt.Sprintf("idempotency key %s was already used with different request details", idempotencyKey),
	}
}

// NewTenantNotFound returns a uniform 404 error for missing or cross-tenant IDs.
func NewTenantNotFound() *DomainError {
	return &DomainError{
		Code:     ErrCodeTenantNotFound,
		Category: CategoryNotFound,
		Message:  "resource not found in active workspace",
	}
}

// NewOverflowError rejects checked int64 micro-unit arithmetic overflow.
func NewOverflowError(op string) *DomainError {
	return &DomainError{
		Code:     ErrCodeOverflow,
		Category: CategoryValidation,
		Message:  fmt.Sprintf("micro-unit amount overflow during %s", op),
	}
}

// NewValidationError builds a 400 validation error with optional field details.
func NewValidationError(message string, details ...ErrorDetail) *DomainError {
	base := &DomainError{Code: ErrCodeValidation, Category: CategoryValidation, Message: message}
	return base.WithDetails(details...)
}

// NewChecksumMismatch signals deterministic replay integrity divergence.
func NewChecksumMismatch(sequenceNum int64) *DomainError {
	return &DomainError{
		Code:     ErrCodeChecksumMismatch,
		Category: CategoryIntegrity,
		Message:  fmt.Sprintf("replay integrity checksum mismatch at sequence %d", sequenceNum),
	}
}

// NewSequenceGap signals a missing or out-of-order ledger event sequence number.
func NewSequenceGap(expectedSeq, actualSeq int64) *DomainError {
	return &DomainError{
		Code:     ErrCodeSequenceGap,
		Category: CategoryIntegrity,
		Message:  fmt.Sprintf("expected sequence %d but found %d", expectedSeq, actualSeq),
	}
}
