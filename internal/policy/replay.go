package policy

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
)

const FactsSchema = "ww.policy-facts.v1"

// Fact represents one ordered, redacted historical fact for offline replay.
// Pointer fields distinguish explicit absence (NOT_EVALUABLE) from empty strings.
type Fact struct {
	Seq            int64    `json:"seq"`
	AtUnix         int64    `json:"atUnix"`
	ID             string   `json:"id"`
	Task           string   `json:"task"`
	Slot           string   `json:"slot"`
	DependsOn      []string `json:"dependsOn,omitempty"`
	Kind           string   `json:"kind"` // "propose" | "approve" | "reject" | "revoke" | "execute" | "read"
	Action         *string  `json:"action,omitempty"`
	Role           *string  `json:"role,omitempty"`
	Target         *string  `json:"target,omitempty"`
	Visibility     *string  `json:"visibility,omitempty"`
	PayloadID      string   `json:"payloadId,omitempty"`
	BodyBytes      *int     `json:"bodyBytes,omitempty"`
	ToolRevision   *string  `json:"toolRevision,omitempty"`
	PolicyEpoch    *int64   `json:"policyEpoch,omitempty"`
	ObservedEffect *string  `json:"observedEffect,omitempty"`
}

type FactsDoc struct {
	Schema string `json:"schema"`
	Source string `json:"source"`
	Facts  []Fact `json:"facts"`
}

type StepOutcome struct {
	Seq              int64    `json:"seq"`
	FactID           string   `json:"factId"`
	Task             string   `json:"task"`
	Slot             string   `json:"slot"`
	Kind             string   `json:"kind"`
	BaselineStatus   string   `json:"baselineStatus"` // "SCORED" | "NOT_EVALUABLE"
	BaselineEffect   string   `json:"baselineEffect,omitempty"`
	BaselineReason   string   `json:"baselineReason,omitempty"`
	BaselineMatches  []string `json:"baselineMatches,omitempty"`
	CandidateStatus  string   `json:"candidateStatus"` // "SCORED" | "NOT_EVALUABLE" | "CONDITIONAL" | "STOPPED"
	CandidateEffect  string   `json:"candidateEffect,omitempty"`
	CandidateReason  string   `json:"candidateReason,omitempty"`
	CandidateMatches []string `json:"candidateMatches,omitempty"`
	StaticCandEffect string   `json:"staticCandidateEffect,omitempty"`
	Diverged         bool     `json:"diverged"`
	StateDiff        string   `json:"stateDiff,omitempty"`
}

type Divergence struct {
	Seq              int64    `json:"seq"`
	FactID           string   `json:"factId"`
	Task             string   `json:"task"`
	Slot             string   `json:"slot"`
	BaselineEffect   string   `json:"baselineEffect"`
	CandidateEffect  string   `json:"candidateEffect"`
	BaselineMatches  []string `json:"baselineMatches,omitempty"`
	CandidateMatches []string `json:"candidateMatches,omitempty"`
	Reason           string   `json:"reason"`
	StateDiff        string   `json:"stateDiff"`
}

type ReplayReport struct {
	Schema                     string        `json:"schema"`
	Mode                       string        `json:"mode"`
	Source                     string        `json:"source"`
	BaselineRevision           int64         `json:"baselineRevision"`
	CandidateRevision          int64         `json:"candidateRevision"`
	Valid                      bool          `json:"valid"`
	InvalidReasons             []string      `json:"invalidReasons,omitempty"`
	BaselineConsistent         bool          `json:"baselineConsistent"`
	TotalFacts                 int           `json:"totalFacts"`
	ScorableFacts              int           `json:"scorableFacts"`
	NotEvaluableFacts          int           `json:"notEvaluableFacts"`
	ConditionalFacts           int           `json:"conditionalFacts"`
	StoppedFacts               int           `json:"stoppedFacts"`
	DivergenceCount            int           `json:"divergenceCount"`
	FirstDivergence            *Divergence   `json:"firstDivergence,omitempty"`
	BaselineWrites             int           `json:"baselineWrites"`
	CandidateWrites            int           `json:"candidateWrites"`
	CandidateConditionalWrites int           `json:"candidateConditionalWrites"`
	ExternalCalls              int           `json:"externalCalls"`
	Steps                      []StepOutcome `json:"steps"`
	Disclaimer                 string        `json:"disclaimer"`
}

type simProposal struct {
	task          string
	target        string
	visibility    string
	payload, role string
	bodyBytes     int
	toolRev       string
	epoch         int64
}

type simGrant struct {
	task          string
	target        string
	visibility    string
	payload, role string
	bodyBytes     int
	epoch         int64
	toolRev       string
	expiresAt     int64
	active        bool
}

type simState struct {
	grants     map[string]simGrant
	reserved   map[string]simProposal
	consumed   map[string]bool
	rejected   map[string]bool
	taskWrites map[string]int
	writes     int
}

func newSimState() *simState {
	return &simState{
		grants:     map[string]simGrant{},
		reserved:   map[string]simProposal{},
		consumed:   map[string]bool{},
		rejected:   map[string]bool{},
		taskWrites: map[string]int{},
	}
}

func slotKey(task, slot string) string { return task + "\x00" + slot }

func missingFields(f Fact) []string {
	var miss []string
	if f.Action == nil || *f.Action == "" {
		miss = append(miss, "action")
	}
	if f.Role == nil || *f.Role == "" {
		miss = append(miss, "role")
	}
	if f.Target == nil || *f.Target == "" {
		miss = append(miss, "target")
	}
	if f.Visibility == nil || *f.Visibility == "" {
		miss = append(miss, "visibility")
	}
	if f.PolicyEpoch == nil || *f.PolicyEpoch < 1 {
		miss = append(miss, "policyEpoch")
	}
	if f.Kind == "propose" || f.Kind == "execute" || f.Kind == "approve" {
		if strings.TrimSpace(f.PayloadID) == "" {
			miss = append(miss, "payloadId")
		}
		if f.BodyBytes == nil || *f.BodyBytes < 0 {
			miss = append(miss, "bodyBytes")
		}
		if f.ToolRevision == nil || *f.ToolRevision == "" {
			miss = append(miss, "toolRevision")
		}
	}
	return miss
}

func evalStep(p *Policy, st *simState, f Fact) (effect, reason string, matches []string, wrote bool) {
	q := Input{
		Action:     *f.Action,
		Role:       *f.Role,
		Target:     *f.Target,
		Visibility: *f.Visibility,
	}
	dec := p.Evaluate(*f.PolicyEpoch, q)
	effect, reason, matches = dec.Effect, dec.Reason, dec.Matches
	sk := slotKey(f.Task, f.Slot)

	if f.Kind != "read" && *f.Action != Write {
		return Deny, "invalid_write_action", matches, false
	}
	switch f.Kind {
	case "propose":
		if effect == Deny {
			return effect, reason, matches, false
		}
		if *f.BodyBytes > p.MaxBodyBytes() {
			return Deny, "body_limit_exceeded", matches, false
		}
		if _, exists := st.reserved[sk]; exists || st.consumed[sk] {
			return Deny, "slot_already_reserved", matches, false
		}
		st.reserved[sk] = simProposal{
			payload: f.PayloadID, role: *f.Role, task: f.Task,
			target:     *f.Target,
			visibility: *f.Visibility,
			bodyBytes:  *f.BodyBytes,
			toolRev:    *f.ToolRevision,
			epoch:      *f.PolicyEpoch,
		}
		return effect, reason, matches, false

	case "approve":
		if effect == Deny {
			return effect, reason, matches, false
		}
		if _, decided := st.grants[sk]; decided || st.rejected[sk] || st.consumed[sk] {
			return Deny, "already_decided_or_consumed", matches, false
		}
		prop, ok := st.reserved[sk]
		if !ok {
			return Deny, "missing_reservation", matches, false
		}
		if prop.payload != f.PayloadID || prop.role != *f.Role || prop.task != f.Task || prop.target != *f.Target || prop.visibility != *f.Visibility || prop.epoch != *f.PolicyEpoch {
			return Deny, "approved_payload_mismatch", matches, false
		}
		if f.BodyBytes != nil && *f.BodyBytes != prop.bodyBytes {
			return Deny, "approved_payload_mismatch", matches, false
		}
		if f.ToolRevision != nil && *f.ToolRevision != prop.toolRev {
			return Deny, "tool_revision_changed", matches, false
		}
		st.grants[sk] = simGrant{
			payload: prop.payload, role: prop.role, task: prop.task,
			target:     prop.target,
			visibility: prop.visibility,
			bodyBytes:  prop.bodyBytes,
			epoch:      prop.epoch,
			toolRev:    prop.toolRev,
			expiresAt:  f.AtUnix + int64(p.limits.Seconds),
			active:     true,
		}
		return Allow, "approved_grant_recorded", matches, false

	case "reject":
		if _, ok := st.reserved[sk]; !ok {
			return Deny, "missing_reservation", matches, false
		}
		if _, ok := st.grants[sk]; ok || st.consumed[sk] || st.rejected[sk] {
			return Deny, "decision_conflict", matches, false
		}
		st.rejected[sk] = true
		delete(st.grants, sk)
		return Deny, "operator_rejected", matches, false

	case "revoke":
		st.rejected[sk] = true
		delete(st.grants, sk)
		return Deny, "grant_revoked", matches, false

	case "execute":
		if effect == Deny {
			return effect, reason, matches, false
		}
		if *f.BodyBytes > p.MaxBodyBytes() {
			return Deny, "body_limit_exceeded", matches, false
		}
		if st.rejected[sk] {
			return Deny, "operator_rejected", matches, false
		}
		if st.consumed[sk] {
			return Deny, "duplicate_write_blocked", matches, false
		}
		g, ok := st.grants[sk]
		if !ok || !g.active {
			return Deny, "missing_approval_grant", matches, false
		}
		if g.epoch != *f.PolicyEpoch {
			return Deny, "stale_policy_epoch", matches, false
		}
		if g.toolRev != "" && g.toolRev != *f.ToolRevision {
			return Deny, "tool_revision_changed", matches, false
		}
		if g.payload != f.PayloadID || g.role != *f.Role || g.task != f.Task || g.target != *f.Target || g.visibility != *f.Visibility || g.bodyBytes != *f.BodyBytes {
			return Deny, "approved_payload_mismatch", matches, false
		}
		if f.AtUnix >= g.expiresAt {
			return Deny, "grant_expired", matches, false
		}
		if st.taskWrites[f.Task] >= p.limits.Writes {
			return Deny, "task_quota_exceeded", matches, false
		}
		st.consumed[sk] = true
		delete(st.grants, sk)
		st.taskWrites[f.Task]++
		st.writes++
		return Allow, "simulated_write_committed", matches, true

	case "read":
		return effect, reason, matches, false

	default:
		return Deny, "unknown_fact_kind", matches, false
	}
}

func DecodeFacts(r io.Reader) (FactsDoc, error) {
	return strictjson.Decode[FactsDoc](r)
}

// Replay compares baseline and candidate policies over identical ordered facts
// with independent simulated state, task-level quota enforcement, causal
// dependency verification, immutable approval binding, and zero external calls.
func Replay(doc FactsDoc, baseline, candidate *Policy) ReplayReport {
	rep := ReplayReport{
		Schema:             "ww.policy-replay.v1",
		Mode:               "offline_stateful_replay",
		Source:             doc.Source,
		Valid:              true,
		BaselineConsistent: true,
		TotalFacts:         len(doc.Facts),
		ExternalCalls:      0,
		Steps:              make([]StepOutcome, 0, len(doc.Facts)),
		Disclaimer:         "Offline simulation only (no DB, network, MCP, or model calls). Static candidate comparison after divergence does not imply real effects or completion.",
	}
	if rep.Source == "" {
		rep.Source = "synthetic/typed-facts"
	}
	if baseline == nil || candidate == nil {
		rep.Valid = false
		rep.InvalidReasons = append(rep.InvalidReasons, "missing_policy")
		return rep
	}
	rep.BaselineRevision = baseline.revision
	rep.CandidateRevision = candidate.revision
	if doc.Schema != FactsSchema {
		rep.Valid = false
		rep.InvalidReasons = append(rep.InvalidReasons, "incompatible_facts_schema")
	}

	validKinds := map[string]bool{
		"propose": true, "approve": true, "reject": true, "revoke": true, "execute": true, "read": true,
	}
	allIDs := map[string]bool{}
	for _, f := range doc.Facts {
		if f.ID != "" {
			allIDs[f.ID] = true
		}
	}
	seenIDs := map[string]bool{}
	var prevSeq, prevAt int64
	for i, f := range doc.Facts {
		if f.Seq <= 0 || (i > 0 && f.Seq <= prevSeq) {
			rep.Valid = false
			rep.InvalidReasons = append(rep.InvalidReasons, fmt.Sprintf("non_monotonic_seq:%d", f.Seq))
		}
		if f.AtUnix < 0 || f.AtUnix > 1<<62 || i > 0 && f.AtUnix < prevAt {
			rep.Valid = false
			rep.InvalidReasons = append(rep.InvalidReasons, fmt.Sprintf("non_monotonic_timestamp:%s", f.ID))
		}
		prevSeq = f.Seq
		prevAt = f.AtUnix
		if f.ID == "" || seenIDs[f.ID] {
			rep.Valid = false
			rep.InvalidReasons = append(rep.InvalidReasons, "duplicate_or_empty_fact_id:"+f.ID)
		}
		for _, dep := range f.DependsOn {
			switch {
			case dep == f.ID:
				rep.Valid = false
				rep.InvalidReasons = append(rep.InvalidReasons, "invalid_dependency_self:"+f.ID)
			case !seenIDs[dep]:
				rep.Valid = false
				if allIDs[dep] {
					rep.InvalidReasons = append(rep.InvalidReasons, fmt.Sprintf("invalid_dependency_future_or_cycle:%s->%s", f.ID, dep))
				} else {
					rep.InvalidReasons = append(rep.InvalidReasons, fmt.Sprintf("invalid_dependency_missing:%s->%s", f.ID, dep))
				}
			}
		}
		seenIDs[f.ID] = true
		if strings.ContainsRune(f.Task+f.Slot+f.ID, 0) || f.Task == "" || f.Slot == "" {
			rep.Valid = false
			rep.InvalidReasons = append(rep.InvalidReasons, "missing_task_or_slot:"+f.ID)
		}
		if !validKinds[f.Kind] {
			rep.Valid = false
			rep.InvalidReasons = append(rep.InvalidReasons, "unknown_fact_kind:"+f.Kind)
		}
	}
	if !rep.Valid {
		return rep
	}

	bState := newSimState()
	cState := newSimState()
	notEvalIDs := map[string]bool{}
	divergedIDs := map[string]bool{}
	divergedSlots := map[string]bool{}
	stoppedBranches := map[string]bool{}
	candConditionalWrites := 0

	for _, f := range doc.Facts {
		step := StepOutcome{
			Seq: f.Seq, FactID: f.ID, Task: f.Task, Slot: f.Slot, Kind: f.Kind,
		}
		sk := slotKey(f.Task, f.Slot)
		depMissing := notEvalIDs[sk]
		for _, dep := range f.DependsOn {
			if notEvalIDs[dep] {
				depMissing = true
			}
		}
		miss := missingFields(f)
		if len(miss) > 0 || depMissing {
			notEvalIDs[f.ID] = true
			if f.Kind != "read" {
				notEvalIDs[sk] = true
			}
			reason := "dependent_missing_fact"
			if len(miss) > 0 {
				reason = "missing_" + strings.Join(miss, ",")
			}
			step.BaselineStatus = "NOT_EVALUABLE"
			step.BaselineReason = reason
			step.CandidateStatus = "STOPPED"
			if len(miss) > 0 {
				step.CandidateStatus = "NOT_EVALUABLE"
			} else {
				rep.StoppedFacts++
			}
			step.CandidateReason = reason
			rep.NotEvaluableFacts++
			rep.Steps = append(rep.Steps, step)
			continue
		}

		rep.ScorableFacts++
		bEff, bReason, bMatches, _ := evalStep(baseline, bState, f)
		step.BaselineStatus = "SCORED"
		step.BaselineEffect = bEff
		step.BaselineReason = bReason
		step.BaselineMatches = slices.Clone(bMatches)

		if f.ObservedEffect != nil && *f.ObservedEffect != "" && *f.ObservedEffect != bEff {
			rep.Valid = false
			rep.BaselineConsistent = false
			rep.InvalidReasons = append(rep.InvalidReasons, fmt.Sprintf("baseline_contradiction:%s:observed=%s,expected=%s", f.ID, *f.ObservedEffect, bEff))
		}

		staticDec := candidate.Evaluate(*f.PolicyEpoch, Input{
			Action: *f.Action, Role: *f.Role, Target: *f.Target, Visibility: *f.Visibility,
		})
		step.StaticCandEffect = staticDec.Effect

		depDiverged := divergedSlots[sk]
		depStopped := stoppedBranches[sk]
		for _, dep := range f.DependsOn {
			if divergedIDs[dep] {
				depDiverged = true
			}
			if stoppedBranches[dep] {
				depStopped = true
			}
		}

		if depStopped {
			step.CandidateStatus = "STOPPED"
			step.CandidateReason = "dependent_branch_stopped_missing_grant_or_state"
			stoppedBranches[f.ID] = true
			stoppedBranches[sk] = true
			rep.StoppedFacts++
			rep.Steps = append(rep.Steps, step)
			continue
		}

		cEff, cReason, cMatches, cWrote := evalStep(candidate, cState, f)
		step.CandidateEffect = cEff
		step.CandidateReason = cReason
		step.CandidateMatches = slices.Clone(cMatches)

		if depDiverged {
			step.CandidateStatus = "CONDITIONAL"
			rep.ConditionalFacts++
			divergedIDs[f.ID] = true
			if cWrote {
				candConditionalWrites++
			}
			if cReason == "missing_approval_grant" || cReason == "missing_reservation" {
				step.CandidateStatus = "STOPPED"
				stoppedBranches[f.ID] = true
				stoppedBranches[sk] = true
				rep.ConditionalFacts--
				rep.StoppedFacts++
			}
		} else {
			step.CandidateStatus = "SCORED"
		}

		if bEff != cEff {
			step.Diverged = true
			step.StateDiff = fmt.Sprintf("baseline=%s(%s) candidate=%s(%s)", bEff, bReason, cEff, cReason)
			divergedIDs[f.ID] = true
			divergedSlots[sk] = true
			rep.DivergenceCount++
			if rep.FirstDivergence == nil {
				rep.FirstDivergence = &Divergence{
					Seq: f.Seq, FactID: f.ID, Task: f.Task, Slot: f.Slot,
					BaselineEffect: bEff, CandidateEffect: cEff,
					BaselineMatches: slices.Clone(bMatches), CandidateMatches: slices.Clone(cMatches),
					Reason: cReason, StateDiff: step.StateDiff,
				}
			}
		}
		rep.Steps = append(rep.Steps, step)
	}

	rep.BaselineWrites = bState.writes
	rep.CandidateWrites = cState.writes - candConditionalWrites
	rep.CandidateConditionalWrites = candConditionalWrites
	return rep
}

// FormatComparison renders a concise human-readable comparison table.
func FormatComparison(rep ReplayReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Policy Replay (%s) · valid=%v · consistent=%v · externalCalls=%d\n",
		rep.Mode, rep.Valid, rep.BaselineConsistent, rep.ExternalCalls)
	fmt.Fprintf(&b, "Facts: total=%d scorable=%d notEvaluable=%d conditional=%d stopped=%d divergences=%d\n",
		rep.TotalFacts, rep.ScorableFacts, rep.NotEvaluableFacts, rep.ConditionalFacts, rep.StoppedFacts, rep.DivergenceCount)
	fmt.Fprintf(&b, "Simulated writes: baseline=%d candidate_scored=%d candidate_conditional=%d\n",
		rep.BaselineWrites, rep.CandidateWrites, rep.CandidateConditionalWrites)
	if rep.FirstDivergence != nil {
		d := rep.FirstDivergence
		fmt.Fprintf(&b, "First divergence: seq=%d id=%s (%s/%s) %s\n", d.Seq, d.FactID, d.Task, d.Slot, d.StateDiff)
	}
	if len(rep.InvalidReasons) > 0 {
		fmt.Fprintf(&b, "Invalid: %s\n", strings.Join(rep.InvalidReasons, ", "))
	}
	b.WriteString("SEQ  ID           KIND      BASE            CAND            STATUS        STATIC\n")
	for _, s := range rep.Steps {
		base := s.BaselineEffect
		if base == "" {
			base = s.BaselineStatus
		}
		cand := s.CandidateEffect
		if cand == "" {
			cand = s.CandidateStatus
		}
		fmt.Fprintf(&b, "%-4d %-12s %-9s %-15s %-15s %-13s %s\n",
			s.Seq, s.FactID, s.Kind, base, cand, s.CandidateStatus, s.StaticCandEffect)
	}
	b.WriteString(rep.Disclaimer + "\n")
	return b.String()
}
