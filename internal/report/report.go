// Package report turns a single ww.mutation-suite.v2 evaluation into consistent
// versioned JSON, JUnit XML, and redacted GitHub Actions Markdown summaries
// with strict 3-state exit codes (0 pass, 1 regression/fail, 2 invalid).
package report

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"writewitness.local/ww/internal/mutation"
)

const (
	Schema          = "ww.pr-report.v1"
	ExitPass        = 0
	ExitFail        = 1
	ExitInvalid     = 2
	DefaultOutDir   = "artifacts/verify-report"
	DefaultSource   = "local-workspace"
	DefaultRevision = "local-uncommitted"
)

var (
	ErrUnsafeOutput = errors.New("report output rejected by redaction guard")
	revisionPattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,64}$`)
	sourcePattern   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	safeIDPattern   = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,96}$`)
	reasonPattern   = regexp.MustCompile(`^[A-Za-z0-9_.:=,/-]{1,128}$`)
	absPathPattern  = regexp.MustCompile(`(?:^|[\s"'(=:])/(?:Users|home|var/folders|tmp|root)/[^\s"'<>]+`)
	secretPatterns  = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:password|passwd|csrfToken|ww_session|authorization|enrollment[-_]?token|api[-_]?key)\s*[:=]`),
		regexp.MustCompile(`(?i)\bWW_(?:DB_PASSWORD|DEMO_[A-Z_]*PASS|SECRET[A-Z_]*)\s*=`),
		regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._-]{8,}`),
	}
)

type Meta struct {
	Source   string
	Revision string
}

type FailureBreakdown struct {
	VerdictErrors    int `json:"verdictErrors"`
	ReasonOnlyErrors int `json:"reasonOnlyErrors"`
	InvalidExecs     int `json:"invalidExecutions"`
}

type CandidateSummary struct {
	Name                string           `json:"name"`
	Role                string           `json:"role"`
	Status              string           `json:"status"`
	Passed              bool             `json:"passed"`
	Killed              bool             `json:"killed"`
	ExpectedKilled      bool             `json:"expectedKilled"`
	Attempted           int              `json:"attempted"`
	ValidPredictions    int              `json:"validPredictions"`
	Errors              int              `json:"errors"`
	Unresolved          int              `json:"unresolved"`
	VerdictMatches      int              `json:"verdictMatches"`
	ExactMatches        int              `json:"exactMatches"`
	VerdictRate         string           `json:"verdictRate"`
	ExactRate           string           `json:"exactRate"`
	FalseConfirmations  int              `json:"falseConfirmations"`
	FalseConflicts      int              `json:"falseConflicts"`
	FalseAbstentions    int              `json:"falseAbstentions"`
	BlindPairComparable bool             `json:"blindPairComparable"`
	BlindPairEqual      bool             `json:"blindPairEqual"`
	Breakdown           FailureBreakdown `json:"failureBreakdown"`
	KilledBy            []string         `json:"killedBy,omitempty"`
	InvalidReasons      []string         `json:"invalidReasons,omitempty"`
}

type MinimalFailure struct {
	Candidate      string `json:"candidate"`
	Role           string `json:"role"`
	CaseID         string `json:"caseId"`
	PairID         string `json:"pairId,omitempty"`
	Category       string `json:"category"`
	Kind           string `json:"kind"` // "verdict_error" | "reason_only" | "invalid_execution"
	Expected       string `json:"expected"`
	ExpectedReason string `json:"expectedReason"`
	Got            string `json:"got,omitempty"`
	GotReason      string `json:"gotReason,omitempty"`
	ErrorCode      string `json:"errorCode,omitempty"`
	ReproCommand   string `json:"reproCommand"`
}

type Report struct {
	Schema              string             `json:"schema"`
	SuiteSchema         string             `json:"suiteSchema"`
	ManifestVersion     string             `json:"manifestVersion"`
	Mode                string             `json:"mode"`
	WorkloadType        string             `json:"workloadType"`
	ExecutionSource     string             `json:"executionSource"`
	Revision            string             `json:"revision"`
	Status              string             `json:"status"` // "pass" | "fail" | "invalid"
	OK                  bool               `json:"ok"`
	ExitCode            int                `json:"exitCode"`
	TotalCases          int                `json:"totalCases"`
	BlindPairsChecked   int                `json:"blindPairsChecked"`
	BlindPairsByteEqual bool               `json:"blindPairsByteEqual"`
	BlindPairProofsOK   bool               `json:"blindPairProofsOk"`
	RestorationEqual    bool               `json:"restorationEqual"`
	ReferenceRegressed  bool               `json:"referenceRegressed"`
	SurvivingControls   []string           `json:"survivingControls,omitempty"`
	InvalidReasons      []string           `json:"invalidReasons,omitempty"`
	Reference           []CandidateSummary `json:"reference"`
	Baselines           []CandidateSummary `json:"baselines"`
	Mutants             []CandidateSummary `json:"mutants"`
	MinimalFailingPairs []MinimalFailure   `json:"minimalFailingPairs,omitempty"`
	ReproCommands       []string           `json:"reproCommands"`
}

type Bundle struct {
	Report   Report
	JSON     []byte
	JUnit    []byte
	Markdown []byte
}

func formatRate(num, den int) string {
	if den <= 0 {
		return "N/A"
	}
	return fmt.Sprintf("%d/%d (%.1f%%)", num, den, float64(num)*100.0/float64(den))
}

func sanitizeToken(raw string, pat *regexp.Regexp, fallback string) (string, bool) {
	if raw == "" {
		return fallback, true
	}
	if absPathPattern.MatchString(raw) || containsSecretMarker(raw) || !pat.MatchString(raw) {
		return fallback, false
	}
	return raw, true
}

func containsSecretMarker(s string) bool {
	for _, re := range secretPatterns {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func mdEscape(s string) string {
	r := strings.NewReplacer(
		"|", "\\|",
		"`", "'",
		"\n", " ",
		"\r", " ",
		"<", "&lt;",
		">", "&gt;",
	)
	return r.Replace(s)
}

func safeStringOrReject(s string, pat *regexp.Regexp) (string, string) {
	if s == "" {
		return "", ""
	}
	if absPathPattern.MatchString(s) || containsSecretMarker(s) || !pat.MatchString(s) {
		return "redacted_invalid_token", "unsafe_report_field"
	}
	return s, ""
}

func reproForCase(caseID string) string {
	if strings.Contains(caseID, "visibility") || strings.Contains(caseID, "M23") || strings.Contains(caseID, "M24") || strings.Contains(caseID, "M28") {
		return "bin/ww mutate && bin/ww check < bench/visibility/inputs/input-04.json"
	}
	return "bin/ww mutate"
}

// Build validates a single SuiteReport and deterministically produces the
// unified JSON, JUnit XML, and redacted Markdown bundle. It never re-runs the
// mutation suite and never silently turns invalid/incomplete runs into pass.
func Build(suite mutation.SuiteReport, meta Meta) Bundle {
	src, srcOK := sanitizeToken(meta.Source, sourcePattern, DefaultSource)
	rev, revOK := sanitizeToken(meta.Revision, revisionPattern, DefaultRevision)

	rep := Report{
		Schema:              Schema,
		SuiteSchema:         suite.Schema,
		ManifestVersion:     suite.ManifestVersion,
		Mode:                suite.Mode,
		WorkloadType:        "synthetic/scripted",
		ExecutionSource:     src,
		Revision:            rev,
		TotalCases:          suite.TotalCases,
		BlindPairsChecked:   suite.BlindPairsChecked,
		BlindPairsByteEqual: suite.BlindPairsByteEqual,
		BlindPairProofsOK:   suite.BlindPairProofsOK,
		RestorationEqual:    suite.RestorationEqual,
		Reference:           []CandidateSummary{},
		Baselines:           []CandidateSummary{},
		Mutants:             []CandidateSummary{},
		ReproCommands: []string{
			"bin/ww mutate",
			"make verify-report",
			"bin/ww check < bench/visibility/inputs/input-04.json",
		},
	}

	var invalid []string
	if !srcOK {
		invalid = append(invalid, "invalid_execution_source")
	}
	if !revOK {
		invalid = append(invalid, "invalid_revision")
	}
	if suite.Schema != mutation.Schema {
		invalid = append(invalid, "incompatible_suite_schema")
	}
	if suite.ManifestVersion != mutation.ManifestVersion {
		invalid = append(invalid, "incompatible_manifest_version")
	}
	if suite.Mode != "official" {
		invalid = append(invalid, "non_official_mode")
	}
	if suite.TotalCases != 28 {
		invalid = append(invalid, "unexpected_total_cases")
	}
	if len(suite.Candidates) == 0 {
		invalid = append(invalid, "missing_candidates")
	}
	if !suite.BlindPairProofsOK || !suite.BlindPairsByteEqual || !suite.RestorationEqual {
		invalid = append(invalid, "suite_invariant_failed")
	}
	for _, r := range suite.InvalidReasons {
		tok, bad := safeStringOrReject(r, reasonPattern)
		if bad != "" {
			invalid = append(invalid, bad)
		} else {
			invalid = append(invalid, tok)
		}
	}

	refCount, baseCount, mutCount := 0, 0, 0
	for _, c := range suite.Candidates {
		name, badName := safeStringOrReject(c.Name, safeIDPattern)
		role, badRole := safeStringOrReject(c.Role, safeIDPattern)
		status, badStatus := safeStringOrReject(c.Status, safeIDPattern)
		if badName != "" {
			invalid = append(invalid, badName)
		}
		if badRole != "" {
			invalid = append(invalid, badRole)
		}
		if badStatus != "" {
			invalid = append(invalid, badStatus)
		}

		cs := CandidateSummary{
			Name:                name,
			Role:                role,
			Status:              status,
			Passed:              c.Passed,
			Killed:              c.Killed,
			ExpectedKilled:      role == "baseline" || role == "mutant",
			Attempted:           c.Attempted,
			ValidPredictions:    c.ValidPredictions,
			Errors:              c.Errors,
			Unresolved:          c.Unresolved,
			VerdictMatches:      c.VerdictMatches,
			ExactMatches:        c.ExactMatches,
			VerdictRate:         formatRate(c.VerdictMatches, c.ValidPredictions),
			ExactRate:           formatRate(c.ExactMatches, c.ValidPredictions),
			FalseConfirmations:  c.FalseConfirmations,
			FalseConflicts:      c.FalseConflicts,
			FalseAbstentions:    c.FalseAbstentions,
			BlindPairComparable: c.BlindPairComparable,
			BlindPairEqual:      c.BlindPairEqual,
		}
		for _, k := range c.KilledBy {
			tok, bad := safeStringOrReject(k, safeIDPattern)
			if bad != "" {
				invalid = append(invalid, bad)
			} else {
				cs.KilledBy = append(cs.KilledBy, tok)
			}
		}
		for _, r := range c.InvalidReasons {
			tok, bad := safeStringOrReject(r, reasonPattern)
			if bad != "" {
				invalid = append(invalid, bad)
			} else {
				cs.InvalidReasons = append(cs.InvalidReasons, tok)
			}
		}

		if c.Status == mutation.StatusInvalid || c.Errors > 0 || c.Unresolved > 0 || c.ValidPredictions == 0 || !c.BlindPairComparable {
			invalid = append(invalid, "invalid_candidate:"+name)
		}

		var pickedFailure *MinimalFailure
		for _, f := range c.Failures {
			cid, b1 := safeStringOrReject(f.CaseID, safeIDPattern)
			pid, b2 := safeStringOrReject(f.PairID, safeIDPattern)
			cat, b3 := safeStringOrReject(f.Category, safeIDPattern)
			exp, b4 := safeStringOrReject(f.Expected, safeIDPattern)
			expR, b5 := safeStringOrReject(f.ExpectedReason, safeIDPattern)
			got, b6 := safeStringOrReject(f.Got, safeIDPattern)
			gotR, b7 := safeStringOrReject(f.GotReason, safeIDPattern)
			errC, b8 := safeStringOrReject(f.ErrorCode, safeIDPattern)
			for _, bad := range []string{b1, b2, b3, b4, b5, b6, b7, b8} {
				if bad != "" {
					invalid = append(invalid, bad)
				}
			}

			kind := "verdict_error"
			switch {
			case errC != "":
				kind = "invalid_execution"
				cs.Breakdown.InvalidExecs++
			case got == exp && gotR != expR:
				kind = "reason_only"
				cs.Breakdown.ReasonOnlyErrors++
			default:
				cs.Breakdown.VerdictErrors++
			}
			// Keep the first failure for any reference regression or invalid candidate.
			if pickedFailure == nil && (role == "reference" || kind == "invalid_execution") {
				pickedFailure = &MinimalFailure{
					Candidate: name, Role: role, CaseID: cid, PairID: pid, Category: cat,
					Kind: kind, Expected: exp, ExpectedReason: expR, Got: got, GotReason: gotR,
					ErrorCode: errC, ReproCommand: reproForCase(cid),
				}
			}
		}
		if pickedFailure != nil {
			rep.MinimalFailingPairs = append(rep.MinimalFailingPairs, *pickedFailure)
		}

		switch role {
		case "reference":
			refCount++
			if c.Status == "passed" && c.Passed && c.ExactMatches == suite.TotalCases && c.Errors == 0 && c.Unresolved == 0 && c.BlindPairEqual {
				// Clean reference pass.
			} else if c.Status != mutation.StatusInvalid && c.Errors == 0 && c.Unresolved == 0 && c.ValidPredictions > 0 && c.BlindPairComparable {
				rep.ReferenceRegressed = true
			}
			rep.Reference = append(rep.Reference, cs)
		case "baseline":
			baseCount++
			if !c.Killed && c.Status != mutation.StatusInvalid && c.Errors == 0 && c.Unresolved == 0 && c.ValidPredictions > 0 {
				rep.SurvivingControls = append(rep.SurvivingControls, name)
			}
			rep.Baselines = append(rep.Baselines, cs)
		case "mutant":
			mutCount++
			if !c.Killed && c.Status != mutation.StatusInvalid && c.Errors == 0 && c.Unresolved == 0 && c.ValidPredictions > 0 {
				rep.SurvivingControls = append(rep.SurvivingControls, name)
			}
			rep.Mutants = append(rep.Mutants, cs)
		default:
			invalid = append(invalid, "unknown_role:"+name)
		}
	}

	if refCount != 1 || baseCount != 2 || mutCount != 6 {
		invalid = append(invalid, fmt.Sprintf("invalid_candidate_composition:ref=%d,base=%d,mut=%d", refCount, baseCount, mutCount))
	}

	// Deduplicate invalid reasons preserving order.
	seen := make(map[string]bool, len(invalid))
	for _, r := range invalid {
		if !seen[r] {
			seen[r] = true
			rep.InvalidReasons = append(rep.InvalidReasons, r)
		}
	}

	switch {
	case len(rep.InvalidReasons) > 0 || suite.Status == mutation.StatusInvalid:
		rep.Status = mutation.StatusInvalid
		rep.OK = false
		rep.ExitCode = ExitInvalid
	case rep.ReferenceRegressed || len(rep.SurvivingControls) > 0 || suite.Status == mutation.StatusFail || !suite.OK:
		rep.Status = mutation.StatusFail
		rep.OK = false
		rep.ExitCode = ExitFail
	default:
		rep.Status = mutation.StatusPass
		rep.OK = true
		rep.ExitCode = ExitPass
	}

	jsonBytes, _ := json.MarshalIndent(rep, "", "  ")
	jsonBytes = append(jsonBytes, '\n')
	junitBytes := renderJUnit(rep)
	mdBytes := renderMarkdown(rep)

	// Final safety gate across all three rendered artifacts.
	for _, blob := range [][]byte{jsonBytes, junitBytes, mdBytes} {
		s := string(blob)
		if absPathPattern.MatchString(s) || containsSecretMarker(s) {
			return safeFallbackBundle(src, rev, "unsafe_rendered_output")
		}
	}

	return Bundle{
		Report:   rep,
		JSON:     jsonBytes,
		JUnit:    junitBytes,
		Markdown: mdBytes,
	}
}

func safeFallbackBundle(src, rev, reason string) Bundle {
	rep := Report{
		Schema:          Schema,
		SuiteSchema:     mutation.Schema,
		ManifestVersion: mutation.ManifestVersion,
		Mode:            "official",
		WorkloadType:    "synthetic/scripted",
		ExecutionSource: src,
		Revision:        rev,
		Status:          mutation.StatusInvalid,
		OK:              false,
		ExitCode:        ExitInvalid,
		InvalidReasons:  []string{reason},
		Reference:       []CandidateSummary{},
		Baselines:       []CandidateSummary{},
		Mutants:         []CandidateSummary{},
		ReproCommands:   []string{"bin/ww mutate", "make verify-report"},
	}
	jb, _ := json.MarshalIndent(rep, "", "  ")
	jb = append(jb, '\n')
	return Bundle{
		Report:   rep,
		JSON:     jb,
		JUnit:    renderJUnit(rep),
		Markdown: []byte("## WriteWitness PR Regression Report\n\n- **Status:** `invalid` (exit `2`)\n- **Reason:** report output blocked by redaction guard\n- **Workload:** synthetic/scripted\n"),
	}
}

type junitSuites struct {
	XMLName xml.Name   `xml:"testsuites"`
	Name    string     `xml:"name,attr"`
	Tests   int        `xml:"tests,attr"`
	Fail    int        `xml:"failures,attr"`
	Errs    int        `xml:"errors,attr"`
	Suite   junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name  string      `xml:"name,attr"`
	Tests int         `xml:"tests,attr"`
	Fail  int         `xml:"failures,attr"`
	Errs  int         `xml:"errors,attr"`
	Cases []junitCase `xml:"testcase"`
}

type junitCase struct {
	ClassName string        `xml:"classname,attr"`
	Name      string        `xml:"name,attr"`
	Failure   *junitMessage `xml:"failure,omitempty"`
	Error     *junitMessage `xml:"error,omitempty"`
}

type junitMessage struct {
	Type    string `xml:"type,attr"`
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

func renderJUnit(rep Report) []byte {
	var cases []junitCase
	failures, errs := 0, 0

	// Suite-level manifest and invariant check.
	inv := junitCase{ClassName: "writewitness.mutation.gate", Name: "manifest-and-invariants"}
	if rep.Status == mutation.StatusInvalid && len(rep.InvalidReasons) > 0 {
		errs++
		inv.Error = &junitMessage{
			Type:    "invalid",
			Message: strings.Join(rep.InvalidReasons, ", "),
			Text:    fmt.Sprintf("schema=%s manifest=%s status=%s", rep.SuiteSchema, rep.ManifestVersion, rep.Status),
		}
	} else if !rep.BlindPairProofsOK || !rep.BlindPairsByteEqual || !rep.RestorationEqual {
		failures++
		inv.Failure = &junitMessage{
			Type:    "invariant_failure",
			Message: "blind-pair or restoration proof failed",
		}
	}
	cases = append(cases, inv)

	all := make([]CandidateSummary, 0, len(rep.Reference)+len(rep.Baselines)+len(rep.Mutants))
	all = append(all, rep.Reference...)
	all = append(all, rep.Baselines...)
	all = append(all, rep.Mutants...)
	for _, c := range all {
		tc := junitCase{ClassName: "writewitness.mutation." + c.Role, Name: c.Name}
		switch {
		case c.Status == mutation.StatusInvalid || c.Errors > 0 || c.Unresolved > 0 || c.ValidPredictions == 0 || !c.BlindPairComparable:
			errs++
			tc.Error = &junitMessage{
				Type:    "invalid_execution",
				Message: fmt.Sprintf("attempted=%d valid=%d errors=%d unresolved=%d", c.Attempted, c.ValidPredictions, c.Errors, c.Unresolved),
				Text:    strings.Join(c.InvalidReasons, ", "),
			}
		case c.Role == "reference" && !c.Passed:
			failures++
			tc.Failure = &junitMessage{
				Type:    "reference_regression",
				Message: fmt.Sprintf("exact=%s verdict=%s fc=%d fconf=%d fabst=%d", c.ExactRate, c.VerdictRate, c.FalseConfirmations, c.FalseConflicts, c.FalseAbstentions),
			}
		case c.ExpectedKilled && !c.Killed:
			failures++
			tc.Failure = &junitMessage{
				Type:    "surviving_control",
				Message: fmt.Sprintf("expected killed control survived: exact=%s verdict=%s", c.ExactRate, c.VerdictRate),
			}
		}
		cases = append(cases, tc)
	}

	doc := junitSuites{
		Name:  "WriteWitness WW-19",
		Tests: len(cases),
		Fail:  failures,
		Errs:  errs,
		Suite: junitSuite{
			Name:  "writewitness.mutation",
			Tests: len(cases),
			Fail:  failures,
			Errs:  errs,
			Cases: cases,
		},
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	_ = enc.Encode(doc)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func writeCandidateTable(b *strings.Builder, heading string, rows []CandidateSummary) {
	b.WriteString("### " + heading + "\n\n")
	if len(rows) == 0 {
		b.WriteString("_None recorded._\n\n")
		return
	}
	b.WriteString("| Candidate | Status | Valid / Attempted | Verdict match | Exact match | FC | FConf | FAbst | Breakdown (V/R/Inv) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---|\n")
	for _, c := range rows {
		fmt.Fprintf(b, "| `%s` | `%s` | %d/%d | %s | %s | %d | %d | %d | %d / %d / %d |\n",
			mdEscape(c.Name), mdEscape(c.Status), c.ValidPredictions, c.Attempted,
			mdEscape(c.VerdictRate), mdEscape(c.ExactRate),
			c.FalseConfirmations, c.FalseConflicts, c.FalseAbstentions,
			c.Breakdown.VerdictErrors, c.Breakdown.ReasonOnlyErrors, c.Breakdown.InvalidExecs)
	}
	b.WriteByte('\n')
}

func renderMarkdown(rep Report) []byte {
	var b strings.Builder
	b.WriteString("## WriteWitness PR Regression Report\n\n")
	fmt.Fprintf(&b, "- **Status:** `%s` (exit `%d`)\n", mdEscape(rep.Status), rep.ExitCode)
	fmt.Fprintf(&b, "- **Workload:** `%s` (no external model calls)\n", mdEscape(rep.WorkloadType))
	fmt.Fprintf(&b, "- **Suite / Manifest:** `%s` / `%s`\n", mdEscape(rep.SuiteSchema), mdEscape(rep.ManifestVersion))
	fmt.Fprintf(&b, "- **Source / Revision:** `%s` / `%s`\n", mdEscape(rep.ExecutionSource), mdEscape(rep.Revision))
	fmt.Fprintf(&b, "- **Invariants:** cases=%d, blindPairs=%d, blindEqual=%v, pairProofs=%v, restorationEqual=%v\n",
		rep.TotalCases, rep.BlindPairsChecked, rep.BlindPairsByteEqual, rep.BlindPairProofsOK, rep.RestorationEqual)
	fmt.Fprintf(&b, "- **Reference regressed:** `%v` · **Surviving controls:** `%d`\n\n", rep.ReferenceRegressed, len(rep.SurvivingControls))

	if len(rep.InvalidReasons) > 0 {
		b.WriteString("### Invalid reasons\n\n")
		for _, r := range rep.InvalidReasons {
			fmt.Fprintf(&b, "- `%s`\n", mdEscape(r))
		}
		b.WriteByte('\n')
	}
	if len(rep.SurvivingControls) > 0 {
		b.WriteString("### Surviving expected-killed controls\n\n")
		for _, s := range rep.SurvivingControls {
			fmt.Fprintf(&b, "- `%s`\n", mdEscape(s))
		}
		b.WriteByte('\n')
	}

	writeCandidateTable(&b, "Reference implementation (must pass)", rep.Reference)
	writeCandidateTable(&b, "Weak baselines (expected killed — not a reference regression)", rep.Baselines)
	writeCandidateTable(&b, "Handcrafted mutants (expected killed — not a reference regression)", rep.Mutants)

	if len(rep.MinimalFailingPairs) > 0 {
		b.WriteString("### Minimal failing examples\n\n")
		b.WriteString("| Candidate | Case | Kind | Expected | Got | Repro |\n")
		b.WriteString("|---|---|---|---|---|---|\n")
		for _, f := range rep.MinimalFailingPairs {
			got := f.ErrorCode
			if got == "" {
				got = f.Got + " / " + f.GotReason
			}
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s / %s` | `%s` | `%s` |\n",
				mdEscape(f.Candidate), mdEscape(f.CaseID), mdEscape(f.Kind),
				mdEscape(f.Expected), mdEscape(f.ExpectedReason), mdEscape(got), mdEscape(f.ReproCommand))
		}
		b.WriteByte('\n')
	}

	b.WriteString("### Reproduce locally\n\n")
	for _, cmd := range rep.ReproCommands {
		// ReproCommands are hardcoded allowlisted CLI examples, not user input.
		fmt.Fprintf(&b, "- `%s`\n", cmd)
	}
	b.WriteString("\n_Abbreviations: FC = false confirmation, FConf = false conflict, FAbst = false abstention, V/R/Inv = verdict error / reason-only / invalid execution._\n")
	return []byte(b.String())
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ww-report-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// WriteArtifacts clears any stale report files first so a failed write can
// never leave a previous passing report in place, then writes JSON, JUnit XML,
// and Markdown atomically from one Bundle.
func WriteArtifacts(outDir string, bundle Bundle) error {
	if outDir == "" {
		return errors.New("empty output directory")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	names := []string{"report.json", "junit.xml", "summary.md"}
	for _, name := range names {
		_ = os.Remove(filepath.Join(outDir, name))
	}
	files := []struct {
		name string
		data []byte
	}{
		{"report.json", bundle.JSON},
		{"junit.xml", bundle.JUnit},
		{"summary.md", bundle.Markdown},
	}
	for _, f := range files {
		if len(f.data) == 0 {
			return ErrUnsafeOutput
		}
		if err := writeAtomic(filepath.Join(outDir, f.name), f.data); err != nil {
			for _, n := range names {
				_ = os.Remove(filepath.Join(outDir, n))
			}
			return err
		}
	}
	return nil
}
