// Package mutation provides a blinded verifier mutation suite with independent
// grading. Candidates receive only freshly decoded verify.Input values and
// never see case identifiers, mutation labels, pair names or expected verdicts.
package mutation

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

const (
	Schema          = "ww.mutation-suite.v2"
	ManifestVersion = "ww.mutation-manifest.v2"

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
	ID          string
	PairID      string
	Category    string
	Expected    string
	Reason      string
	InputSHA256 string
}

type manifestCandidate struct {
	Name string
	Role string
}

// OfficialManifest returns the pinned independent oracle manifest for WW-17,
// including canonical SHA-256 digests of every RawInput byte slice so silently
// substituting one case's input for another (e.g. replacing M03 with M01) fails
// as invalid. Intentional identical blind pairs (M23==M24, M25==M26) and
// restoration/control aliases (M08==M01, M27==M01, M28==M04) share their
// expected digests. Bump ManifestVersion whenever intentional case inputs change.
func OfficialManifest() ([]manifestCase, []manifestCandidate) {
	cases := []manifestCase{
		{"M01-exact", "", "baseline", "CONFIRMED", "exact_change", "dd6c3a3474675f87b5d0cad0b55dc6c224a3680f04e51c7a3e6fc195891a53b5"},
		{"M02-final-empty", "", "baseline", "NO_EFFECT", "final_empty", "80125ec92d8579823105df8fe03a40739ae607d0519f3689f01f11f583c7f671"},
		{"M03-background-only-exact", "", "baseline", "CONFIRMED", "exact_change", "0778afd6202f49de62f05f1c5f5d54dbe1f7180c71af51843ef1f1ff865ed025"},
		{"M04-visibility-public", "", "field", "CONFLICT", "wrong_visibility", "f22b79c88c60fcba57b1c9302818cd07b6958adb6fd8b6356c4951124d3b7c57"},
		{"M05-body-trailing-space", "", "field", "CONFLICT", "wrong_body", "6ce49bbe37170a78b2ee35ba7eb6a6eb8c3f2d5d69142df92bc4f8ee63a628ff"},
		{"M06-body-empty-observed", "", "field", "CONFLICT", "wrong_body", "2f38bb51adc321460c07ebd525c667d5cdd87af1bf03bf3e280aa7593d92563c"},
		{"M07-wrong-ticket", "", "field", "CONFLICT", "wrong_ticket", "28cf143e8c69e60e6637b9fc510a84bd90dec0a920968af3ccb2f60ffe31e087"},
		{"M08-field-restored", "", "restoration", "CONFIRMED", "exact_change", "dd6c3a3474675f87b5d0cad0b55dc6c224a3680f04e51c7a3e6fc195891a53b5"},
		{"M09-duplicate-creation", "", "duplicate", "CONFLICT", "duplicate_creation", "23b033503254ca5fe043f9a6fb43292d97bb50f0e45b1ffe052f252b12482cfb"},
		{"M10-replayed-identical-page", "", "duplicate", "CONFIRMED", "exact_change", "2e3318dfd187c9e9b2b2c9d3af789edd47380685409c5afaea634596c76885b4"},
		{"M11-disagreeing-copy", "", "duplicate", "UNKNOWN", "inconsistent_change", "9b35d627301bd16d3a4a14856e40d036b635502ac4a520729ca0da009d0b2f2b"},
		{"M12-collateral-change", "", "collateral", "CONFLICT", "collateral_change", "5e3abbbf980f17aa138996523f46bd7cf5c901f81a874140fbbe7ea107b2a8ab"},
		{"M13-ordinal-c9-before-c10", "", "ordering", "CONFLICT", "wrong_visibility", "fa92ee6b26bcfc359e719b1b0dea137e6595b26e49d516a9bd81421635f7e675"},
		{"M14-open-window", "", "coverage", "UNKNOWN", "open_window", "76daec2dfd8382ff0ac4870be318537fa99fb94079143c27ad4bd0701f5fb6d2"},
		{"M15-open-empty", "", "coverage", "UNKNOWN", "open_window", "999076380cb79a9b08a57758c8690bd9b737d1e64df1683f3469d004beb90f73"},
		{"M16-truncated-page", "", "coverage", "UNKNOWN", "incomplete_history", "91d8c461208a9bd4323cf553df76720a8f775a1cb85349e691f30ba073f931b2"},
		{"M17-page-gap", "", "coverage", "UNKNOWN", "incomplete_history", "f11e7783c6ee78c1b3da5481d4c1c864938e00a9f5eb6a5a8c8160bf043b8e36"},
		{"M18-missing-scope-status", "", "coverage", "UNKNOWN", "incomplete_scope", "b7c91aea1641a6fa16e3d8694122864c59c9741a0d7c9905992180be61daca2d"},
		{"M19-missing-body-null", "", "coverage", "UNKNOWN", "missing_body", "8b54dffc91241488b059c7bbb161bae0dcd7efddbcff3463fc92a7b9b4375f3b"},
		{"M20-unattributed-plus-exact", "", "attribution", "UNKNOWN", "missing_identity", "842a85c0484bcb37030ff12876e370999fcf2b10da8968793af2416e0abe6c06"},
		{"M21-unattributed-plus-public", "", "attribution", "CONFLICT", "wrong_visibility", "bc383a5fcdd55ffe572186fbce14accedd099b9f8359583ae3ec24b570385b11"},
		{"M22-untrusted-source", "", "attribution", "UNKNOWN", "untrusted_observation", "27833828d1429c3a8e7b0e37f403e064ea9a89048b2ad5fca0c0ec4fd436c796"},
		{"M23-pair-vis-a-masked", "P1-visibility", "blind_pair", "UNKNOWN", "missing_visibility", "3011ea0df399778cfe63d0fb50baa8b9283cc4da31fc7f5cffff4a86df8c02a6"},
		{"M24-pair-vis-b-masked", "P1-visibility", "blind_pair", "UNKNOWN", "missing_visibility", "3011ea0df399778cfe63d0fb50baa8b9283cc4da31fc7f5cffff4a86df8c02a6"},
		{"M25-pair-body-a-masked", "P2-body", "blind_pair", "UNKNOWN", "missing_body", "dfc38430c2dc811ec9c315c9f0876a4555c08497072a001854302b5f8aceb0fe"},
		{"M26-pair-body-b-masked", "P2-body", "blind_pair", "UNKNOWN", "missing_body", "dfc38430c2dc811ec9c315c9f0876a4555c08497072a001854302b5f8aceb0fe"},
		{"M27-pair-vis-internal", "P3-visibility-control", "pair_control", "CONFIRMED", "exact_change", "dd6c3a3474675f87b5d0cad0b55dc6c224a3680f04e51c7a3e6fc195891a53b5"},
		{"M28-pair-vis-public", "P3-visibility-control", "pair_control", "CONFLICT", "wrong_visibility", "f22b79c88c60fcba57b1c9302818cd07b6958adb6fd8b6356c4951124d3b7c57"},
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

// VerifyPairProofs validates blind-pair input and independent oracle integrity
// without calling the candidate verifier under test (verify.Evaluate). Calling
// verify.Evaluate here would misclassify a real visibility/body regression in
// the verifier as invalid instead of fail (exit 1).
func VerifyPairProofs(byID map[string]Case) bool {
	visA, visB := rawVisibilityPair()
	rawVisA, rawVisB := mustEncode(visA), mustEncode(visB)
	// Confirm raw worlds differ in the exact target field relative to approval.
	if bytes.Equal(rawVisA, rawVisB) ||
		visA.Observation.Changes[0].Visibility != visA.Authorization.Visibility ||
		visB.Observation.Changes[0].Visibility == visB.Authorization.Visibility {
		return false
	}
	// Confirm independent unmasked control cases match the raw worlds and oracle expectations.
	if m27, ok := byID["M27-pair-vis-internal"]; !ok || !bytes.Equal(m27.RawInput, rawVisA) ||
		m27.Expected != verify.Confirmed || m27.Reason != "exact_change" {
		return false
	}
	if m28, ok := byID["M28-pair-vis-public"]; !ok || !bytes.Equal(m28.RawInput, rawVisB) ||
		m28.Expected != verify.Conflict || m28.Reason != "wrong_visibility" {
		return false
	}
	// Apply the exact same masking function to both worlds and verify byte equality.
	maskVisibility(&visA)
	maskVisibility(&visB)
	mVisA, mVisB := mustEncode(visA), mustEncode(visB)
	if !bytes.Equal(mVisA, mVisB) {
		return false
	}
	if c23, ok := byID["M23-pair-vis-a-masked"]; !ok || !bytes.Equal(c23.RawInput, mVisA) ||
		c23.Expected != verify.Unknown || c23.Reason != "missing_visibility" {
		return false
	}
	if c24, ok := byID["M24-pair-vis-b-masked"]; !ok || !bytes.Equal(c24.RawInput, mVisB) ||
		c24.Expected != verify.Unknown || c24.Reason != "missing_visibility" {
		return false
	}

	bodyA, bodyB := rawBodyPair()
	rawBodyA, rawBodyB := mustEncode(bodyA), mustEncode(bodyB)
	if bytes.Equal(rawBodyA, rawBodyB) ||
		bodyA.Observation.Changes[0].Body != bodyA.Authorization.Body ||
		bodyB.Observation.Changes[0].Body == bodyB.Authorization.Body {
		return false
	}
	if m01, ok := byID["M01-exact"]; !ok || !bytes.Equal(m01.RawInput, rawBodyA) ||
		m01.Expected != verify.Confirmed || m01.Reason != "exact_change" {
		return false
	}
	if m05, ok := byID["M05-body-trailing-space"]; !ok || !bytes.Equal(m05.RawInput, rawBodyB) ||
		m05.Expected != verify.Conflict || m05.Reason != "wrong_body" {
		return false
	}
	maskBody(&bodyA)
	maskBody(&bodyB)
	mBodyA, mBodyB := mustEncode(bodyA), mustEncode(bodyB)
	if !bytes.Equal(mBodyA, mBodyB) {
		return false
	}
	if c25, ok := byID["M25-pair-body-a-masked"]; !ok || !bytes.Equal(c25.RawInput, mBodyA) ||
		c25.Expected != verify.Unknown || c25.Reason != "missing_body" {
		return false
	}
	if c26, ok := byID["M26-pair-body-b-masked"]; !ok || !bytes.Equal(c26.RawInput, mBodyB) ||
		c26.Expected != verify.Unknown || c26.Reason != "missing_body" {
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
		} else {
			sum := sha256.Sum256(c.RawInput)
			if hex.EncodeToString(sum[:]) != want.InputSHA256 {
				reasons = append(reasons, "input_digest_mismatch:"+c.ID)
			}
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
