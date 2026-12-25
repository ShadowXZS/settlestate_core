package domain_test

import (
	"testing"

	"settlestate-core/internal/domain"
)

func buildSignedEvent(prev string, ev domain.LedgerEvent) domain.LedgerEvent {
	ev.PrevChecksumSHA256 = prev
	ev.ChecksumSHA256 = domain.ComputeEventChecksum(ev)
	return ev
}

func buildValidEventChain() ([]domain.LedgerEvent, domain.Micros) {
	ev1 := buildSignedEvent("", domain.LedgerEvent{
		EventID: "evt_1", TenantID: "tenant_acme", BatchID: "batch_01", SequenceNum: 1,
		IdempotencyKey: "idem_1", EventType: "BATCH_INGESTED", FromState: "", ToState: domain.StateIngested,
		ReasonCode: "INGEST", Deltas: domain.LedgerDeltas{Gross: 100_000_000, Fee: -3_000_000},
		NetMicros: 97_000_000, VarianceMicros: 0, RuleVersionID: "rule_v1",
		ActorID: "actor_1", ActorRole: "reconciler", CorrelationID: "corr_1",
	})
	ev2 := buildSignedEvent(ev1.ChecksumSHA256, domain.LedgerEvent{
		EventID: "evt_2", TenantID: "tenant_acme", BatchID: "batch_01", SequenceNum: 2,
		IdempotencyKey: "idem_2", EventType: "STATE_TRANSITION", FromState: domain.StateIngested, ToState: domain.StateVarianceHold,
		ReasonCode: domain.ReasonFeeMismatch, Deltas: domain.LedgerDeltas{Fee: -250_000},
		NetMicros: 96_750_000, VarianceMicros: -250_000, RuleVersionID: "rule_v1",
		ActorID: "actor_1", ActorRole: "reconciler", CorrelationID: "corr_2",
	})
	ev3 := buildSignedEvent(ev2.ChecksumSHA256, domain.LedgerEvent{
		EventID: "evt_3", TenantID: "tenant_acme", BatchID: "batch_01", SequenceNum: 3,
		IdempotencyKey: "idem_3", EventType: "APPROVAL_EXECUTED", FromState: domain.StateVarianceHold, ToState: domain.StateResolved,
		ReasonCode: "CONTRACT_FEE_CONFIRMED", Deltas: domain.LedgerDeltas{Adjustment: 250_000},
		NetMicros: 97_000_000, VarianceMicros: 0, RuleVersionID: "rule_v1",
		ActorID: "actor_2", ActorRole: "approver", CorrelationID: "corr_3",
	})
	return []domain.LedgerEvent{ev1, ev2, ev3}, 97_000_000
}

func TestFoldEvents_ValidChainZeroDriftAndSnapshot(t *testing.T) {
	t.Parallel()
	events, expectedNet := buildValidEventChain()
	res, err := domain.FoldEvents("batch_01", expectedNet, events)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.ChecksumVerified || res.VarianceDeltaMicros != 0 {
		t.Fatalf("expected verified zero drift, got %+v", res)
	}
	if res.FinalState != domain.StateResolved || res.FinalNetMicros != expectedNet || len(res.Steps) != 3 {
		t.Fatalf("unexpected fold summary: %+v", res)
	}
	snap := domain.ComputeSnapshotChecksum("batch_01", res.FinalState, res.FinalTotals, expectedNet, res.FinalNetMicros, res.FinalVarianceMicros, 3, res.FinalChecksumSHA256)
	if err := domain.VerifySnapshot(res, res.FinalTotals, expectedNet, domain.StateResolved, res.FinalChecksumSHA256); err != nil {
		t.Fatalf("snapshot verify failed: %v", err)
	}
	if snap == "" || len(snap) != 64 {
		t.Fatalf("invalid snapshot checksum %q", snap)
	}
}

type replayTamperCase struct {
	name     string
	mutate   func([]domain.LedgerEvent) []domain.LedgerEvent
	wantCode domain.ErrorCode
}

func replayTamperCases() []replayTamperCase {
	return []replayTamperCase{
		{"missing sequence 2 -> SEQUENCE_GAP", func(e []domain.LedgerEvent) []domain.LedgerEvent { return []domain.LedgerEvent{e[0], e[2]} }, domain.ErrCodeSequenceGap},
		{"tampered payload delta -> CHECKSUM_MISMATCH", func(e []domain.LedgerEvent) []domain.LedgerEvent { e[1].Deltas.Fee = -250_001; return e }, domain.ErrCodeChecksumMismatch},
		{"tampered prev checksum link -> CHECKSUM_MISMATCH", func(e []domain.LedgerEvent) []domain.LedgerEvent { e[2].PrevChecksumSHA256 = "0000000000000000000000000000000000000000000000000000000000000000"; return e }, domain.ErrCodeChecksumMismatch},
		{"re-signed net mismatch -> CHECKSUM_MISMATCH", func(e []domain.LedgerEvent) []domain.LedgerEvent {
			e[1].NetMicros = 999
			e[1].ChecksumSHA256 = domain.ComputeEventChecksum(e[1])
			e[2] = buildSignedEvent(e[1].ChecksumSHA256, e[2])
			return e
		}, domain.ErrCodeChecksumMismatch},
		{"forged genesis state -> FSM_INVALID_TRANSITION", func(e []domain.LedgerEvent) []domain.LedgerEvent {
			e[0].ToState = domain.StateResolved
			e[0].ChecksumSHA256 = domain.ComputeEventChecksum(e[0])
			return e
		}, domain.ErrCodeFSMInvalidTransition},
		{"cross-batch event -> VALIDATION_ERROR", func(e []domain.LedgerEvent) []domain.LedgerEvent { e[1].BatchID = "other_batch"; return e }, domain.ErrCodeValidation},
		{"empty chain -> VALIDATION_ERROR", func(_ []domain.LedgerEvent) []domain.LedgerEvent { return nil }, domain.ErrCodeValidation},
	}
}

func TestFoldEvents_DetectsTamperingAndSequenceGaps(t *testing.T) {
	t.Parallel()
	for _, tc := range replayTamperCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			events, expectedNet := buildValidEventChain()
			_, err := domain.FoldEvents("batch_01", expectedNet, tc.mutate(events))
			if !domain.IsCode(err, tc.wantCode) {
				t.Fatalf("got err=%v, want code %s", err, tc.wantCode)
			}
		})
	}
}

func TestVerifySnapshot_DetectsDrift(t *testing.T) {
	t.Parallel()
	events, expectedNet := buildValidEventChain()
	res, err := domain.FoldEvents("batch_01", expectedNet, events)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := domain.VerifySnapshot(res, res.FinalTotals, expectedNet+1, domain.StateResolved, res.FinalChecksumSHA256); !domain.IsCode(err, domain.ErrCodeChecksumMismatch) {
		t.Fatalf("net drift got err=%v, want CHECKSUM_MISMATCH", err)
	}
	if err := domain.VerifySnapshot(res, res.FinalTotals, expectedNet, domain.StateDisputed, res.FinalChecksumSHA256); !domain.IsCode(err, domain.ErrCodeChecksumMismatch) {
		t.Fatalf("state drift got err=%v, want CHECKSUM_MISMATCH", err)
	}
}

func TestVerifyPermutationInvariance_ZeroMicrosDrift(t *testing.T) {
	t.Parallel()
	a := domain.LedgerDeltas{Gross: 50_000_000, Fee: -1_250_000}
	b := domain.LedgerDeltas{Refund: -4_000_000, Reserve: -500_000}
	c := domain.LedgerDeltas{Chargeback: -1_000_000, Adjustment: 250_000}

	perms := [][]domain.LedgerDeltas{
		{a, b, c},
		{a, c, b},
		{b, a, c},
		{b, c, a},
		{c, a, b},
		{c, b, a},
	}
	drift, err := domain.VerifyPermutationInvariance(perms)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drift != 0 {
		t.Fatalf("got permutation drift %d, want 0", drift)
	}
	bad := [][]domain.LedgerDeltas{{a, b, c}, {a, b}}
	if _, err := domain.VerifyPermutationInvariance(bad); !domain.IsCode(err, domain.ErrCodeChecksumMismatch) {
		t.Fatalf("divergent permutation got err=%v, want CHECKSUM_MISMATCH", err)
	}
}
