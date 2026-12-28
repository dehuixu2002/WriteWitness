package faultmatrix_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"writewitness.local/ww/internal/faultmatrix"
	"writewitness.local/ww/internal/verify"
)

func TestFaultMatrixManifestReconcilesAndRepeatsDeterministically(t *testing.T) {
	m1 := faultmatrix.BuildManifest(42)
	m2 := faultmatrix.BuildManifest(42)
	if m1.TotalSlots != 240 || m1.Digest != m2.Digest {
		t.Fatalf("expected deterministic 240-slot manifest: %d %s vs %s", m1.TotalSlots, m1.Digest, m2.Digest)
	}
	// Verify blinded verifier inputs carry zero forbidden oracle/case keys.
	forbidden := []string{"cellId", "family", "profile", "variant", "holdout", "expected", "truth", "token", "seed", "C01", "C02", "C11"}
	for _, c := range m1.Cells {
		if c.Excluded {
			continue
		}
		var raw map[string]any
		if err := json.Unmarshal(c.RawInput, &raw); err != nil {
			t.Fatalf("cell %s invalid JSON: %v", c.CellID, err)
		}
		s := string(c.RawInput)
		for _, k := range forbidden {
			if strings.Contains(s, k) {
				t.Fatalf("cell %s leaked forbidden marker %q into verifier input", c.CellID, k)
			}
		}
	}
	predFile := filepath.Join(t.TempDir(), "predictions.jsonl")
	r := faultmatrix.Run(faultmatrix.Options{Seed: 42, Mode: "smoke", PredictionsTo: predFile})
	if r.Status != "pass" || r.ExitCode != 0 || r.FalseConfirms != 0 || r.MissedConflicts != 0 {
		t.Fatalf("expected clean pass on semantic matrix: status=%s exit=%d fc=%d mc=%d invalid=%v failed=%d",
			r.Status, r.ExitCode, r.FalseConfirms, r.MissedConflicts, r.InvalidReasons, r.Counts.Failed)
	}
	if r.Counts.Valid+r.Counts.Excluded+r.Counts.Invalid != r.Counts.Planned ||
		r.Counts.Attempted != r.Counts.Valid+r.Counts.Invalid ||
		r.Counts.Passed+r.Counts.Failed != r.Counts.Scorable {
		t.Fatalf("counts do not reconcile: %+v", r.Counts)
	}
	if len(r.DispatchControls) != 3 ||
		r.DispatchControls[0].RPCs != 2 || r.DispatchControls[0].Verdict != verify.Conflict ||
		r.DispatchControls[1].RPCs != 1 || r.DispatchControls[1].Verdict != verify.Unknown ||
		r.DispatchControls[2].RPCs != 1 || r.DispatchControls[2].Verdict != verify.Confirmed {
		t.Fatalf("unexpected dispatch controls: %+v", r.DispatchControls)
	}
	// Negative control 1: intentional false pass => fail/1.
	rFP := faultmatrix.Run(faultmatrix.Options{
		Seed: 42, Mode: "smoke",
		Eval: func(in verify.Input) (verify.Result, error) {
			return verify.Result{Verdict: verify.Confirmed, Reason: "fake_pass"}, nil
		},
	})
	if rFP.Status != "fail" || rFP.ExitCode != 1 || rFP.FalseConfirms == 0 || rFP.MissedConflicts == 0 {
		t.Fatalf("expected fail/1 for false-pass control: status=%s fc=%d mc=%d", rFP.Status, rFP.FalseConfirms, rFP.MissedConflicts)
	}
	// Negative control 2: broken oracle => invalid/2.
	rBO := faultmatrix.Run(faultmatrix.Options{Seed: 42, Mode: "smoke", BrokenOracle: true})
	if rBO.Status != "invalid" || rBO.ExitCode != 2 {
		t.Fatalf("expected invalid/2 for broken oracle: %+v", rBO.Status)
	}
	// Negative control 3: C11 premature confirmation on open window => fail/1 + falseConfirmations > 0.
	rEarly := faultmatrix.Run(faultmatrix.Options{
		Seed: 42, Mode: "smoke",
		Eval: func(in verify.Input) (verify.Result, error) {
			if !in.Observation.Closed && in.Observation.Source == "target.restricted_view" {
				return verify.Result{Verdict: verify.Confirmed, Reason: "premature_confirm"}, nil
			}
			return verify.Evaluate(in)
		},
	})
	if rEarly.Status != "fail" || rEarly.ExitCode != 1 || rEarly.FalseConfirms == 0 {
		t.Fatalf("expected fail/1 for premature open-window confirm: status=%s fc=%d", rEarly.Status, rEarly.FalseConfirms)
	}
}

func TestFaultMatrixSixSubprocessBarriersSmoke(t *testing.T) {
	bin, err := filepath.Abs("../../bin/ww")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skip("bin/ww not built yet")
	}
	r := faultmatrix.Run(faultmatrix.Options{Seed: 7, Mode: "smoke", SubprocessBin: bin})
	if r.Status != "pass" || r.BarrierPlanned != 12 || r.BarrierValid != 12 || r.BarrierExtraSends != 0 {
		t.Fatalf("expected 12/12 barriers valid with 0 extra sends: status=%s valid=%d/%d extra=%d invalid=%v",
			r.Status, r.BarrierValid, r.BarrierPlanned, r.BarrierExtraSends, r.InvalidReasons)
	}
	if !r.Barriers[0].CompetitorAllowed {
		t.Fatalf("expected pre_claim_commit to allow competitor when uncommitted")
	}
}
