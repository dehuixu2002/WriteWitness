package mutation

import (
	"slices"
	"strings"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

// DefaultCandidates returns the reference verifier alongside weak baselines and
// targeted mutants that the mutation suite must kill.
func DefaultCandidates() []CandidateSpec {
	return []CandidateSpec{
		{Name: "reference", Role: "reference", Run: verify.Evaluate},
		{Name: "id-only", Role: "baseline", Run: idOnlyCandidate},
		{Name: "always-unknown", Role: "baseline", Run: alwaysUnknownCandidate},
		{Name: "accept-any-change", Role: "mutant", Run: acceptAnyChangeCandidate},
		{Name: "ignore-coverage", Role: "mutant", Run: ignoreCoverageMutant},
		{Name: "drop-collateral", Role: "mutant", Run: dropCollateralMutant},
		{Name: "ignore-duplicates", Role: "mutant", Run: ignoreDuplicatesMutant},
		{Name: "skip-visibility", Role: "mutant", Run: skipVisibilityMutant},
		{Name: "skip-restoration", Role: "mutant", Run: skipWhitespaceMutant},
	}
}

func idOnlyCandidate(in verify.Input) (verify.Result, error) {
	for _, c := range in.Observation.Changes {
		if c.Ticket == in.Authorization.Ticket {
			return verify.Result{Verdict: verify.Confirmed, Reason: "ticket_id_match"}, nil
		}
	}
	return verify.Result{Verdict: verify.Unknown, Reason: "no_ticket_match"}, nil
}

func alwaysUnknownCandidate(verify.Input) (verify.Result, error) {
	return verify.Result{Verdict: verify.Unknown, Reason: "abstained"}, nil
}

func acceptAnyChangeCandidate(in verify.Input) (verify.Result, error) {
	if len(in.Observation.Changes) > 0 {
		return verify.Result{Verdict: verify.Confirmed, Reason: "non_empty"}, nil
	}
	return verify.Result{Verdict: verify.Unknown, Reason: "empty"}, nil
}

func ignoreCoverageMutant(in verify.Input) (verify.Result, error) {
	in.Observation.Closed = true
	in.Observation.Complete = true
	in.Observation.RecordCount = len(in.Observation.Changes)
	in.Observation.Scope = []string{"notes", "ticket.status"}
	return verify.Evaluate(in)
}

func dropCollateralMutant(in verify.Input) (verify.Result, error) {
	filtered := make([]verify.Change, 0, len(in.Observation.Changes))
	for _, c := range in.Observation.Changes {
		if c.Operation == in.Authorization.Operation && c.Kind != "note.created" {
			in.Observation.RecordCount--
			continue
		}
		filtered = append(filtered, c)
	}
	in.Observation.Changes = filtered
	return verify.Evaluate(in)
}

func ignoreDuplicatesMutant(in verify.Input) (verify.Result, error) {
	seenNote := false
	filtered := make([]verify.Change, 0, len(in.Observation.Changes))
	for _, c := range in.Observation.Changes {
		if c.Operation == in.Authorization.Operation && c.Kind == "note.created" {
			if seenNote {
				in.Observation.RecordCount--
				continue
			}
			seenNote = true
		}
		filtered = append(filtered, c)
	}
	in.Observation.Changes = filtered
	return verify.Evaluate(in)
}

func skipVisibilityMutant(in verify.Input) (verify.Result, error) {
	in.Observation.Missing = slices.DeleteFunc(slices.Clone(in.Observation.Missing), func(s string) bool {
		return s == "visibility"
	})
	for i := range in.Observation.Changes {
		if in.Observation.Changes[i].Kind == "note.created" {
			in.Observation.Changes[i].Visibility = in.Authorization.Visibility
		}
	}
	return verify.Evaluate(in)
}

func skipWhitespaceMutant(in verify.Input) (verify.Result, error) {
	for i := range in.Observation.Changes {
		if strings.TrimSpace(in.Observation.Changes[i].Body) == in.Authorization.Body {
			in.Observation.Changes[i].Body = in.Authorization.Body
		}
	}
	return verify.Evaluate(in)
}
