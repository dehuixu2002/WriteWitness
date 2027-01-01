package mutation_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dehuixu2002/WriteWitness/internal/mutation"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

func TestMutationSuiteKillsAllWeakBaselinesAndMutants(t *testing.T) {
	cases := mutation.DefaultSuite()
	report := mutation.Run(cases, mutation.DefaultCandidates())

	if !report.OK || report.Status != mutation.StatusPass || report.Mode != "official" {
		raw, _ := json.MarshalIndent(report, "", "  ")
		t.Fatalf("mutation suite gate failed:\n%s", raw)
	}
	if report.Schema != mutation.Schema || report.ManifestVersion != mutation.ManifestVersion || report.TotalCases != 28 || !report.BlindPairsByteEqual || !report.BlindPairProofsOK || !report.RestorationEqual {
		t.Fatalf("unexpected suite invariants: %+v", report)
	}

	byName := make(map[string]mutation.CandidateReport, len(report.Candidates))
	for _, c := range report.Candidates {
		byName[c.Name] = c
	}

	ref := byName["reference"]
	if !ref.Passed || ref.Status != "passed" || ref.ValidPredictions != 28 || ref.Errors != 0 || ref.ExactMatches != 28 ||
		ref.FalseConfirmations != 0 || ref.FalseConflicts != 0 || ref.FalseAbstentions != 0 {
		t.Fatalf("reference candidate failed: %+v", ref)
	}

	idOnly := byName["id-only"]
	if !idOnly.Killed || idOnly.Status != "killed" || idOnly.VerdictMatches != 6 || idOnly.ExactMatches != 0 ||
		idOnly.FalseConfirmations != 20 || idOnly.FalseAbstentions != 2 ||
		!slices.Contains(idOnly.KilledBy, "M28-pair-vis-public") || !slices.Contains(idOnly.KilledBy, "M23-pair-vis-a-masked") {
		t.Fatalf("id-only baseline mismatch: %+v", idOnly)
	}

	abstainer := byName["always-unknown"]
	if !abstainer.Killed || abstainer.Status != "killed" || abstainer.VerdictMatches != 13 || abstainer.ExactMatches != 0 ||
		abstainer.FalseAbstentions != 15 || !slices.Contains(abstainer.KilledBy, "M01-exact") || !slices.Contains(abstainer.KilledBy, "M02-final-empty") {
		t.Fatalf("always-unknown baseline mismatch: %+v", abstainer)
	}

	mustKill := map[string]string{
		"accept-any-change": "M04-visibility-public",
		"ignore-coverage":   "M14-open-window",
		"drop-collateral":   "M12-collateral-change",
		"ignore-duplicates": "M09-duplicate-creation",
		"skip-visibility":   "M28-pair-vis-public",
		"skip-restoration":  "M05-body-trailing-space",
	}
	for name, wantCase := range mustKill {
		cr := byName[name]
		if !cr.Killed || cr.Errors != 0 || cr.ValidPredictions != 28 || !slices.Contains(cr.KilledBy, wantCase) {
			t.Fatalf("mutant %s not killed cleanly by %s: %+v", name, wantCase, cr)
		}
	}
}

func TestOfficialGateRejectsMissingDuplicateOracleAndErrorRuns(t *testing.T) {
	cases := mutation.DefaultSuite()
	specs := mutation.DefaultCandidates()

	// All 5 audit failures + extra negative controls must return status="invalid" and OK=false.
	wrongID := append([]mutation.Case{}, cases...)
	wrongID[27].ID = "M28-wrong-id"

	oracleMismatch := append([]mutation.Case{}, cases...)
	oracleMismatch[0].Expected = verify.Conflict

	missingBlindMember := make([]mutation.Case, 0, len(cases)-1)
	for _, c := range cases {
		if c.ID != "M24-pair-vis-b-masked" {
			missingBlindMember = append(missingBlindMember, c)
		}
	}

	dupCand := append([]mutation.CandidateSpec{}, specs...)
	dupCand[8] = dupCand[7]

	unknownRole := append([]mutation.CandidateSpec{}, specs...)
	unknownRole[3].Role = "mystery"

	nilFn := append([]mutation.CandidateSpec{}, specs...)
	nilFn[3].Run = nil

	for name, tc := range map[string]struct {
		cs []mutation.Case
		sp []mutation.CandidateSpec
	}{
		"nil-candidates":       {cases, nil},
		"drop-reference":       {cases, specs[1:]},
		"only-reference":       {cases, specs[:1]},
		"drop-last-case":       {cases[:27], specs},
		"duplicate-M01":        {append(append([]mutation.Case{}, cases...), cases[0]), specs},
		"wrong-id-same-len":    {wrongID, specs},
		"oracle-mismatch":      {oracleMismatch, specs},
		"missing-blind-member": {missingBlindMember, specs},
		"duplicate-candidate":  {cases, dupCand},
		"unknown-role":         {cases, unknownRole},
		"nil-candidate-fn":     {cases, nilFn},
	} {
		rep := mutation.Run(tc.cs, tc.sp)
		if rep.OK || rep.Status != mutation.StatusInvalid {
			t.Errorf("%s: got ok=%v status=%q reasons=%v, want status=invalid", name, rep.OK, rep.Status, rep.InvalidReasons)
		}
	}

	// Candidate returning error on all 28 calls must make the run invalid, NOT killed=true / OK=true,
	// and must not leak raw error text into JSON output.
	errSpecs := append([]mutation.CandidateSpec{}, specs...)
	errSpecs[3].Run = func(verify.Input) (verify.Result, error) {
		return verify.Result{}, errors.New("SECRET_RAW_ERROR_TEXT")
	}
	rep := mutation.Run(cases, errSpecs)
	cr := rep.Candidates[3]
	if rep.OK || rep.Status != mutation.StatusInvalid || cr.Status != mutation.StatusInvalid ||
		cr.Killed || cr.BlindPairComparable || cr.BlindPairEqual || cr.Errors != 28 || cr.ValidPredictions != 0 {
		t.Fatalf("erroring candidate improperly accepted: status=%q ok=%v c=%+v", rep.Status, rep.OK, cr)
	}
	rawJSON, _ := json.Marshal(rep)
	if strings.Contains(string(rawJSON), "SECRET_RAW_ERROR_TEXT") {
		t.Fatal("raw candidate error text leaked into report JSON")
	}

	// Surviving mutant returns status="fail" (distinct from "invalid").
	surviveSpecs := append([]mutation.CandidateSpec{}, specs...)
	surviveSpecs[4].Run = verify.Evaluate // ignore-coverage replaced by reference -> survives
	failRep := mutation.Run(cases, surviveSpecs)
	if failRep.OK || failRep.Status != mutation.StatusFail {
		t.Fatalf("surviving mutant should return status=fail, got ok=%v status=%q", failRep.OK, failRep.Status)
	}

	// Invalid verdict string also yields status="invalid".
	badVerdictSpecs := append([]mutation.CandidateSpec{}, specs...)
	badVerdictSpecs[3].Run = func(verify.Input) (verify.Result, error) {
		return verify.Result{Verdict: "MAYBE", Reason: "dunno"}, nil
	}
	badRep := mutation.Run(cases, badVerdictSpecs)
	if badRep.OK || badRep.Status != mutation.StatusInvalid || badRep.Candidates[3].Status != mutation.StatusInvalid {
		t.Fatalf("invalid verdict should return status=invalid: %+v", badRep.Candidates[3])
	}
}

func TestMutationSuiteProtectsBlindPairsAndInputIsolation(t *testing.T) {
	cases := mutation.DefaultSuite()
	calls := 0
	peeker := mutation.CandidateSpec{
		Name: "peeker",
		Role: "mutant",
		Run: func(in verify.Input) (verify.Result, error) {
			calls++
			if len(in.Observation.Changes) > 0 {
				in.Observation.Changes[0].Visibility = "mutated-by-candidate"
			}
			if calls%2 == 0 {
				return verify.Result{Verdict: verify.Confirmed, Reason: "guess"}, nil
			}
			return verify.Result{Verdict: verify.Unknown, Reason: "missing_visibility"}, nil
		},
	}
	// Research mode evaluates partial/custom sets without claiming official gate approval.
	report := mutation.RunResearch(cases, []mutation.CandidateSpec{
		peeker,
		{Name: "reference", Role: "reference", Run: verify.Evaluate},
	})
	if report.Mode != "research" || report.OK {
		t.Fatalf("research run must not claim official OK: %+v", report)
	}
	if report.Candidates[0].BlindPairEqual || !report.Candidates[0].Killed {
		t.Fatalf("nondeterministic peeker should fail blind-pair equality: %+v", report.Candidates[0])
	}
	if !report.Candidates[1].Passed || report.Candidates[1].ExactMatches != 28 {
		t.Fatalf("candidate input mutation leaked into reference run: %+v", report.Candidates[1])
	}
}

func TestBenchVisibilityGraderCompatibility(t *testing.T) {
	var keys []struct {
		Input    string
		Expected string
		Reason   string
	}
	rawKeys, err := os.ReadFile(filepath.Join("../../bench/visibility/grader/expectations.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawKeys, &keys); err != nil || len(keys) != 4 {
		t.Fatalf("unexpected bench grader file: %v len=%d", err, len(keys))
	}
	cases := make([]mutation.Case, 0, len(keys))
	for _, k := range keys {
		raw, err := os.ReadFile(filepath.Join("../../bench/visibility/inputs", k.Input))
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, mutation.Case{
			ID:       k.Input,
			Category: "bench_visibility",
			RawInput: raw,
			Expected: k.Expected,
			Reason:   k.Reason,
		})
	}
	if !bytes.Equal(cases[0].RawInput, cases[1].RawInput) {
		t.Fatal("bench input-01 and input-02 must remain byte-identical")
	}
	rep := mutation.RunResearch(cases, mutation.DefaultCandidates()[:3])
	if rep.Mode != "research" || rep.OK || !rep.Candidates[0].Passed || !rep.Candidates[1].Killed || !rep.Candidates[2].Killed {
		t.Fatalf("unexpected bench visibility candidate outcomes: %+v", rep.Candidates)
	}
}

func TestOfficialGateRejectsInputDriftAndKeepsIntentionalPairs(t *testing.T) {
	cases := mutation.DefaultSuite()
	byID := make(map[string][]byte, len(cases))
	for _, c := range cases {
		byID[c.ID] = c.RawInput
	}
	// Intentional identical pairs and restoration/control aliases must remain valid.
	for _, pair := range [][2]string{
		{"M23-pair-vis-a-masked", "M24-pair-vis-b-masked"},
		{"M25-pair-body-a-masked", "M26-pair-body-b-masked"},
		{"M01-exact", "M08-field-restored"},
		{"M01-exact", "M27-pair-vis-internal"},
		{"M04-visibility-public", "M28-pair-vis-public"},
	} {
		if !bytes.Equal(byID[pair[0]], byID[pair[1]]) {
			t.Fatalf("expected intentional byte equality between %s and %s", pair[0], pair[1])
		}
	}

	// Replacing M03's RawInput with M01's while keeping metadata intact must fail as invalid.
	drifted := append([]mutation.Case{}, cases...)
	for i := range drifted {
		if drifted[i].ID == "M03-background-only-exact" {
			drifted[i].RawInput = byID["M01-exact"]
		}
	}
	rep := mutation.Run(drifted, mutation.DefaultCandidates())
	if rep.OK || rep.Status != mutation.StatusInvalid {
		t.Fatalf("expected invalid on M03 input drift, got status=%s ok=%v", rep.Status, rep.OK)
	}
	if !slices.Contains(rep.InvalidReasons, "input_digest_mismatch:M03-background-only-exact") {
		t.Fatalf("missing input_digest_mismatch reason: %v", rep.InvalidReasons)
	}
}
