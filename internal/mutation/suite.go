// Package mutation provides a blinded verifier mutation suite with independent
// grading. Candidates receive only freshly decoded verify.Input values and
// never see case identifiers, mutation labels, pair names or expected verdicts.
package mutation

import (
	"bytes"
	"encoding/json"
	"fmt"

	"writewitness.local/ww/internal/verify"
)

const (
	Schema          = "ww.mutation-suite.v2"
	ManifestVersion = "ww.mutation-manifest.v1"

	StatusPass    = "pass"
	StatusFail    = "fail"
	StatusInvalid = "invalid"
)

// Candidate evaluates one blinded verifier input without access to labels.
type Candidate func(verify.Input) (verify.Result, error)

type CandidateSpec struct {
	Name string
	Role string // "reference" | "baseline" | "mutant"
	Run  Candidate
}

// Case holds raw blinded JSON bytes separately from grader metadata.
type Case struct {
	ID       string
	PairID   string
	Category string
	RawInput []byte
	Expected string
	Reason   string
}

type Failure struct {
	CaseID         string `json:"caseId"`
	PairID         string `json:"pairId,omitempty"`
	Category       string `json:"category"`
	Expected       string `json:"expected"`
	ExpectedReason string `json:"expectedReason"`
	Got            string `json:"got,omitempty"`
	GotReason      string `json:"gotReason,omitempty"`
	ErrorCode      string `json:"errorCode,omitempty"`
}

type CandidateReport struct {
	Name                string    `json:"name"`
	Role                string    `json:"role"`
	Status              string    `json:"status"` // "passed" | "killed" | "failed" | "invalid"
	Passed              bool      `json:"passed"`
	Killed              bool      `json:"killed"`
	Total               int       `json:"total"`
	Attempted           int       `json:"attempted"`
	ValidPredictions    int       `json:"validPredictions"`
	Errors              int       `json:"errors"`
	Unresolved          int       `json:"unresolved"`
	ExactMatches        int       `json:"exactMatches"`
	VerdictMatches      int       `json:"verdictMatches"`
	FalseConfirmations  int       `json:"falseConfirmations"`
	FalseConflicts      int       `json:"falseConflicts"`
	FalseAbstentions    int       `json:"falseAbstentions"`
	BlindPairComparable bool      `json:"blindPairComparable"`
	BlindPairEqual      bool      `json:"blindPairEqual"`
	KilledBy            []string  `json:"killedBy,omitempty"`
	InvalidReasons      []string  `json:"invalidReasons,omitempty"`
	Failures            []Failure `json:"failures,omitempty"`
}

type SuiteReport struct {
	Schema              string            `json:"schema"`
	ManifestVersion     string            `json:"manifestVersion"`
	Mode                string            `json:"mode"`   // "official" | "research"
	Status              string            `json:"status"` // "pass" | "fail" | "invalid"
	OK                  bool              `json:"ok"`
	TotalCases          int               `json:"totalCases"`
	BlindPairsChecked   int               `json:"blindPairsChecked"`
	BlindPairsByteEqual bool              `json:"blindPairsByteEqual"`
	BlindPairProofsOK   bool              `json:"blindPairProofsOk"`
	RestorationEqual    bool              `json:"restorationEqual"`
	InvalidReasons      []string          `json:"invalidReasons,omitempty"`
	Candidates          []CandidateReport `json:"candidates"`
}

type manifestCase struct {
	ID       string
	PairID   string
	Category string
	Expected string
	Reason   string
}

type manifestCandidate struct {
	Name string
	Role string
}

// OfficialManifest returns the pinned independent oracle manifest for WW-17.
// It is never derived from caller-supplied Case or CandidateSpec slices.
func OfficialManifest() ([]manifestCase, []manifestCandidate) {
	cases := []manifestCase{
		{"M01-exact", "", "baseline", verify.Confirmed, "exact_change"},
		{"M02-final-empty", "", "baseline", verify.NoEffect, "final_empty"},
		{"M03-background-only-exact", "", "baseline", verify.Confirmed, "exact_change"},
		{"M04-visibility-public", "", "field", verify.Conflict, "wrong_visibility"},
		{"M05-body-trailing-space", "", "field", verify.Conflict, "wrong_body"},
		{"M06-body-empty-observed", "", "field", verify.Conflict, "wrong_body"},
		{"M07-wrong-ticket", "", "field", verify.Conflict, "wrong_ticket"},
		{"M08-field-restored", "", "restoration", verify.Confirmed, "exact_change"},
		{"M09-duplicate-creation", "", "duplicate", verify.Conflict, "duplicate_creation"},
		{"M10-replayed-identical-page", "", "duplicate", verify.Confirmed, "exact_change"},
		{"M11-disagreeing-copy", "", "duplicate", verify.Unknown, "inconsistent_change"},
		{"M12-collateral-change", "", "collateral", verify.Conflict, "collateral_change"},
		{"M13-ordinal-c9-before-c10", "", "ordering", verify.Conflict, "wrong_visibility"},
		{"M14-open-window", "", "coverage", verify.Unknown, "open_window"},
		{"M15-open-empty", "", "coverage", verify.Unknown, "open_window"},
		{"M16-truncated-page", "", "coverage", verify.Unknown, "incomplete_history"},
		{"M17-page-gap", "", "coverage", verify.Unknown, "incomplete_history"},
		{"M18-missing-scope-status", "", "coverage", verify.Unknown, "incomplete_scope"},
		{"M19-missing-body-null", "", "coverage", verify.Unknown, "missing_body"},
		{"M20-unattributed-plus-exact", "", "attribution", verify.Unknown, "missing_identity"},
		{"M21-unattributed-plus-public", "", "attribution", verify.Conflict, "wrong_visibility"},
		{"M22-untrusted-source", "", "attribution", verify.Unknown, "untrusted_observation"},
		{"M23-pair-vis-a-masked", "P1-visibility", "blind_pair", verify.Unknown, "missing_visibility"},
		{"M24-pair-vis-b-masked", "P1-visibility", "blind_pair", verify.Unknown, "missing_visibility"},
		{"M25-pair-body-a-masked", "P2-body", "blind_pair", verify.Unknown, "missing_body"},
		{"M26-pair-body-b-masked", "P2-body", "blind_pair", verify.Unknown, "missing_body"},
		{"M27-pair-vis-internal", "P3-visibility-control", "pair_control", verify.Confirmed, "exact_change"},
		{"M28-pair-vis-public", "P3-visibility-control", "pair_control", verify.Conflict, "wrong_visibility"},
	}
	candidates := []manifestCandidate{
		{"reference", "reference"},
		{"id-only", "baseline"},
		{"always-unknown", "baseline"},
		{"accept-any-change", "mutant"},
		{"ignore-coverage", "mutant"},
		{"drop-collateral", "mutant"},
		{"ignore-duplicates", "mutant"},
		{"skip-visibility", "mutant"},
		{"skip-restoration", "mutant"},
	}
	return cases, candidates
}

func baseInput() verify.Input {
	return verify.Input{
		Schema:        verify.Schema,
		Authorization: verify.LabApproval(),
		Baseline:      verify.Baseline{Version: 7},
		Observation: verify.Observation{
			Source:      "target.restricted_view",
			Scope:       []string{"notes", "ticket.status"},
			Closed:      true,
			Complete:    true,
			Attribution: "target_stamped_operation",
			RecordCount: 1,
			Missing:     []string{},
			Changes: []verify.Change{
				{
					ID:         "c1",
					Operation:  "demo-op",
					Kind:       "note.created",
					NoteID:     "n1",
					Ticket:     "T-42",
					Body:       "Reviewed",
					Visibility: "internal",
				},
			},
		},
	}
}

func mustEncode(in verify.Input) []byte {
	data, err := json.Marshal(in)
	if err != nil {
		panic(fmt.Sprintf("mutation: marshal case: %v", err))
	}
	// Validate through the strict verifier decoder so zero case/label metadata can leak.
	if _, err := verify.Decode(bytes.NewReader(data)); err != nil {
		panic(fmt.Sprintf("mutation: strict decode failed: %v", err))
	}
	return data
}

func makeCase(id, pairID, category, expected, reason string, edit func(*verify.Input)) Case {
	in := baseInput()
	if edit != nil {
		edit(&in)
	}
	return Case{
		ID:       id,
		PairID:   pairID,
		Category: category,
		RawInput: mustEncode(in),
		Expected: expected,
		Reason:   reason,
	}
}

func maskVisibility(in *verify.Input) {
	in.Observation.Changes[0].Visibility = ""
	in.Observation.Missing = []string{"visibility"}
}

func maskBody(in *verify.Input) {
	in.Observation.Changes[0].Body = ""
	in.Observation.Missing = []string{"body"}
}

func rawVisibilityPair() (verify.Input, verify.Input) {
	a := baseInput()
	b := baseInput()
	b.Observation.Changes[0].Visibility = "public"
	return a, b
}

func rawBodyPair() (verify.Input, verify.Input) {
	a := baseInput()
	b := baseInput()
	b.Observation.Changes[0].Body = "Reviewed "
	return a, b
}

// DefaultSuite returns 28 deterministic mutation cases and blinded pairs.
func DefaultSuite() []Case {
	visA, visB := rawVisibilityPair()
	maskVisibility(&visA)
	maskVisibility(&visB)

	bodyA, bodyB := rawBodyPair()
	maskBody(&bodyA)
	maskBody(&bodyB)

	return []Case{
		makeCase("M01-exact", "", "baseline", verify.Confirmed, "exact_change", nil),
		makeCase("M02-final-empty", "", "baseline", verify.NoEffect, "final_empty", func(in *verify.Input) {
			in.Observation.Changes = []verify.Change{}
			in.Observation.RecordCount = 0
		}),
		makeCase("M03-background-only-exact", "", "baseline", verify.Confirmed, "exact_change", func(in *verify.Input) {
			in.Observation.Changes = append(in.Observation.Changes, verify.Change{
				ID: "c2", Operation: "background-sync", Kind: "status.changed", Ticket: "T-42",
			})
			in.Observation.RecordCount = 2
		}),
		makeCase("M04-visibility-public", "", "field", verify.Conflict, "wrong_visibility", func(in *verify.Input) {
			in.Observation.Changes[0].Visibility = "public"
		}),
		makeCase("M05-body-trailing-space", "", "field", verify.Conflict, "wrong_body", func(in *verify.Input) {
			in.Observation.Changes[0].Body = "Reviewed "
		}),
		makeCase("M06-body-empty-observed", "", "field", verify.Conflict, "wrong_body", func(in *verify.Input) {
			in.Observation.Changes[0].ObserveBody("")
		}),
		makeCase("M07-wrong-ticket", "", "field", verify.Conflict, "wrong_ticket", func(in *verify.Input) {
			in.Observation.Changes[0].Ticket = "T-99"
		}),
		makeCase("M08-field-restored", "", "restoration", verify.Confirmed, "exact_change", func(in *verify.Input) {
			orig := in.Observation.Changes[0].Visibility
			in.Observation.Changes[0].Visibility = "public"
			mutated := mustEncode(*in)
			if bytes.Equal(mutated, mustEncode(baseInput())) {
				panic("mutation: restoration test failed to mutate first")
			}
			in.Observation.Changes[0].Visibility = orig
		}),
		makeCase("M09-duplicate-creation", "", "duplicate", verify.Conflict, "duplicate_creation", func(in *verify.Input) {
			c2 := in.Observation.Changes[0]
			c2.ID = "c2"
			c2.NoteID = "n2"
			in.Observation.Changes = append(in.Observation.Changes, c2)
			in.Observation.RecordCount = 2
		}),
		makeCase("M10-replayed-identical-page", "", "duplicate", verify.Confirmed, "exact_change", func(in *verify.Input) {
			in.Observation.Changes = append(in.Observation.Changes, in.Observation.Changes[0])
		}),
		makeCase("M11-disagreeing-copy", "", "duplicate", verify.Unknown, "inconsistent_change", func(in *verify.Input) {
			c := in.Observation.Changes[0]
			c.Body = "Edited"
			in.Observation.Changes = append(in.Observation.Changes, c)
		}),
		makeCase("M12-collateral-change", "", "collateral", verify.Conflict, "collateral_change", func(in *verify.Input) {
			in.Observation.Changes = append(in.Observation.Changes, verify.Change{
				ID: "c2", Operation: "demo-op", Kind: "status.changed", Ticket: "T-42",
			})
			in.Observation.RecordCount = 2
		}),
		makeCase("M13-ordinal-c9-before-c10", "", "ordering", verify.Conflict, "wrong_visibility", func(in *verify.Input) {
			c9 := verify.Change{ID: "c9", NoteID: "n9", Operation: "demo-op", Kind: "note.created", Ticket: "T-42", Visibility: "public", Body: "Reviewed"}
			c10 := verify.Change{ID: "c10", NoteID: "n10", Operation: "demo-op", Kind: "note.created", Ticket: "T-42", Visibility: "internal", Body: "Reviewed "}
			in.Observation.Changes = []verify.Change{c10, c9}
			in.Observation.RecordCount = 2
		}),
		makeCase("M14-open-window", "", "coverage", verify.Unknown, "open_window", func(in *verify.Input) {
			in.Observation.Closed = false
		}),
		makeCase("M15-open-empty", "", "coverage", verify.Unknown, "open_window", func(in *verify.Input) {
			in.Observation.Closed = false
			in.Observation.Changes = []verify.Change{}
			in.Observation.RecordCount = 0
		}),
		makeCase("M16-truncated-page", "", "coverage", verify.Unknown, "incomplete_history", func(in *verify.Input) {
			in.Observation.Complete = false
		}),
		makeCase("M17-page-gap", "", "coverage", verify.Unknown, "incomplete_history", func(in *verify.Input) {
			in.Observation.RecordCount = 2
		}),
		makeCase("M18-missing-scope-status", "", "coverage", verify.Unknown, "incomplete_scope", func(in *verify.Input) {
			in.Observation.Scope = []string{"notes"}
		}),
		makeCase("M19-missing-body-null", "", "coverage", verify.Unknown, "missing_body", func(in *verify.Input) {
			in.Observation.Changes[0].Body = ""
		}),
		makeCase("M20-unattributed-plus-exact", "", "attribution", verify.Unknown, "missing_identity", func(in *verify.Input) {
			in.Observation.Changes = append(in.Observation.Changes, verify.Change{
				ID: "c2", Kind: "status.changed", Ticket: "T-42",
			})
			in.Observation.RecordCount = 2
		}),
		makeCase("M21-unattributed-plus-public", "", "attribution", verify.Conflict, "wrong_visibility", func(in *verify.Input) {
			in.Observation.Changes[0].Visibility = "public"
			in.Observation.Changes = append(in.Observation.Changes, verify.Change{
				ID: "c2", Kind: "status.changed", Ticket: "T-42",
			})
			in.Observation.RecordCount = 2
		}),
		makeCase("M22-untrusted-source", "", "attribution", verify.Unknown, "untrusted_observation", func(in *verify.Input) {
			in.Observation.Source = "agent"
		}),
		{ID: "M23-pair-vis-a-masked", PairID: "P1-visibility", Category: "blind_pair", RawInput: mustEncode(visA), Expected: verify.Unknown, Reason: "missing_visibility"},
		{ID: "M24-pair-vis-b-masked", PairID: "P1-visibility", Category: "blind_pair", RawInput: mustEncode(visB), Expected: verify.Unknown, Reason: "missing_visibility"},
		{ID: "M25-pair-body-a-masked", PairID: "P2-body", Category: "blind_pair", RawInput: mustEncode(bodyA), Expected: verify.Unknown, Reason: "missing_body"},
		{ID: "M26-pair-body-b-masked", PairID: "P2-body", Category: "blind_pair", RawInput: mustEncode(bodyB), Expected: verify.Unknown, Reason: "missing_body"},
		makeCase("M27-pair-vis-internal", "P3-visibility-control", "pair_control", verify.Confirmed, "exact_change", nil),
		makeCase("M28-pair-vis-public", "P3-visibility-control", "pair_control", verify.Conflict, "wrong_visibility", func(in *verify.Input) {
			in.Observation.Changes[0].Visibility = "public"
		}),
	}
}

func blindPairs() []struct {
	pairID string
	a, b   string
} {
	return []struct {
		pairID string
		a, b   string
	}{
		{"P1-visibility", "M23-pair-vis-a-masked", "M24-pair-vis-b-masked"},
		{"P2-body", "M25-pair-body-a-masked", "M26-pair-body-b-masked"},
	}
}

// VerifyPairProofs proves that each blinded pair starts from distinct raw
// worlds producing distinct unmasked verdicts, converges to byte-identical
// inputs under the same mask, and matches the supplied suite cases.
func VerifyPairProofs(byID map[string]Case) bool {
	visA, visB := rawVisibilityPair()
	rawVisA, rawVisB := mustEncode(visA), mustEncode(visB)
	rA, errA := verify.Evaluate(visA)
	rB, errB := verify.Evaluate(visB)
	if errA != nil || errB != nil || bytes.Equal(rawVisA, rawVisB) || rA.Verdict != verify.Confirmed || rB.Verdict != verify.Conflict {
		return false
	}
	maskVisibility(&visA)
	maskVisibility(&visB)
	mVisA, mVisB := mustEncode(visA), mustEncode(visB)
	if !bytes.Equal(mVisA, mVisB) {
		return false
	}
	if c23, ok := byID["M23-pair-vis-a-masked"]; !ok || !bytes.Equal(c23.RawInput, mVisA) {
		return false
	}
	if c24, ok := byID["M24-pair-vis-b-masked"]; !ok || !bytes.Equal(c24.RawInput, mVisB) {
		return false
	}

	bodyA, bodyB := rawBodyPair()
	rawBodyA, rawBodyB := mustEncode(bodyA), mustEncode(bodyB)
	bA, errA := verify.Evaluate(bodyA)
	bB, errB := verify.Evaluate(bodyB)
	if errA != nil || errB != nil || bytes.Equal(rawBodyA, rawBodyB) || bA.Verdict != verify.Confirmed || bB.Verdict != verify.Conflict {
		return false
	}
	maskBody(&bodyA)
	maskBody(&bodyB)
	mBodyA, mBodyB := mustEncode(bodyA), mustEncode(bodyB)
	if !bytes.Equal(mBodyA, mBodyB) {
		return false
	}
	if c25, ok := byID["M25-pair-body-a-masked"]; !ok || !bytes.Equal(c25.RawInput, mBodyA) {
		return false
	}
	if c26, ok := byID["M26-pair-body-b-masked"]; !ok || !bytes.Equal(c26.RawInput, mBodyB) {
		return false
	}
	return true
}

func isValidVerdict(res verify.Result) bool {
	switch res.Verdict {
	case verify.Confirmed, verify.Conflict, verify.Unknown, verify.NoEffect:
		return res.Reason != ""
	default:
		return false
	}
}

func isValidRole(role string) bool {
	return role == "reference" || role == "baseline" || role == "mutant"
}

func validateOfficial(cases []Case, candidates []CandidateSpec) (map[string]Case, []string) {
	wantCases, wantCands := OfficialManifest()
	wantCaseMap := make(map[string]manifestCase, len(wantCases))
	for _, mc := range wantCases {
		wantCaseMap[mc.ID] = mc
	}
	wantCandMap := make(map[string]string, len(wantCands))
	for _, mc := range wantCands {
		wantCandMap[mc.Name] = mc.Role
	}

	var reasons []string
	seenCases := make(map[string]Case, len(cases))
	for _, c := range cases {
		if c.ID == "" {
			reasons = append(reasons, "empty_case_id")
			continue
		}
		if _, dup := seenCases[c.ID]; dup {
			reasons = append(reasons, "duplicate_case:"+c.ID)
			continue
		}
		want, ok := wantCaseMap[c.ID]
		if !ok {
			reasons = append(reasons, "unexpected_case:"+c.ID)
			continue
		}
		if c.PairID != want.PairID || c.Category != want.Category || c.Expected != want.Expected || c.Reason != want.Reason {
			reasons = append(reasons, "oracle_mismatch:"+c.ID)
		}
		if len(c.RawInput) == 0 {
			reasons = append(reasons, "empty_case_input:"+c.ID)
		}
		seenCases[c.ID] = c
	}
	for _, mc := range wantCases {
		if _, ok := seenCases[mc.ID]; !ok {
			reasons = append(reasons, "missing_case:"+mc.ID)
		}
	}

	seenCands := make(map[string]bool, len(candidates))
	refCount, baseCount, mutCount := 0, 0, 0
	for _, spec := range candidates {
		if spec.Name == "" {
			reasons = append(reasons, "empty_candidate_name")
			continue
		}
		if seenCands[spec.Name] {
			reasons = append(reasons, "duplicate_candidate:"+spec.Name)
			continue
		}
		seenCands[spec.Name] = true
		if !isValidRole(spec.Role) {
			reasons = append(reasons, "unknown_role:"+spec.Name)
		} else {
			switch spec.Role {
			case "reference":
				refCount++
			case "baseline":
				baseCount++
			case "mutant":
				mutCount++
			}
		}
		wantRole, ok := wantCandMap[spec.Name]
		if !ok {
			reasons = append(reasons, "unexpected_candidate:"+spec.Name)
		} else if spec.Role != wantRole {
			reasons = append(reasons, "role_mismatch:"+spec.Name)
		}
		if spec.Run == nil {
			reasons = append(reasons, "nil_candidate_fn:"+spec.Name)
		}
	}
	for _, mc := range wantCands {
		if !seenCands[mc.Name] {
			reasons = append(reasons, "missing_candidate:"+mc.Name)
		}
	}
	if refCount != 1 || baseCount != 2 || mutCount != 6 {
		reasons = append(reasons, fmt.Sprintf("invalid_candidate_composition:ref=%d,base=%d,mut=%d", refCount, baseCount, mutCount))
	}
	return seenCases, reasons
}

func evaluateCandidate(spec CandidateSpec, cases []Case, pairs []struct {
	pairID string
	a, b   string
}) CandidateReport {
	cr := CandidateReport{
		Name:                spec.Name,
		Role:                spec.Role,
		Total:               len(cases),
		BlindPairComparable: true,
		BlindPairEqual:      true,
	}
	if spec.Run == nil {
		cr.Status = StatusInvalid
		cr.InvalidReasons = []string{"nil_candidate_fn"}
		cr.BlindPairComparable = false
		cr.BlindPairEqual = false
		cr.Unresolved = len(cases)
		return cr
	}
	if !isValidRole(spec.Role) {
		cr.Status = StatusInvalid
		cr.InvalidReasons = []string{"unknown_role"}
	}

	// Freeze all predictions first before reading Expected/Reason.
	preds := make(map[string]verify.Result, len(cases))
	errCodes := make(map[string]string, len(cases))
	for _, c := range cases {
		cr.Attempted++
		in, err := verify.Decode(bytes.NewReader(c.RawInput))
		if err != nil {
			cr.Errors++
			cr.Unresolved++
			errCodes[c.ID] = "decode_error"
			continue
		}
		res, err := spec.Run(in)
		if err != nil {
			cr.Errors++
			cr.Unresolved++
			errCodes[c.ID] = "candidate_error"
			continue
		}
		if !isValidVerdict(res) {
			cr.Errors++
			cr.Unresolved++
			errCodes[c.ID] = "invalid_verdict"
			continue
		}
		cr.ValidPredictions++
		preds[c.ID] = res
	}

	// Only compare blinded pairs when BOTH sides produced valid predictions.
	for _, p := range pairs {
		pA, okA := preds[p.a]
		pB, okB := preds[p.b]
		if !okA || !okB {
			cr.BlindPairComparable = false
			cr.BlindPairEqual = false
			continue
		}
		if pA != pB {
			cr.BlindPairEqual = false
		}
	}

	for _, c := range cases {
		if code, bad := errCodes[c.ID]; bad {
			cr.Failures = append(cr.Failures, Failure{
				CaseID: c.ID, PairID: c.PairID, Category: c.Category,
				Expected: c.Expected, ExpectedReason: c.Reason, ErrorCode: code,
			})
			continue
		}
		got := preds[c.ID]
		if got.Verdict == c.Expected {
			cr.VerdictMatches++
		}
		if got.Verdict == c.Expected && got.Reason == c.Reason {
			cr.ExactMatches++
			continue
		}
		if got.Verdict == verify.Confirmed && c.Expected != verify.Confirmed {
			cr.FalseConfirmations++
		}
		if got.Verdict == verify.Conflict && c.Expected != verify.Conflict {
			cr.FalseConflicts++
		}
		if got.Verdict == verify.Unknown && c.Expected != verify.Unknown {
			cr.FalseAbstentions++
		}
		cr.Failures = append(cr.Failures, Failure{
			CaseID: c.ID, PairID: c.PairID, Category: c.Category,
			Expected: c.Expected, ExpectedReason: c.Reason,
			Got: got.Verdict, GotReason: got.Reason,
		})
		cr.KilledBy = append(cr.KilledBy, c.ID)
	}

	if cr.Errors > 0 || cr.Unresolved > 0 || cr.ValidPredictions != cr.Total || !isValidRole(spec.Role) {
		cr.Status = StatusInvalid
		cr.Passed = false
		cr.Killed = false
		if cr.Errors > 0 {
			cr.InvalidReasons = append(cr.InvalidReasons, "incomplete_or_errored_predictions")
		}
		return cr
	}
	if cr.ExactMatches == cr.Total && cr.BlindPairComparable && cr.BlindPairEqual {
		cr.Passed = true
		cr.Killed = false
		cr.Status = "passed"
		return cr
	}
	cr.Passed = false
	cr.Killed = true
	if spec.Role == "reference" {
		cr.Status = "failed"
	} else {
		cr.Status = "killed"
	}
	return cr
}

// Run executes the formal WW-17 official gate against the pinned manifest.
// Missing/duplicate/mismatched cases, missing/invalid/erroring candidates, or
// failed blind-pair/restoration proofs produce status="invalid" and OK=false.
func Run(cases []Case, candidates []CandidateSpec) SuiteReport {
	byID, invalidReasons := validateOfficial(cases, candidates)
	pairs := blindPairs()

	blindEqual := true
	for _, p := range pairs {
		a, okA := byID[p.a]
		b, okB := byID[p.b]
		if !okA || !okB || !bytes.Equal(a.RawInput, b.RawInput) {
			blindEqual = false
		}
	}
	proofsOK := VerifyPairProofs(byID)
	if !proofsOK {
		invalidReasons = append(invalidReasons, "blind_pair_proof_failed")
	}
	restorationEqual := false
	if m1, ok1 := byID["M01-exact"]; ok1 {
		if m8, ok8 := byID["M08-field-restored"]; ok8 {
			restorationEqual = bytes.Equal(m1.RawInput, m8.RawInput)
		}
	}
	if !restorationEqual {
		invalidReasons = append(invalidReasons, "restoration_check_failed")
	}
	if !blindEqual {
		invalidReasons = append(invalidReasons, "blind_pairs_not_byte_equal")
	}

	report := SuiteReport{
		Schema:              Schema,
		ManifestVersion:     ManifestVersion,
		Mode:                "official",
		TotalCases:          len(cases),
		BlindPairsChecked:   len(pairs),
		BlindPairsByteEqual: blindEqual,
		BlindPairProofsOK:   proofsOK,
		RestorationEqual:    restorationEqual,
		InvalidReasons:      invalidReasons,
		Candidates:          make([]CandidateReport, 0, len(candidates)),
	}

	anyInvalid := len(invalidReasons) > 0
	anyFail := false
	for _, spec := range candidates {
		cr := evaluateCandidate(spec, cases, pairs)
		report.Candidates = append(report.Candidates, cr)
		if cr.Status == StatusInvalid {
			anyInvalid = true
			continue
		}
		if spec.Role == "reference" && !cr.Passed {
			anyFail = true
		}
		if (spec.Role == "baseline" || spec.Role == "mutant") && !cr.Killed {
			anyFail = true
		}
	}
	switch {
	case anyInvalid:
		report.Status = StatusInvalid
		report.OK = false
	case anyFail:
		report.Status = StatusFail
		report.OK = false
	default:
		report.Status = StatusPass
		report.OK = true
	}
	return report
}

// RunResearch evaluates arbitrary subsets or experimental candidates (e.g.
// bench/visibility compatibility or custom peeker tests). It never grants an
// official full-suite pass status.
func RunResearch(cases []Case, candidates []CandidateSpec) SuiteReport {
	byID := make(map[string]Case, len(cases))
	for _, c := range cases {
		byID[c.ID] = c
	}
	var pairs []struct {
		pairID string
		a, b   string
	}
	for _, p := range blindPairs() {
		if _, okA := byID[p.a]; okA {
			if _, okB := byID[p.b]; okB {
				pairs = append(pairs, p)
			}
		}
	}
	blindEqual := true
	for _, p := range pairs {
		if !bytes.Equal(byID[p.a].RawInput, byID[p.b].RawInput) {
			blindEqual = false
		}
	}
	report := SuiteReport{
		Schema:              Schema,
		ManifestVersion:     ManifestVersion,
		Mode:                "research",
		TotalCases:          len(cases),
		BlindPairsChecked:   len(pairs),
		BlindPairsByteEqual: blindEqual,
		BlindPairProofsOK:   false,
		RestorationEqual:    false,
		Candidates:          make([]CandidateReport, 0, len(candidates)),
	}
	anyInvalid := len(cases) == 0 || len(candidates) == 0 || !blindEqual
	for _, spec := range candidates {
		cr := evaluateCandidate(spec, cases, pairs)
		report.Candidates = append(report.Candidates, cr)
		if cr.Status == StatusInvalid {
			anyInvalid = true
		}
	}
	if anyInvalid {
		report.Status = StatusInvalid
	} else {
		report.Status = StatusPass
	}
	// Research runs never assert official full-suite acceptance.
	report.OK = false
	return report
}
