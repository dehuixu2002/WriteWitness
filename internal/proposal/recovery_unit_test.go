package proposal

import (
	"encoding/json"
	"testing"
)

func TestRecoveryUsesFrozenProfile(t *testing.T) {
	e := Enrollment{Workspace: "demo", Run: "run", Route: "ticket.add_note", ToolRevision: "note.v1", TargetVersion: 12, ExpiresAt: 1}
	scope, _ := json.Marshal(e)
	n := Note{"T-17", "internal", "Checked"}
	payload, _ := json.Marshal(n)
	j := readJob{handle: sampleOperation, run: sampleStream, binding: scope, payload: payload}
	c, err := j.contract("demo", "run")
	if err != nil || c.Version != 12 || c.Approval.Ticket != n.Ticket || c.Approval.Body != n.Body {
		t.Fatal(c, err)
	}
	if _, err = j.contract("demo", "other"); err == nil {
		t.Fatal("cross-run read")
	}
	j.payload = nil
	if _, err = j.contract("demo", "run"); err == nil {
		t.Fatal("missing private payload")
	}
	j.payload = []byte(`{"ticket":"T-42","ticket":"T-17","visibility":"internal","body":"Checked"}`)
	if _, err = j.contract("demo", "run"); err == nil {
		t.Fatal("ambiguous contract")
	}
}

func TestReplayReobservation(t *testing.T) {
	e := sampleEvents()
	add := func(kind string) {
		i := len(e) + 1
		e = append(e, Event{Seq: int64(i), Operation: sampleOperation, Stage: i, Kind: kind, OccurredUS: int64(i), Changes: -1})
	}
	reject := func() {
		t.Helper()
		if ops, err := Replay(snapshot(e)); err == nil || ops != nil {
			t.Fatalf("accepted invalid history of length %d", len(e))
		}
	}
	add("readback.observed")
	e[6].Window, e[6].Changes = "closed", 1
	add("verdict.CONFIRMED")
	e[7].Reason = "exact_change"
	reject() // Already confirmed.
	e[4].Window, e[4].Changes = "open", 0
	e[5].Kind, e[5].Reason = "verdict.UNKNOWN", "open_window"
	ops, err := Replay(snapshot(e))
	if err != nil || ops[0].Version != 5 || ops[0].State != "CONFIRMED" || ops[0].Reason != "exact_change" {
		t.Fatal(ops, err)
	}
	e = e[:7]
	reject() // Incomplete pair.
	e = e[:6]
	add("review.acknowledged")
	reject()
	e = e[:6]
	for range 3 {
		add("readback.observed")
		e[len(e)-1].Window = "unavailable"
		add("verdict.UNKNOWN")
		e[len(e)-1].Reason = "observation_unavailable"
	}
	add("readback.observed")
	e[12].Window = "unavailable"
	add("verdict.UNKNOWN")
	e[13].Reason = "observation_unavailable"
	reject() // Fifth observation.
	e = e[:12]
	add("review.required")
	add("review.acknowledged")
	ops, err = Replay(snapshot(e))
	if err != nil || ops[0].State != "UNKNOWN" || ops[0].Version != 8 || ops[0].Disposition != "acknowledged" || !ops[0].Claimed {
		t.Fatal(ops, err)
	}
	add("review.acknowledged")
	reject()
}
