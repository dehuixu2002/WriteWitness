package faultmatrix_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dehuixu2002/WriteWitness/internal/faultmatrix"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

func buildWW(t *testing.T, overlay string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "ww-test-bin")
	args := []string{"build", "-trimpath"}
	if overlay != "" {
		args = append(args, "-overlay", overlay)
	}
	args = append(args, "-o", bin, "../../cmd/ww")
	cmd := exec.Command("go", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	return bin
}

func TestFaultMatrixManifestReconcilesAndRepeatsDeterministically(t *testing.T) {
	m1 := faultmatrix.BuildManifest(42)
	m2 := faultmatrix.BuildManifest(42)
	if m1.TotalSlots != 240 || m1.Digest != m2.Digest {
		t.Fatalf("expected deterministic 240-slot manifest: %d %s vs %s", m1.TotalSlots, m1.Digest, m2.Digest)
	}
	// Manifest must track unique final and early/final inputs explicitly and mutate digest when input changes.
	if m1.UniqueFinalInputs != 160 || m1.UniqueEarlyFinalInputs != 180 {
		t.Fatalf("expected 160 unique final / 180 early+final inputs, got %d / %d", m1.UniqueFinalInputs, m1.UniqueEarlyFinalInputs)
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
	// Digest must change if any cell's projected bytes drift.
	mTampered := faultmatrix.BuildManifest(42)
	for i := range mTampered.Cells {
		if !mTampered.Cells[i].Excluded {
			mTampered.Cells[i].RawInput = append(mTampered.Cells[i].RawInput, ' ')
			break
		}
	}
	if faultmatrix.ComputeManifestDigest(mTampered.Cells) == m1.Digest {
		t.Fatalf("manifest digest must cover actual RawInput bytes")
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
	// Holdout breakdown must sum to scorable.
	if r.HoldoutScorable+r.DevScorable != r.Counts.Scorable {
		t.Fatalf("dev+holdout (%d+%d) != scorable (%d)", r.DevScorable, r.HoldoutScorable, r.Counts.Scorable)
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
	// Negative control 3: C11 premature confirmation on open window => fail/1 + earlyFalseConfirmations > 0.
	rEarly := faultmatrix.Run(faultmatrix.Options{
		Seed: 42, Mode: "smoke",
		Eval: func(in verify.Input) (verify.Result, error) {
			if !in.Observation.Closed && in.Observation.Source == "target.restricted_view" {
				return verify.Result{Verdict: verify.Confirmed, Reason: "premature_confirm"}, nil
			}
			return verify.Evaluate(in)
		},
	})
	if rEarly.Status != "fail" || rEarly.ExitCode != 1 || rEarly.EarlyFalseConfirms == 0 {
		t.Fatalf("expected fail/1 with earlyFalseConfirms>0 for premature open-window confirm: status=%s earlyFC=%d", rEarly.Status, rEarly.EarlyFalseConfirms)
	}
}

func TestFaultMatrixSixSubprocessBarriersSmoke(t *testing.T) {
	bin := os.Getenv("WW_CLI_BIN")
	if bin == "" {
		bin = buildWW(t, "")
	}
	r := faultmatrix.Run(faultmatrix.Options{Seed: 7, Mode: "smoke", SubprocessBin: bin})
	if r.Status != "pass" || r.BarrierPlanned != 12 || r.BarrierValid != 12 || r.BarrierExtraSends != 0 || r.BarrierFailed != 0 {
		t.Fatalf("expected 12/12 barriers valid with 0 extra sends: status=%s valid=%d/%d failed=%d extra=%d invalid=%v",
			r.Status, r.BarrierValid, r.BarrierPlanned, r.BarrierFailed, r.BarrierExtraSends, r.InvalidReasons)
	}
	if !r.Barriers[0].CompetitorAllowed {
		t.Fatalf("expected pre_claim_commit to allow competitor when uncommitted")
	}
	for _, b := range r.Barriers {
		if b.KilledSignal != "killed" && b.KilledSignal != "SIGKILL" {
			t.Fatalf("unexpected signal for %s: %q", b.Barrier, b.KilledSignal)
		}
		if !b.RecoveryRan || !b.ReplayConsistent || b.PostRecoveryExtraSends != 0 {
			t.Fatalf("expected verified recovery subprocess & replay on %s: %+v", b.Barrier, b)
		}
	}
}

func TestFaultMatrixDetectsDuplicateSendDespiteSingleEffect(t *testing.T) {
	runnerPath, err := filepath.Abs("runner.go")
	if err != nil {
		t.Fatal(err)
	}
	srcBytes, err := os.ReadFile(runnerPath)
	if err != nil {
		t.Fatal(err)
	}
	src := string(srcBytes)
	target := "\t\tst.Verdict = verify.Confirmed\n"
	if strings.Count(src, target) != 1 {
		t.Fatalf("expected unique patch anchor in runner.go")
	}
	tmp := t.TempDir()
	patched := filepath.Join(tmp, "runner_dup.go")
	injected := strings.Replace(src, target, "\t\tst.Sends = 2\n\t\tst.TargetRPCs = 2\n\t\tst.Verdict = verify.Confirmed\n", 1)
	if err := os.WriteFile(patched, []byte(injected), 0o600); err != nil {
		t.Fatal(err)
	}
	ovPath := filepath.Join(tmp, "overlay.json")
	ovBytes, _ := json.Marshal(map[string]any{"Replace": map[string]string{runnerPath: patched}})
	if err := os.WriteFile(ovPath, ovBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	bin := buildWW(t, ovPath)
	r := faultmatrix.Run(faultmatrix.Options{Seed: 20261228, Mode: "smoke", SubprocessBin: bin})
	if r.Status != "fail" || r.ExitCode != 1 || r.BarrierExtraSends == 0 || r.BarrierFailed < 2 {
		t.Fatalf("duplicate send (sends=2, rpcs=2, effects=1) MUST fail/1 with extraSends>0: status=%s exit=%d failed=%d extra=%d",
			r.Status, r.ExitCode, r.BarrierFailed, r.BarrierExtraSends)
	}
	for _, b := range r.Barriers {
		if b.Barrier == "post_verdict_pre_ack" {
			if b.OutcomeClass != "fail" || b.ExtraSends == 0 || b.ReplayConsistent {
				t.Fatalf("post_verdict_pre_ack duplicate send must fail with extraSends>0 and replayConsistent=false: %+v", b)
			}
		}
	}
}

func TestFaultMatrixScoreBarrierRejectsSignalReplayAndMissingData(t *testing.T) {
	// Wrong signal -> invalid
	sig := faultmatrix.ScoreBarrierTrial(faultmatrix.BarrierObservation{
		ObservedVerdict: verify.Confirmed, Barrier: "post_verdict_pre_ack", BarrierReached: true, Signal: "SIGTERM",
		HasState: true, RecoveryRan: true, ClaimCommitted: true, Sends: 1, TargetRPCs: 1, Effects: 1, Verdict: verify.Confirmed,
		Events: []string{"barrier.post_verdict_pre_ack", "dispatch.claimed", "send.issued", "target.effect", "verdict.CONFIRMED", "recovery.checked"},
	})
	if sig.OutcomeClass != "invalid" {
		t.Fatalf("wrong signal must be invalid, got %+v", sig)
	}
	// Missing recovery -> invalid
	noRec := faultmatrix.ScoreBarrierTrial(faultmatrix.BarrierObservation{
		Barrier: "post_claim_pre_send", BarrierReached: true, Signal: "killed",
		HasState: true, RecoveryRan: false, ClaimCommitted: true, Sends: 0, TargetRPCs: 0, Effects: 0,
		Events: []string{"dispatch.claimed"},
	})
	if noRec.OutcomeClass != "invalid" {
		t.Fatalf("missing recovery run must be invalid, got %+v", noRec)
	}
	// Corrupted/inconsistent event log (CONFIRMED with 0 effects or extra send after recovery) -> fail
	badRep := faultmatrix.ScoreBarrierTrial(faultmatrix.BarrierObservation{
		ObservedVerdict: verify.Confirmed, Barrier: "post_verdict_pre_ack", BarrierReached: true, Signal: "killed",
		HasState: true, RecoveryRan: true, ClaimCommitted: true, Sends: 1, TargetRPCs: 1, Effects: 1, Verdict: verify.Confirmed,
		PostRecoverySends: 2, PostRecoveryRPCs: 2,
		Events: []string{"barrier.post_verdict_pre_ack", "dispatch.claimed", "send.issued", "target.effect", "verdict.CONFIRMED", "recovery.checked"},
	})
	if badRep.OutcomeClass != "fail" || badRep.PostRecoveryExtraSends != 1 || badRep.ReplayConsistent {
		t.Fatalf("post-recovery resend must fail: %+v", badRep)
	}
	// Event log missing dispatch.claimed before send.issued -> fail (replay inconsistent)
	badLog := faultmatrix.ScoreBarrierTrial(faultmatrix.BarrierObservation{
		ObservedVerdict: verify.Unknown, Barrier: "post_send_ambiguous", BarrierReached: true, Signal: "killed",
		HasState: true, RecoveryRan: true, ClaimCommitted: true, Sends: 1, TargetRPCs: 0, Effects: 0,
		PostRecoverySends: 1, PostRecoveryRPCs: 0,
		Events: []string{"barrier.post_send_ambiguous", "send.issued", "recovery.checked"},
	})
	if badLog.OutcomeClass != "fail" || badLog.ReplayConsistent {
		t.Fatalf("missing dispatch.claimed event must fail replay check: %+v", badLog)
	}
}

func TestCompiledRecoveryEvidence(t *testing.T) {
	path, _ := filepath.Abs("runner.go")
	src, _ := os.ReadFile(path)
	for _, c := range []struct {
		name, anchor, inject string
		exit                 int
	}{
		{"false-confirm", "rec := recoveryOutput{", `if barrier=="post_claim_pre_send"{verdict=verify.Confirmed};rec := recoveryOutput{`, 1},
		{"bad-enum", "ObservedVerdict:   verdict,", `ObservedVerdict:"WRONG-"+verdict,`, 2},
		{"duplicate-event", "if err := writeAtomicJSON(stateFile, st);", `if barrier=="post_verdict_pre_ack"{st.Events=append(st.Events,"target.effect")};if err := writeAtomicJSON(stateFile, st);`, 1},
		{"truncated", "return writeAtomicJSON(outFile, rec)", `_ = rec;return os.WriteFile(outFile,[]byte("{"),0600)`, 2},
		{"resend", "PostRecoverySends: st.Sends,", "PostRecoverySends: st.Sends+1,", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if strings.Count(string(src), c.anchor) != 1 {
				t.Fatal("overlay anchor drift")
			}
			tmp := t.TempDir()
			patch := filepath.Join(tmp, "patched.go")
			ov := filepath.Join(tmp, "overlay.json")
			data, _ := json.Marshal(map[string]any{"Replace": map[string]string{path: patch}})
			if os.WriteFile(patch, []byte(strings.Replace(string(src), c.anchor, c.inject, 1)), 0600) != nil || os.WriteFile(ov, data, 0600) != nil {
				t.Fatal("overlay")
			}
			cmd := exec.Command(buildWW(t, ov), "fault-matrix", "--mode", "smoke", "--seed", "20261228", "--out-dir", filepath.Join(tmp, "out"))
			_ = cmd.Run()
			if cmd.ProcessState.ExitCode() != c.exit {
				t.Errorf("exit %d want %d", cmd.ProcessState.ExitCode(), c.exit)
			}
		})
	}
}
