package report_test

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dehuixu2002/WriteWitness/internal/mutation"
	"github.com/dehuixu2002/WriteWitness/internal/report"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

func officialPass() mutation.SuiteReport {
	return mutation.Run(mutation.DefaultSuite(), mutation.DefaultCandidates())
}

func TestBuildOfficialPassConsistencyAndArtifacts(t *testing.T) {
	suite := officialPass()
	bundle := report.Build(suite, report.Meta{Source: "ci-test", Revision: "abc123def456"})

	if bundle.Report.ExitCode != report.ExitPass || bundle.Report.Status != mutation.StatusPass || !bundle.Report.OK {
		t.Fatalf("expected clean pass (exit 0), got status=%s ok=%v exit=%d reasons=%v",
			bundle.Report.Status, bundle.Report.OK, bundle.Report.ExitCode, bundle.Report.InvalidReasons)
	}
	if len(bundle.Report.Reference) != 1 || len(bundle.Report.Baselines) != 2 || len(bundle.Report.Mutants) != 6 {
		t.Fatalf("expected 1 ref / 2 baselines / 6 mutants, got %d/%d/%d",
			len(bundle.Report.Reference), len(bundle.Report.Baselines), len(bundle.Report.Mutants))
	}
	if bundle.Report.ReferenceRegressed || len(bundle.Report.SurvivingControls) != 0 {
		t.Fatalf("unexpected regression on clean suite: %+v", bundle.Report)
	}

	// Verify JSON parses back identically.
	var decoded report.Report
	if err := json.Unmarshal(bundle.JSON, &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if decoded.Schema != report.Schema || decoded.TotalCases != 28 || decoded.Reference[0].ExactRate != "28/28 (100.0%)" {
		t.Fatalf("unexpected decoded JSON report: %+v", decoded)
	}

	// Verify JUnit XML parses cleanly with matching counts (1 invariant + 9 candidates = 10 tests, 0 failures, 0 errors).
	var junit struct {
		Tests int `xml:"tests,attr"`
		Fail  int `xml:"failures,attr"`
		Errs  int `xml:"errors,attr"`
	}
	if err := xml.Unmarshal(bundle.JUnit, &junit); err != nil {
		t.Fatalf("invalid JUnit XML: %v\n%s", err, bundle.JUnit)
	}
	if junit.Tests != 10 || junit.Fail != 0 || junit.Errs != 0 {
		t.Fatalf("unexpected JUnit summary: %+v", junit)
	}

	// Verify Markdown mentions synthetic/scripted, revision, reference, baselines, mutants.
	md := string(bundle.Markdown)
	for _, want := range []string{
		"synthetic/scripted", "abc123def456", "Reference implementation", "Weak baselines", "Handcrafted mutants",
		"`id-only`", "`always-unknown`", "`drop-collateral`", "28/28 (100.0%)",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}

	// Write artifacts and verify stale green report removal on subsequent failure.
	dir := t.TempDir()
	if err := report.WriteArtifacts(dir, bundle); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"report.json", "junit.xml", "summary.md"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Size() == 0 {
			t.Fatalf("artifact %s missing or empty: %v", name, err)
		}
	}

	// Overwrite with invalid run; ensure stale pass report cannot survive.
	badSuite := suite
	badSuite.Schema = "ww.mutation-suite.v999"
	badBundle := report.Build(badSuite, report.Meta{Source: "ci-test", Revision: "abc123def456"})
	if badBundle.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("expected exit 2 on unknown schema, got %d", badBundle.Report.ExitCode)
	}
	if err := report.WriteArtifacts(dir, badBundle); err != nil {
		t.Fatal(err)
	}
	var after report.Report
	raw, _ := os.ReadFile(filepath.Join(dir, "report.json"))
	if err := json.Unmarshal(raw, &after); err != nil || after.Status != mutation.StatusInvalid || after.OK {
		t.Fatalf("stale pass report survived invalid write: %s", raw)
	}
}

func TestNegativeControlsFailAndInvalidExitCodes(t *testing.T) {
	cases := mutation.DefaultSuite()
	specs := mutation.DefaultCandidates()

	// 1. Degraded reference (verdict error) => exit 1, referenceRegressed=true, minimal failing pair populated.
	badRef := append([]mutation.CandidateSpec{}, specs...)
	badRef[0].Run = func(in verify.Input) (verify.Result, error) {
		res, err := verify.Evaluate(in)
		if res.Reason == "wrong_visibility" {
			return verify.Result{Verdict: verify.Confirmed, Reason: "exact_change"}, nil
		}
		return res, err
	}
	b1 := report.Build(mutation.Run(cases, badRef), report.Meta{})
	if b1.Report.ExitCode != report.ExitFail || !b1.Report.ReferenceRegressed || len(b1.Report.MinimalFailingPairs) == 0 {
		t.Fatalf("expected fail/1 on degraded reference: %+v", b1.Report)
	}
	if b1.Report.MinimalFailingPairs[0].Kind != "verdict_error" || b1.Report.Reference[0].Breakdown.VerdictErrors == 0 {
		t.Fatalf("expected verdict_error breakdown: %+v", b1.Report.MinimalFailingPairs[0])
	}

	// 2. Reason-only difference on reference => exit 1, kind=reason_only.
	reasonOnly := append([]mutation.CandidateSpec{}, specs...)
	reasonOnly[0].Run = func(in verify.Input) (verify.Result, error) {
		res, err := verify.Evaluate(in)
		if res.Verdict == verify.Conflict && res.Reason == "wrong_visibility" {
			return verify.Result{Verdict: verify.Conflict, Reason: "wrong_body"}, nil
		}
		return res, err
	}
	b2 := report.Build(mutation.Run(cases, reasonOnly), report.Meta{})
	if b2.Report.ExitCode != report.ExitFail || !b2.Report.ReferenceRegressed ||
		b2.Report.MinimalFailingPairs[0].Kind != "reason_only" || b2.Report.Reference[0].Breakdown.ReasonOnlyErrors == 0 {
		t.Fatalf("expected reason_only regression: %+v", b2.Report)
	}

	// 3. Surviving mutant => exit 1, survivingControls lists drop-collateral.
	surviving := append([]mutation.CandidateSpec{}, specs...)
	for i := range surviving {
		if surviving[i].Name == "drop-collateral" {
			surviving[i].Run = verify.Evaluate
		}
	}
	b3 := report.Build(mutation.Run(cases, surviving), report.Meta{})
	if b3.Report.ExitCode != report.ExitFail || b3.Report.ReferenceRegressed || len(b3.Report.SurvivingControls) != 1 || b3.Report.SurvivingControls[0] != "drop-collateral" {
		t.Fatalf("expected fail/1 for surviving drop-collateral: %+v", b3.Report)
	}

	// 4. M03 input drift => exit 2 (invalid).
	drifted := append([]mutation.Case{}, cases...)
	drifted[2].RawInput = drifted[0].RawInput
	b4 := report.Build(mutation.Run(drifted, specs), report.Meta{})
	if b4.Report.ExitCode != report.ExitInvalid || b4.Report.Status != mutation.StatusInvalid {
		t.Fatalf("expected invalid/2 for M03 drift: %+v", b4.Report)
	}

	// 5. All-erroring candidate => exit 2, zero valid predictions => N/A rate, zero raw error text leaked.
	errCand := append([]mutation.CandidateSpec{}, specs...)
	errCand[3].Run = func(verify.Input) (verify.Result, error) {
		return verify.Result{}, errors.New("SECRET_SENTINEL_RAW_ERROR /Users/alice/private/key.txt")
	}
	b5 := report.Build(mutation.Run(cases, errCand), report.Meta{})
	if b5.Report.ExitCode != report.ExitInvalid || b5.Report.Status != mutation.StatusInvalid {
		t.Fatalf("expected invalid/2 for erroring candidate: %+v", b5.Report)
	}
	if strings.Contains(string(b5.JSON)+string(b5.JUnit)+string(b5.Markdown), "SECRET_SENTINEL") {
		t.Fatal("raw candidate error sentinel leaked into rendered report")
	}
	foundNA := false
	for _, m := range b5.Report.Mutants {
		if m.Name == errCand[3].Name && m.ValidPredictions == 0 && m.ExactRate == "N/A" && m.VerdictRate == "N/A" {
			foundNA = true
		}
	}
	if !foundNA {
		t.Fatalf("expected N/A rate for zero valid predictions: %+v", b5.Report.Mutants)
	}

	// 6. Missing / duplicate manifest => exit 2.
	b6 := report.Build(mutation.Run(cases[:27], specs), report.Meta{})
	if b6.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("expected invalid/2 for truncated suite, got %d", b6.Report.ExitCode)
	}
	b7 := report.Build(mutation.Run(append(append([]mutation.Case{}, cases...), cases[0]), specs), report.Meta{})
	if b7.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("expected invalid/2 for duplicate case, got %d", b7.Report.ExitCode)
	}

	// 7. Unknown manifest version / truncated report => exit 2.
	unkMan := officialPass()
	unkMan.ManifestVersion = "ww.mutation-manifest.v99"
	b8 := report.Build(unkMan, report.Meta{})
	if b8.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("expected invalid/2 for unknown manifest version, got %d", b8.Report.ExitCode)
	}

	// 8. Secret marker and private absolute path sentinels rejected without leaking.
	b9 := report.Build(officialPass(), report.Meta{Source: "password=supersecret", Revision: "/Users/alice/private/key.txt"})
	if b9.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("expected invalid/2 for unsafe metadata, got %d", b9.Report.ExitCode)
	}
	combined := string(b9.JSON) + string(b9.JUnit) + string(b9.Markdown)
	if strings.Contains(combined, "supersecret") || strings.Contains(combined, "/Users/alice") {
		t.Fatalf("sentinel leaked into report output:\n%s", combined)
	}

	// 9. Malformed/HTML-unsafe label in candidate name escaped & blocked.
	xssSuite := officialPass()
	xssSuite.Candidates[0].Name = "<script>alert(1)</script>"
	b10 := report.Build(xssSuite, report.Meta{})
	if b10.Report.ExitCode != report.ExitInvalid || strings.Contains(string(b10.Markdown), "<script>") {
		t.Fatalf("unsafe candidate name was not blocked/escaped: exit=%d md=%s", b10.Report.ExitCode, b10.Markdown)
	}

	// 10. All 4 WW-19 internal report.Build boundary anomalies must return invalid/2.
	sEmpty := officialPass()
	sEmpty.Status = ""
	if b := report.Build(sEmpty, report.Meta{}); b.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("empty status must be invalid/2, got %d", b.Report.ExitCode)
	}
	sCount := officialPass()
	sCount.Candidates[0].Attempted = 27
	sCount.Candidates[0].ValidPredictions = 27
	if b := report.Build(sCount, report.Meta{}); b.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("valid<exact must be invalid/2, got %d", b.Report.ExitCode)
	}
	sDup := officialPass()
	sDup.Candidates[4] = sDup.Candidates[3]
	if b := report.Build(sDup, report.Meta{}); b.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("duplicate candidate must be invalid/2, got %d", b.Report.ExitCode)
	}
	sPairs := officialPass()
	sPairs.BlindPairsChecked = 0
	if b := report.Build(sPairs, report.Meta{}); b.Report.ExitCode != report.ExitInvalid {
		t.Fatalf("BlindPairsChecked=0 must be invalid/2, got %d", b.Report.ExitCode)
	}

	// 11. Contradictory fail/invalid status without candidate-level explanation => invalid/2 + JUnit error.
	for _, st := range []string{mutation.StatusFail, mutation.StatusInvalid} {
		sContra := officialPass()
		sContra.Status = st
		sContra.OK = false
		bc := report.Build(sContra, report.Meta{})
		if bc.Report.ExitCode != report.ExitInvalid {
			t.Fatalf("contradictory status=%s must be invalid/2, got %d", st, bc.Report.ExitCode)
		}
		var j struct {
			Fail int `xml:"failures,attr"`
			Errs int `xml:"errors,attr"`
		}
		if err := xml.Unmarshal(bc.JUnit, &j); err != nil || j.Errs == 0 {
			t.Fatalf("contradictory status=%s JUnit must record error: %+v err=%v", st, j, err)
		}
	}

	// 12. Verify repro commands never short-circuit with `&&` and masked case points to masked input-01.
	badRefMask := append([]mutation.CandidateSpec{}, specs...)
	badRefMask[0].Run = func(in verify.Input) (verify.Result, error) {
		res, err := verify.Evaluate(in)
		if res.Reason == "missing_visibility" {
			return verify.Result{Verdict: verify.Confirmed, Reason: "exact_change"}, nil
		}
		return res, err
	}
	bm := report.Build(mutation.Run(cases, badRefMask), report.Meta{})
	if bm.Report.ExitCode != report.ExitFail || len(bm.Report.MinimalFailingPairs) == 0 {
		t.Fatalf("expected fail/1 on masked visibility regression: %+v", bm.Report)
	}
	if bm.Report.MinimalFailingPairs[0].ReproCommand != "bin/ww check < bench/visibility/inputs/input-01.json" {
		t.Fatalf("expected masked input-01 repro command, got %q", bm.Report.MinimalFailingPairs[0].ReproCommand)
	}
	if strings.Contains(bm.Report.MinimalFailingPairs[0].ReproCommand, "&&") {
		t.Fatalf("repro command must not short-circuit on &&: %q", bm.Report.MinimalFailingPairs[0].ReproCommand)
	}

	// 13. Simultaneous invalid evidence AND reference regression preserves both diagnostics.
	bothBadCases := append([]mutation.Case{}, cases...)
	bothBadCases[2].RawInput = bothBadCases[0].RawInput // M03 drift => invalid
	bBoth := report.Build(mutation.Run(bothBadCases, badRef), report.Meta{})
	if bBoth.Report.ExitCode != report.ExitInvalid || !bBoth.Report.ReferenceRegressed || len(bBoth.Report.MinimalFailingPairs) == 0 {
		t.Fatalf("simultaneous invalid+regression must preserve both diagnostics: invalid=%v refReg=%v pairs=%d",
			bBoth.Report.InvalidReasons, bBoth.Report.ReferenceRegressed, len(bBoth.Report.MinimalFailingPairs))
	}
}

func TestExecutableVerifyReportThreeExitStatesViaOverlay(t *testing.T) {
	// Verify real compiled bin/ww verify-report returns 0 (pass), 1 (fail via overlay), and 2 (invalid via overlay).
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	wwBin := filepath.Join(tmp, "ww")
	build := exec.Command("go", "build", "-trimpath", "-o", wwBin, "./cmd/ww")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	// Exit 0: clean official pass.
	passDir := filepath.Join(tmp, "pass")
	cmd0 := exec.Command(wwBin, "verify-report", "--out-dir", passDir, "--source", "cli-test", "--revision", "head")
	if out, err := cmd0.CombinedOutput(); err != nil {
		t.Fatalf("expected exit 0, got %v\n%s", err, out)
	}

	// Exit 1: surviving mutant via go build -overlay (no repo source modified!).
	candSrc, err := os.ReadFile(filepath.Join(repoRoot, "internal/mutation/candidates.go"))
	if err != nil {
		t.Fatal(err)
	}
	replaced := strings.Replace(string(candSrc), `Run: dropCollateralMutant`, `Run: verify.Evaluate`, 1)
	if replaced == string(candSrc) {
		t.Fatal("failed to construct surviving-mutant overlay")
	}
	candOverlay := filepath.Join(tmp, "candidates_fail.go")
	if err := os.WriteFile(candOverlay, []byte(replaced), 0o600); err != nil {
		t.Fatal(err)
	}
	ov1 := filepath.Join(tmp, "overlay1.json")
	ov1Bytes, _ := json.Marshal(map[string]any{"Replace": map[string]string{
		filepath.Join(repoRoot, "internal/mutation/candidates.go"): candOverlay,
	}})
	_ = os.WriteFile(ov1, ov1Bytes, 0o600)
	wwFail := filepath.Join(tmp, "ww-fail")
	bFail := exec.Command("go", "build", "-overlay", ov1, "-trimpath", "-o", wwFail, "./cmd/ww")
	bFail.Dir = repoRoot
	if out, err := bFail.CombinedOutput(); err != nil {
		t.Fatalf("overlay fail build failed: %v\n%s", err, out)
	}
	cmd1 := exec.Command(wwFail, "verify-report", "--out-dir", filepath.Join(tmp, "fail"))
	err1 := cmd1.Run()
	var ee1 *exec.ExitError
	if !errors.As(err1, &ee1) || ee1.ExitCode() != 1 {
		t.Fatalf("expected exit code 1 for surviving mutant, got %v", err1)
	}

	// Exit 2: invalid run (bad --source sentinel rejected).
	cmd2 := exec.Command(wwBin, "verify-report", "--out-dir", filepath.Join(tmp, "invalid"), "--source", "password=sentinel")
	err2 := cmd2.Run()
	var ee2 *exec.ExitError
	if !errors.As(err2, &ee2) || ee2.ExitCode() != 2 {
		t.Fatalf("expected exit code 2 for invalid metadata, got %v", err2)
	}
}

func TestCompiledVerifierOverlaysClassifyAsFail(t *testing.T) {
	// Long-term regression guard for WW-19: modifying only `f.got != f.want` in
	// internal/verify/verify.go to ignore visibility, body, or ticket MUST exit 1 (fail)
	// with the exact failing case ID — never misclassified as invalid/2.
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	verifyPath := filepath.Join(repoRoot, "internal/verify/verify.go")
	origBytes, err := os.ReadFile(verifyPath)
	if err != nil {
		t.Fatal(err)
	}
	orig := string(origBytes)
	anchor := "\t\t\t} else if f.got != f.want {"
	if strings.Count(orig, anchor) != 1 {
		t.Fatalf("expected unique anchor in verify.go, got %d", strings.Count(orig, anchor))
	}

	tmp := t.TempDir()
	for _, tc := range []struct {
		field    string
		wantCase string
	}{
		{"visibility", "M04-visibility-public"},
		{"body", "M05-body-trailing-space"},
		{"ticket", "M07-wrong-ticket"},
	} {
		patched := strings.Replace(orig, anchor, "\t\t\t} else if f.got != f.want && f.name != \""+tc.field+"\" {", 1)
		pFile := filepath.Join(tmp, "verify_"+tc.field+".go")
		if err := os.WriteFile(pFile, []byte(patched), 0o600); err != nil {
			t.Fatal(err)
		}
		ovFile := filepath.Join(tmp, "overlay_"+tc.field+".json")
		ovBytes, _ := json.Marshal(map[string]any{"Replace": map[string]string{verifyPath: pFile}})
		if err := os.WriteFile(ovFile, ovBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(tmp, "ww_"+tc.field)
		build := exec.Command("go", "build", "-overlay", ovFile, "-trimpath", "-o", bin, "./cmd/ww")
		build.Dir = repoRoot
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("overlay build for %s failed: %v\n%s", tc.field, err, out)
		}
		outDir := filepath.Join(tmp, "rep_"+tc.field)
		cmd := exec.Command(bin, "verify-report", "--out-dir", outDir, "--source", "overlay-test", "--revision", "head")
		err := cmd.Run()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			t.Fatalf("field %s overlay MUST exit 1 (fail), got %v", tc.field, err)
		}
		raw, err := os.ReadFile(filepath.Join(outDir, "report.json"))
		if err != nil {
			t.Fatal(err)
		}
		var rep report.Report
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatal(err)
		}
		if rep.Status != mutation.StatusFail || !rep.ReferenceRegressed || !strings.Contains(string(raw), tc.wantCase) {
			t.Fatalf("field %s overlay report mismatch: status=%s regressed=%v wantCase=%s",
				tc.field, rep.Status, rep.ReferenceRegressed, tc.wantCase)
		}
	}

	// Bad manifest version in compiled binary must exit 2 (invalid) unconditionally.
	suitePath := filepath.Join(repoRoot, "internal/mutation/suite.go")
	sBytes, err := os.ReadFile(suitePath)
	if err != nil {
		t.Fatal(err)
	}
	sAnchor := `{"M01-exact", "", "baseline", "CONFIRMED", "exact_change", "dd6c3a3474675f87b5d0cad0b55dc6c224a3680f04e51c7a3e6fc195891a53b5"}`
	if strings.Count(string(sBytes), sAnchor) != 1 {
		t.Fatalf("expected unique M01-exact manifest entry in suite.go")
	}
	sPatched := strings.Replace(string(sBytes), sAnchor, `{"M01-exact", "", "baseline", "CONFIRMED", "exact_change", "0000000000000000000000000000000000000000000000000000000000000000"}`, 1)
	sFile := filepath.Join(tmp, "suite_bad.go")
	if err := os.WriteFile(sFile, []byte(sPatched), 0o600); err != nil {
		t.Fatal(err)
	}
	ovBad := filepath.Join(tmp, "overlay_bad_manifest.json")
	ovBytes, _ := json.Marshal(map[string]any{"Replace": map[string]string{suitePath: sFile}})
	if err := os.WriteFile(ovBad, ovBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	binBad := filepath.Join(tmp, "ww_bad_manifest")
	build := exec.Command("go", "build", "-overlay", ovBad, "-trimpath", "-o", binBad, "./cmd/ww")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("bad manifest overlay build failed: %v\n%s", err, out)
	}
	outBad := filepath.Join(tmp, "rep_bad")
	cmdBad := exec.Command(binBad, "verify-report", "--out-dir", outBad)
	errBad := cmdBad.Run()
	var eeBad *exec.ExitError
	if !errors.As(errBad, &eeBad) || eeBad.ExitCode() != 2 {
		t.Fatalf("tampered manifest MUST exit 2 (invalid), got %v", errBad)
	}
	rawBad, err := os.ReadFile(filepath.Join(outBad, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var repBad report.Report
	if err := json.Unmarshal(rawBad, &repBad); err != nil || repBad.Status != mutation.StatusInvalid || repBad.OK {
		t.Fatalf("tampered manifest report must be invalid: %s", rawBad)
	}
}
