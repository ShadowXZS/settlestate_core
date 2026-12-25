package domain

import (
	"strings"
	"time"
)

// RootCauseTag matches the canonical enum in api/openapi.yaml and SQL schema.
type RootCauseTag string

const (
	RootCauseTimingCutoff        RootCauseTag = "TIMING_CUTOFF"
	RootCauseFeeDiscrepancy      RootCauseTag = "FEE_DISCREPANCY"
	RootCauseFXSpread            RootCauseTag = "FX_SPREAD"
	RootCauseUnmatchedRefund     RootCauseTag = "UNMATCHED_REFUND"
	RootCauseChargebackDebit     RootCauseTag = "CHARGEBACK_DEBIT"
	RootCauseReserveHold         RootCauseTag = "RESERVE_HOLD"
	RootCauseDuplicateSettlement RootCauseTag = "DUPLICATE_SETTLEMENT"
	RootCauseMissingPayout       RootCauseTag = "MISSING_PAYOUT"
	RootCauseManualAdjustment    RootCauseTag = "MANUAL_ADJUSTMENT"
	RootCauseUnclassified        RootCauseTag = "UNCLASSIFIED"
)

// Diagnostic reason codes emitted by pure variance attribution rules.
const (
	ReasonFeeMismatch        = "FEE_MISMATCH"
	ReasonReserveWithheld    = "RESERVE_WITHHELD"
	ReasonCutoffTimingDrift  = "CUTOFF_TIMING_DRIFT"
	ReasonMissingRefundLeg   = "MISSING_REFUND_LEG"
	ReasonChargebackDebit    = "CHARGEBACK_DEBIT"
	ReasonUnmappedAdjustment = "UNMAPPED_ADJUSTMENT"
)

const (
	cutoffFormatLen  = 5
	minutesPerHour   = 60
	maxCutoffHour    = 23
	maxCutoffMinute  = 59
)

// Attribution pairs a canonical RootCauseTag with its diagnostic reason code.
type Attribution struct {
	Tag        RootCauseTag
	ReasonCode string
}

// RuleConfig holds immutable, versioned settlement evaluation parameters.
type RuleConfig struct {
	RuleVersionID           string
	PSPSource               string
	Currency                Currency
	ToleranceMicros         Micros
	ApprovalThresholdMicros Micros
	CutoffTimeLocal         string
	CutoffTimezone          string
	ClearingSchedule        string
}

// IsValid reports whether t is a canonical contract RootCauseTag.
func (t RootCauseTag) IsValid() bool {
	switch t {
	case RootCauseTimingCutoff, RootCauseFeeDiscrepancy, RootCauseFXSpread,
		RootCauseUnmatchedRefund, RootCauseChargebackDebit, RootCauseReserveHold,
		RootCauseDuplicateSettlement, RootCauseMissingPayout,
		RootCauseManualAdjustment, RootCauseUnclassified:
		return true
	default:
		return false
	}
}

// Validate checks rule completeness, non-negative bounds, cut-off, and timezone.
func (r RuleConfig) Validate() error {
	if strings.TrimSpace(r.RuleVersionID) == "" {
		return NewValidationError("rule_version_id is required", ErrorDetail{Field: "rule_version_id", Reason: "must not be empty"})
	}
	if _, err := ParseCurrency(string(r.Currency)); err != nil {
		return err
	}
	if r.ToleranceMicros < 0 {
		return NewValidationError("tolerance_micros must be non-negative", ErrorDetail{Field: "tolerance_micros", Reason: "must be >= 0"})
	}
	if r.ApprovalThresholdMicros < 0 {
		return NewValidationError("approval_threshold_micros must be non-negative", ErrorDetail{Field: "approval_threshold_micros", Reason: "must be >= 0"})
	}
	if _, _, err := parseCutoffHHMM(r.CutoffTimeLocal); err != nil {
		return err
	}
	if strings.TrimSpace(r.CutoffTimezone) == "" {
		return NewValidationError("cutoff_timezone is required", ErrorDetail{Field: "cutoff_timezone", Reason: "must not be empty"})
	}
	if _, err := time.LoadLocation(r.CutoffTimezone); err != nil {
		return NewValidationError("cutoff_timezone is invalid", ErrorDetail{Field: "cutoff_timezone", Reason: "unknown IANA timezone"})
	}
	return nil
}

// IsWithinTolerance reports whether |variance| <= ToleranceMicros.
func (r RuleConfig) IsWithinTolerance(variance Micros) (bool, error) {
	absVar, err := AbsChecked(variance)
	if err != nil {
		return false, err
	}
	return absVar <= r.ToleranceMicros, nil
}

// RequiresApproval reports whether absDelta strictly exceeds ApprovalThresholdMicros.
func (r RuleConfig) RequiresApproval(absDelta Micros) bool {
	return absDelta > r.ApprovalThresholdMicros
}

// RecommendedState maps variance against tolerance to MATCHED or VARIANCE_HOLD.
func (r RuleConfig) RecommendedState(variance Micros) (BatchState, error) {
	within, err := r.IsWithinTolerance(variance)
	if err != nil {
		return "", err
	}
	if within {
		return StateMatched, nil
	}
	return StateVarianceHold, nil
}

// IsAfterCutoff reports whether caller-supplied eventTime falls after the local cut-off.
func (r RuleConfig) IsAfterCutoff(eventTime time.Time) (bool, error) {
	if eventTime.IsZero() {
		return false, nil
	}
	hour, minute, err := parseCutoffHHMM(r.CutoffTimeLocal)
	if err != nil {
		return false, err
	}
	loc, err := time.LoadLocation(r.CutoffTimezone)
	if err != nil {
		return false, NewValidationError("cutoff_timezone is invalid", ErrorDetail{Field: "cutoff_timezone", Reason: "unknown IANA timezone"})
	}
	local := eventTime.In(loc)
	localMin := local.Hour()*minutesPerHour + local.Minute()
	cutoffMin := hour*minutesPerHour + minute
	if localMin != cutoffMin {
		return localMin > cutoffMin, nil
	}
	return local.Second() > 0 || local.Nanosecond() > 0, nil
}

// ClassifyRootCause deterministically attributes out-of-tolerance variance.
func ClassifyRootCause(deltas LedgerDeltas, variance Micros, eventTime time.Time, rules RuleConfig) (Attribution, error) {
	within, err := rules.IsWithinTolerance(variance)
	if err != nil {
		return Attribution{}, err
	}
	if within {
		return Attribution{Tag: RootCauseUnclassified, ReasonCode: ""}, nil
	}
	if attr, ok := classifyByBucket(deltas); ok {
		return attr, nil
	}
	afterCutoff, err := rules.IsAfterCutoff(eventTime)
	if err != nil {
		return Attribution{}, err
	}
	if afterCutoff {
		return Attribution{Tag: RootCauseTimingCutoff, ReasonCode: ReasonCutoffTimingDrift}, nil
	}
	if deltas.Adjustment != 0 {
		return Attribution{Tag: RootCauseManualAdjustment, ReasonCode: ReasonUnmappedAdjustment}, nil
	}
	return Attribution{Tag: RootCauseUnclassified, ReasonCode: ReasonUnmappedAdjustment}, nil
}

func classifyByBucket(deltas LedgerDeltas) (Attribution, bool) {
	switch {
	case deltas.Chargeback != 0:
		return Attribution{Tag: RootCauseChargebackDebit, ReasonCode: ReasonChargebackDebit}, true
	case deltas.Refund != 0:
		return Attribution{Tag: RootCauseUnmatchedRefund, ReasonCode: ReasonMissingRefundLeg}, true
	case deltas.Reserve != 0:
		return Attribution{Tag: RootCauseReserveHold, ReasonCode: ReasonReserveWithheld}, true
	case deltas.Fee != 0:
		return Attribution{Tag: RootCauseFeeDiscrepancy, ReasonCode: ReasonFeeMismatch}, true
	default:
		return Attribution{}, false
	}
}

func parseCutoffHHMM(raw string) (int, int, error) {
	if len(raw) != cutoffFormatLen || raw[2] != ':' {
		return 0, 0, NewValidationError("cutoff_time_local must match HH:MM", ErrorDetail{Field: "cutoff_time_local", Reason: "must use 24-hour HH:MM format"})
	}
	for _, idx := range []int{0, 1, 3, 4} {
		if raw[idx] < '0' || raw[idx] > '9' {
			return 0, 0, NewValidationError("cutoff_time_local must contain digits", ErrorDetail{Field: "cutoff_time_local", Reason: "must use 24-hour HH:MM format"})
		}
	}
	hour := int(raw[0]-'0')*10 + int(raw[1]-'0')
	minute := int(raw[3]-'0')*10 + int(raw[4]-'0')
	if hour > maxCutoffHour || minute > maxCutoffMinute {
		return 0, 0, NewValidationError("cutoff_time_local out of range", ErrorDetail{Field: "cutoff_time_local", Reason: "must be between 00:00 and 23:59"})
	}
	return hour, minute, nil
}
