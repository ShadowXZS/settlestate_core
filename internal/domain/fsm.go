package domain

import (
	"strings"
	"time"
)

// BatchState represents an explicit settlement batch lifecycle state.
type BatchState string

const (
	StateIngested     BatchState = "INGESTED"
	StateMatched      BatchState = "MATCHED"
	StateVarianceHold BatchState = "VARIANCE_HOLD"
	StateDisputed     BatchState = "DISPUTED"
	StateResolved     BatchState = "RESOLVED"
)

// PeriodLockState represents the monotonic lock state of an accounting period.
type PeriodLockState string

const (
	PeriodOpen PeriodLockState = "OPEN"
	PeriodSoft PeriodLockState = "SOFT"
	PeriodHard PeriodLockState = "HARD"
)

const (
	outcomeAllowed         = "ALLOWED"
	outcomePendingApproval = "PENDING_APPROVAL"
	actionStateTransition  = "STATE_TRANSITION"
)

// allowedTransitions defines the strict settlement batch FSM matrix.
var allowedTransitions = map[BatchState]map[BatchState]bool{
	StateIngested: {
		StateMatched:      true,
		StateVarianceHold: true,
	},
	StateVarianceHold: {
		StateDisputed: true,
		StateResolved: true,
	},
	StateDisputed: {
		StateResolved: true,
	},
}

// TransitionEvent carries the deterministic inputs for a single FSM step.
type TransitionEvent struct {
	EventID        string
	BatchID        string
	TenantID       string
	SequenceNum    int64
	IdempotencyKey string
	TargetState    BatchState
	ReasonCode     string
	RootCauseTag   RootCauseTag
	ActorID        string
	ActorRole      string
	CorrelationID  string
	Deltas         LedgerDeltas
	CurrentTotals  LedgerDeltas
	ExpectedNet    Micros
	EventTimeUTC   time.Time
}

// AuditRecord captures the pure, secret-free audit projection of an FSM step.
type AuditRecord struct {
	TenantID       string
	BatchID        string
	ActorID        string
	ActorRole      string
	Action         string
	FromState      BatchState
	ToState        BatchState
	Outcome        string
	ErrorCode      ErrorCode
	ReasonCode     string
	CorrelationID  string
	IdempotencyKey string
}

// TransitionResult is the deterministic output of Step.
type TransitionResult struct {
	FromState        BatchState
	NextState        BatchState
	Deltas           LedgerDeltas
	NextTotals       LedgerDeltas
	NetMicros        Micros
	VarianceMicros   Micros
	RootCauseTag     RootCauseTag
	ReasonCode       string
	RequiresApproval bool
	Audit            AuditRecord
}

// IsValid reports whether s is a canonical settlement batch state.
func (s BatchState) IsValid() bool {
	switch s {
	case StateIngested, StateMatched, StateVarianceHold, StateDisputed, StateResolved:
		return true
	default:
		return false
	}
}

// CanTransition reports whether the FSM matrix permits moving from -> to.
func CanTransition(from, to BatchState) bool {
	targets, ok := allowedTransitions[from]
	if !ok {
		return false
	}
	return targets[to]
}

// ValidateTransition enforces state validity and the explicit FSM matrix.
func ValidateTransition(from, to BatchState) error {
	if !from.IsValid() {
		return NewValidationError("invalid source batch state", ErrorDetail{Field: "from_state", Reason: "unknown state"})
	}
	if !to.IsValid() {
		return NewValidationError("invalid target batch state", ErrorDetail{Field: "target_state", Reason: "unknown state"})
	}
	if !CanTransition(from, to) {
		return NewFSMInvalidTransition(string(from), string(to))
	}
	return nil
}

// CanTransitionPeriodLock enforces monotonic OPEN -> SOFT -> HARD locks.
func CanTransitionPeriodLock(from, to PeriodLockState) bool {
	switch from {
	case PeriodOpen:
		return to == PeriodSoft || to == PeriodHard
	case PeriodSoft:
		return to == PeriodHard
	default:
		return false
	}
}

// Step evaluates a pure, clock-free FSM transition against rules.
func Step(currentState BatchState, event TransitionEvent, rules RuleConfig) (TransitionResult, error) {
	if err := validateStepInputs(currentState, event, rules); err != nil {
		return TransitionResult{}, err
	}
	nextTotals, net, variance, absDelta, err := computeStepAmounts(event)
	if err != nil {
		return TransitionResult{}, err
	}
	tag, reason, err := resolveAttribution(event, variance, rules)
	if err != nil {
		return TransitionResult{}, err
	}
	requiresApproval := rules.RequiresApproval(absDelta)
	outcome := outcomeAllowed
	if requiresApproval {
		outcome = outcomePendingApproval
	}
	return TransitionResult{
		FromState:        currentState,
		NextState:        event.TargetState,
		Deltas:           event.Deltas,
		NextTotals:       nextTotals,
		NetMicros:        net,
		VarianceMicros:   variance,
		RootCauseTag:     tag,
		ReasonCode:       reason,
		RequiresApproval: requiresApproval,
		Audit:            buildAuditRecord(currentState, event, reason, outcome),
	}, nil
}

func validateStepInputs(currentState BatchState, event TransitionEvent, rules RuleConfig) error {
	if err := ValidateTransition(currentState, event.TargetState); err != nil {
		return err
	}
	if strings.TrimSpace(event.IdempotencyKey) == "" {
		return NewValidationError("idempotency_key is required", ErrorDetail{Field: "idempotency_key", Reason: "must not be empty"})
	}
	if strings.TrimSpace(event.ReasonCode) == "" {
		return NewValidationError("reason_code is required", ErrorDetail{Field: "reason_code", Reason: "must not be empty"})
	}
	return rules.Validate()
}

func computeStepAmounts(event TransitionEvent) (LedgerDeltas, Micros, Micros, Micros, error) {
	nextTotals, err := event.CurrentTotals.AddChecked(event.Deltas)
	if err != nil {
		return LedgerDeltas{}, 0, 0, 0, err
	}
	net, err := nextTotals.NetMicros()
	if err != nil {
		return LedgerDeltas{}, 0, 0, 0, err
	}
	variance, err := VarianceMicros(net, event.ExpectedNet)
	if err != nil {
		return LedgerDeltas{}, 0, 0, 0, err
	}
	deltaNet, err := event.Deltas.NetMicros()
	if err != nil {
		return LedgerDeltas{}, 0, 0, 0, err
	}
	absDelta, err := AbsChecked(deltaNet)
	if err != nil {
		return LedgerDeltas{}, 0, 0, 0, err
	}
	return nextTotals, net, variance, absDelta, nil
}

func resolveAttribution(event TransitionEvent, variance Micros, rules RuleConfig) (RootCauseTag, string, error) {
	if event.RootCauseTag != "" {
		if !event.RootCauseTag.IsValid() {
			return "", "", NewValidationError("invalid root_cause_tag", ErrorDetail{Field: "root_cause_tag", Reason: "unknown root cause tag"})
		}
		return event.RootCauseTag, event.ReasonCode, nil
	}
	attr, err := ClassifyRootCause(event.Deltas, variance, event.EventTimeUTC, rules)
	if err != nil {
		return "", "", err
	}
	reason := event.ReasonCode
	if attr.ReasonCode != "" {
		reason = attr.ReasonCode
	}
	return attr.Tag, reason, nil
}

func buildAuditRecord(from BatchState, event TransitionEvent, reason, outcome string) AuditRecord {
	return AuditRecord{
		TenantID:       event.TenantID,
		BatchID:        event.BatchID,
		ActorID:        event.ActorID,
		ActorRole:      event.ActorRole,
		Action:         actionStateTransition,
		FromState:      from,
		ToState:        event.TargetState,
		Outcome:        outcome,
		ReasonCode:     reason,
		CorrelationID:  event.CorrelationID,
		IdempotencyKey: event.IdempotencyKey,
	}
}
