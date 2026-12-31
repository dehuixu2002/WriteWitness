package faultmatrix

import (
	"os"
	"testing"
	"time"
)

func TestEvidenceBounds(t *testing.T) {
	o := BarrierObservation{Barrier: BarrierNames[2], BarrierReached: true, Signal: "SIGKILL", HasState: true, RecoveryRan: true, ClaimCommitted: true, Sends: 1, ObservedVerdict: "UNKNOWN", Events: []string{"barrier." + BarrierNames[2], "dispatch.claimed", "send.issued", "recovery.checked"}}
	if ScoreBarrierTrial(o).OutcomeClass != "invalid" {
		t.Fatal("decrease")
	}
	o.PostRecoverySends = 1
	o.Events[0] = "barrier.wrong"
	if ScoreBarrierTrial(o).OutcomeClass != "invalid" {
		t.Fatal("barrier")
	}
	o.Events[0] = "barrier." + BarrierNames[2]
	o.Events[1], o.Events[2] = o.Events[2], o.Events[1]
	if ScoreBarrierTrial(o).OutcomeClass != "fail" {
		t.Fatal("order")
	}
	bin := t.TempDir() + "/child"
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
if [ "$1" = "_fault_barrier" ]; then
echo '{"claimCommitted":false,"sends":0,"targetRpcs":0,"effects":0,"verdict":"","events":["barrier.pre_claim_commit"]}' > "$3"
echo "BARRIER:$2" >&3
fi
exec /bin/sleep 10
`), 0700); err != nil {
		t.Fatal(err)
	}
	tr := boundedTrial(bin, BarrierNames[0], 1, 1, time.Second)
	if !tr.Censored || tr.FailureReason != "timeout_recovery" || tr.ElapsedMs > 4000 {
		t.Fatal(tr)
	}
}
