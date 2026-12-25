package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// LedgerEvent is an immutable, sequence-ordered settlement ledger event.
type LedgerEvent struct {
	EventID, TenantID, BatchID         string
	SequenceNum                        int64
	IdempotencyKey, EventType          string
	FromState, ToState                 BatchState
	ReasonCode                         string
	Deltas                             LedgerDeltas
	NetMicros, VarianceMicros          Micros
	RuleVersionID, ActorID, ActorRole  string
	CorrelationID                      string
	PrevChecksumSHA256, ChecksumSHA256 string
}

// ReplayStep records the deterministic state before and after folding one event.
type ReplayStep struct {
	SequenceNum                       int64
	StateBefore, StateAfter           LedgerDeltas
	BatchStateBefore, BatchStateAfter BatchState
	NetMicros, VarianceMicros         Micros
	ExpectedChecksum, ActualChecksum  string
	ChecksumMatches                   bool
}

// ReplayResult summarizes a complete deterministic ledger event fold.
type ReplayResult struct {
	BatchID             string
	FinalState          BatchState
	FinalTotals         LedgerDeltas
	FinalNetMicros      Micros
	FinalVarianceMicros Micros
	VarianceDeltaMicros Micros
	FinalChecksumSHA256 string
	ChecksumVerified    bool
	Steps               []ReplayStep
}

// ComputeEventChecksum computes the length-prefixed SHA-256 hex digest of ev.
func ComputeEventChecksum(ev LedgerEvent) string {
	var b strings.Builder
	writeFields(&b,
		ev.EventID, ev.TenantID, ev.BatchID, strconv.FormatInt(ev.SequenceNum, 10),
		ev.IdempotencyKey, ev.EventType, string(ev.FromState), string(ev.ToState), ev.ReasonCode,
		ev.Deltas.Gross.String(), ev.Deltas.Fee.String(), ev.Deltas.Refund.String(),
		ev.Deltas.Chargeback.String(), ev.Deltas.Reserve.String(), ev.Deltas.Adjustment.String(),
		ev.NetMicros.String(), ev.VarianceMicros.String(),
		ev.RuleVersionID, ev.ActorID, ev.ActorRole, ev.CorrelationID, ev.PrevChecksumSHA256,
	)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// ComputeSnapshotChecksum computes the SHA-256 hex digest of a batch snapshot.
func ComputeSnapshotChecksum(batchID string, state BatchState, totals LedgerDeltas, expectedNet, net, variance Micros, lastSeq int64, lastEventChecksum string) string {
	var b strings.Builder
	writeFields(&b,
		batchID, string(state),
		totals.Gross.String(), totals.Fee.String(), totals.Refund.String(),
		totals.Chargeback.String(), totals.Reserve.String(), totals.Adjustment.String(),
		expectedNet.String(), net.String(), variance.String(),
		strconv.FormatInt(lastSeq, 10), lastEventChecksum,
	)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// FoldEvents deterministically replays events, checking sequence, FSM, math, and hashes.
func FoldEvents(batchID string, expectedNet Micros, events []LedgerEvent) (ReplayResult, error) {
	if len(events) == 0 {
		return ReplayResult{}, NewValidationError("event log is empty", ErrorDetail{Field: "events", Reason: "must contain at least one event"})
	}
	res := ReplayResult{BatchID: batchID, ChecksumVerified: true, Steps: make([]ReplayStep, 0, len(events))}
	var prevHash string
	var curState BatchState
	var totals LedgerDeltas
	for i, ev := range events {
		step, nextTotals, nextState, err := foldSingleEvent(batchID, expectedNet, int64(i+1), prevHash, curState, totals, ev)
		if err != nil {
			return ReplayResult{}, err
		}
		res.Steps = append(res.Steps, step)
		totals, curState, prevHash = nextTotals, nextState, ev.ChecksumSHA256
	}
	last := res.Steps[len(res.Steps)-1]
	res.FinalState, res.FinalTotals = curState, totals
	res.FinalNetMicros, res.FinalVarianceMicros = last.NetMicros, last.VarianceMicros
	res.FinalChecksumSHA256 = prevHash
	return res, nil
}

func foldSingleEvent(batchID string, expectedNet Micros, expectedSeq int64, prevHash string, curState BatchState, totals LedgerDeltas, ev LedgerEvent) (ReplayStep, LedgerDeltas, BatchState, error) {
	if batchID != "" && ev.BatchID != batchID {
		return ReplayStep{}, LedgerDeltas{}, "", NewValidationError("event belongs to a different batch", ErrorDetail{Field: "batch_id", Reason: "must match replay batch_id"})
	}
	if ev.SequenceNum != expectedSeq {
		return ReplayStep{}, LedgerDeltas{}, "", NewSequenceGap(expectedSeq, ev.SequenceNum)
	}
	if err := verifyEventTransition(expectedSeq, curState, ev); err != nil {
		return ReplayStep{}, LedgerDeltas{}, "", err
	}
	expectedHash := ComputeEventChecksum(ev)
	if ev.PrevChecksumSHA256 != prevHash || ev.ChecksumSHA256 != expectedHash {
		return ReplayStep{}, LedgerDeltas{}, "", NewChecksumMismatch(ev.SequenceNum)
	}
	nextTotals, net, variance, err := applyReplayDeltas(totals, ev.Deltas, expectedNet, ev)
	if err != nil {
		return ReplayStep{}, LedgerDeltas{}, "", err
	}
	step := ReplayStep{
		SequenceNum: ev.SequenceNum, StateBefore: totals, StateAfter: nextTotals,
		BatchStateBefore: curState, BatchStateAfter: ev.ToState,
		NetMicros: net, VarianceMicros: variance,
		ExpectedChecksum: expectedHash, ActualChecksum: ev.ChecksumSHA256, ChecksumMatches: true,
	}
	return step, nextTotals, ev.ToState, nil
}

func verifyEventTransition(seq int64, curState BatchState, ev LedgerEvent) error {
	if seq == 1 {
		if ev.FromState != "" || ev.ToState != StateIngested {
			return NewFSMInvalidTransition(string(ev.FromState), string(ev.ToState))
		}
		return nil
	}
	if ev.FromState != curState {
		return NewFSMInvalidTransition(string(curState), string(ev.FromState))
	}
	return ValidateTransition(curState, ev.ToState)
}

func applyReplayDeltas(totals, deltas LedgerDeltas, expectedNet Micros, ev LedgerEvent) (LedgerDeltas, Micros, Micros, error) {
	nextTotals, err := totals.AddChecked(deltas)
	if err != nil {
		return LedgerDeltas{}, 0, 0, err
	}
	net, err := nextTotals.NetMicros()
	if err != nil {
		return LedgerDeltas{}, 0, 0, err
	}
	variance, err := VarianceMicros(net, expectedNet)
	if err != nil {
		return LedgerDeltas{}, 0, 0, err
	}
	if ev.NetMicros != net || ev.VarianceMicros != variance {
		return LedgerDeltas{}, 0, 0, NewChecksumMismatch(ev.SequenceNum)
	}
	return nextTotals, net, variance, nil
}

// VerifySnapshot compares a folded replay result against expected snapshot state.
func VerifySnapshot(result ReplayResult, expectedTotals LedgerDeltas, expectedNet Micros, expectedState BatchState, expectedChecksum string) error {
	lastSeq := int64(len(result.Steps))
	if result.FinalState != expectedState || result.FinalTotals != expectedTotals || result.FinalNetMicros != expectedNet {
		return NewChecksumMismatch(lastSeq)
	}
	if expectedChecksum != "" && result.FinalChecksumSHA256 != expectedChecksum {
		return NewChecksumMismatch(lastSeq)
	}
	return nil
}

// VerifyPermutationInvariance confirms all delta orderings yield zero micros drift.
func VerifyPermutationInvariance(permutations [][]LedgerDeltas) (Micros, error) {
	if len(permutations) == 0 {
		return 0, NewValidationError("at least one permutation is required", ErrorDetail{Field: "permutations", Reason: "must not be empty"})
	}
	baseTotals, baseNet, err := foldDeltaSlice(permutations[0])
	if err != nil {
		return 0, err
	}
	for i := 1; i < len(permutations); i++ {
		candTotals, candNet, err := foldDeltaSlice(permutations[i])
		if err != nil {
			return 0, err
		}
		drift, err := SubChecked(candNet, baseNet)
		if err != nil {
			return 0, err
		}
		if drift != 0 || candTotals != baseTotals {
			return drift, NewChecksumMismatch(int64(i))
		}
	}
	return 0, nil
}

func foldDeltaSlice(deltas []LedgerDeltas) (LedgerDeltas, Micros, error) {
	var totals LedgerDeltas
	for _, d := range deltas {
		next, err := totals.AddChecked(d)
		if err != nil {
			return LedgerDeltas{}, 0, err
		}
		totals = next
	}
	net, err := totals.NetMicros()
	if err != nil {
		return LedgerDeltas{}, 0, err
	}
	return totals, net, nil
}

func writeFields(b *strings.Builder, fields ...string) {
	for _, s := range fields {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
		b.WriteByte('|')
	}
}
