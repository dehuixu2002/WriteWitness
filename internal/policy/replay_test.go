package policy

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
func i64Ptr(i int64) *int64   { return &i }

func compileJSON(t *testing.T, s string) *Policy {
	t.Helper()
	p, err := Compile(strings.NewReader(s))
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	return p
}

func makeWriteFact(seq, at int64, id, task, slot, kind, vis string, bodyBytes int, epoch int64, deps ...string) Fact {
	return Fact{
		Seq: seq, AtUnix: at, ID: id, Task: task, Slot: slot, DependsOn: deps, Kind: kind,
		Action: strPtr(Write), Role: strPtr("assistant"), Target: strPtr("T-42"),
		Visibility: strPtr(vis), PayloadID: "fixture-a", BodyBytes: intPtr(bodyBytes), ToolRevision: strPtr("note.v1"),
		PolicyEpoch: i64Ptr(epoch),
	}
}

func TestPolicyReplayIdenticalBaselineAndDeterminism(t *testing.T) {
	base, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	obsApprove := Review
	obsAllow := Allow
	doc := FactsDoc{
		Schema: FactsSchema,
		Source: "synthetic/typed-facts",
		Facts: []Fact{
			{Seq: 1, AtUnix: 100, ID: "f1", Task: "task-1", Slot: "s1", Kind: "propose",
				Action: strPtr(Write), Role: strPtr("assistant"), Target: strPtr("T-42"), Visibility: strPtr("internal"),
				PayloadID: "fixture-a", BodyBytes: intPtr(8), ToolRevision: strPtr("note.v1"), PolicyEpoch: i64Ptr(7), ObservedEffect: &obsApprove},
			makeWriteFact(2, 110, "f2", "task-1", "s1", "approve", "internal", 8, 7, "f1"),
			{Seq: 3, AtUnix: 120, ID: "f3", Task: "task-1", Slot: "s1", DependsOn: []string{"f2"}, Kind: "execute",
				Action: strPtr(Write), Role: strPtr("assistant"), Target: strPtr("T-42"), Visibility: strPtr("internal"),
				PayloadID: "fixture-a", BodyBytes: intPtr(8), ToolRevision: strPtr("note.v1"), PolicyEpoch: i64Ptr(7), ObservedEffect: &obsAllow},
		},
	}

	r1 := Replay(doc, base, base)
	r2 := Replay(doc, base, base)
	j1, _ := json.Marshal(r1)
	j2, _ := json.Marshal(r2)
	if !bytes.Equal(j1, j2) {
		t.Fatalf("replay must be deterministic across repeated runs")
	}
	if !r1.Valid || !r1.BaselineConsistent || r1.DivergenceCount != 0 || r1.BaselineWrites != 1 || r1.CandidateWrites != 1 || r1.ExternalCalls != 0 {
		t.Fatalf("unexpected unchanged baseline replay: %+v", r1)
	}
}

func TestPolicyReplayDivergenceConditionalSuffixAndIndependentBranch(t *testing.T) {
	base, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	// Candidate tightens maxBodyBytes from 512 to 64 while keeping T-42/T-99 domain intact.
	cand := compileJSON(t, `{
		"schema":"ww.policy.v1","revision":7,"default":"deny",
		"limits":{"maxWritesPerTask":1,"approvalSeconds":300,"maxBodyBytes":64},
		"rules":[
			{"id":"deny-public","action":"ticket.add_note","visibility":["public"],"effect":"deny"},
			{"id":"review-internal","action":"ticket.add_note","roles":["assistant"],"targets":["T-42"],"visibility":["internal"],"effect":"require_approval"},
			{"id":"read-status","action":"operation.read","roles":["assistant","reviewer"],"targets":["T-42"],"visibility":["internal"],"effect":"allow"}
		]
	}`)
	doc := FactsDoc{
		Schema: FactsSchema,
		Source: "synthetic/typed-facts",
		Facts: []Fact{
			// Task A (100-byte body): diverges at propose, dependent approve/execute become conditional/stopped.
			makeWriteFact(1, 100, "a-prop", "task-a", "s1", "propose", "internal", 100, 7),
			makeWriteFact(2, 110, "a-appr", "task-a", "s1", "approve", "internal", 100, 7, "a-prop"),
			makeWriteFact(3, 120, "a-exec", "task-a", "s1", "execute", "internal", 100, 7, "a-appr"),
			// Task B (16-byte body, independent): unaffected, still writes once.
			makeWriteFact(4, 130, "b-prop", "task-b", "s1", "propose", "internal", 16, 7),
			makeWriteFact(5, 140, "b-appr", "task-b", "s1", "approve", "internal", 16, 7, "b-prop"),
			makeWriteFact(6, 150, "b-exec", "task-b", "s1", "execute", "internal", 16, 7, "b-appr"),
			// Public write deny precedence.
			makeWriteFact(7, 160, "c-pub", "task-c", "s1", "propose", "public", 8, 7),
		},
	}

	rep := Replay(doc, base, cand)
	if !rep.Valid || rep.FirstDivergence == nil || rep.FirstDivergence.FactID != "a-prop" || rep.FirstDivergence.Seq != 1 {
		t.Fatalf("expected first divergence at a-prop seq 1: %+v", rep.FirstDivergence)
	}
	if rep.BaselineWrites != 2 || rep.CandidateWrites != 1 {
		t.Fatalf("expected baselineWrites=2 candidateWrites=1, got %d/%d", rep.BaselineWrites, rep.CandidateWrites)
	}
	if rep.Steps[1].CandidateStatus != "CONDITIONAL" && rep.Steps[1].CandidateStatus != "STOPPED" {
		t.Fatalf("expected dependent a-appr conditional or stopped, got %s", rep.Steps[1].CandidateStatus)
	}
	if rep.Steps[2].CandidateStatus != "STOPPED" {
		t.Fatalf("expected dependent a-exec stopped without grant, got %s (%s)", rep.Steps[2].CandidateStatus, rep.Steps[2].CandidateReason)
	}
	if rep.Steps[5].CandidateStatus != "SCORED" || rep.Steps[5].CandidateEffect != Allow {
		t.Fatalf("independent task-b must remain unaffected: %+v", rep.Steps[5])
	}
	if rep.Steps[6].BaselineEffect != Deny || rep.Steps[6].CandidateEffect != Deny {
		t.Fatalf("public write must stay denied: %+v", rep.Steps[6])
	}
}

func TestPolicyReplayMissingInputExpiryDuplicateRevisionAndInvalid(t *testing.T) {
	base, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	// Missing visibility => NOT_EVALUABLE (distinct from business UNKNOWN).
	docMiss := FactsDoc{
		Schema: FactsSchema,
		Facts: []Fact{
			{Seq: 1, AtUnix: 10, ID: "m1", Task: "t1", Slot: "s1", Kind: "propose",
				Action: strPtr(Write), Role: strPtr("assistant"), Target: strPtr("T-42"),
				PayloadID: "fixture-a", BodyBytes: intPtr(8), ToolRevision: strPtr("note.v1"), PolicyEpoch: i64Ptr(7)},
		},
	}
	rm := Replay(docMiss, base, base)
	if !rm.Valid || rm.NotEvaluableFacts != 1 || rm.Steps[0].BaselineStatus != "NOT_EVALUABLE" {
		t.Fatalf("expected NOT_EVALUABLE for missing field: %+v", rm)
	}

	// Expired grant, changed tool revision, duplicate reservation, duplicate execute.
	fDupExec := makeWriteFact(6, 500, "e2", "t-dup", "s1", "execute", "internal", 8, 7, "a1")
	docEdge := FactsDoc{
		Schema: FactsSchema,
		Facts: []Fact{
			makeWriteFact(1, 100, "p1", "t-dup", "s1", "propose", "internal", 8, 7),
			makeWriteFact(2, 101, "p2", "t-dup", "s1", "propose", "internal", 8, 7),
			makeWriteFact(3, 110, "a1", "t-dup", "s1", "approve", "internal", 8, 7, "p1"),
			makeWriteFact(4, 120, "e1", "t-dup", "s1", "execute", "internal", 8, 7, "a1"),
			fDupExec,
			makeWriteFact(7, 510, "xp", "t-exp", "s1", "propose", "internal", 8, 7),
			makeWriteFact(8, 520, "xa", "t-exp", "s1", "approve", "internal", 8, 7, "xp"),
			makeWriteFact(9, 900, "xe", "t-exp", "s1", "execute", "internal", 8, 7, "xa"),
			makeWriteFact(10, 1000, "rp", "t-rev", "s1", "propose", "internal", 8, 7),
			makeWriteFact(11, 1010, "ra", "t-rev", "s1", "approve", "internal", 8, 7, "rp"),
			{Seq: 12, AtUnix: 1020, ID: "re", Task: "t-rev", Slot: "s1", Kind: "execute",
				Action: strPtr(Write), Role: strPtr("assistant"), Target: strPtr("T-42"), Visibility: strPtr("internal"),
				PayloadID: "fixture-a", BodyBytes: intPtr(8), ToolRevision: strPtr("note.v2"), PolicyEpoch: i64Ptr(7)},
		},
	}
	re := Replay(docEdge, base, base)
	if !re.Valid || re.BaselineWrites != 1 ||
		re.Steps[1].BaselineReason != "slot_already_reserved" ||
		re.Steps[4].BaselineReason != "duplicate_write_blocked" ||
		re.Steps[7].BaselineReason != "grant_expired" ||
		re.Steps[10].BaselineReason != "tool_revision_changed" {
		t.Fatalf("edge replay mismatch: %+v", re.Steps)
	}

	// Out-of-order seq & duplicate ID => invalid.
	docBad := FactsDoc{
		Schema: FactsSchema,
		Facts: []Fact{
			makeWriteFact(2, 100, "x1", "t1", "s1", "propose", "internal", 8, 7),
			makeWriteFact(1, 110, "x1", "t1", "s1", "propose", "internal", 8, 7),
		},
	}
	if rb := Replay(docBad, base, base); rb.Valid || len(rb.InvalidReasons) < 2 {
		t.Fatalf("expected invalid on out-of-order & duplicate id: %+v", rb)
	}

	// Historical contradiction => invalid.
	obsAllow := Allow
	docContra := FactsDoc{
		Schema: FactsSchema,
		Facts: []Fact{
			{Seq: 1, AtUnix: 10, ID: "c1", Task: "t1", Slot: "s1", Kind: "propose",
				Action: strPtr(Write), Role: strPtr("assistant"), Target: strPtr("T-42"), Visibility: strPtr("public"),
				PayloadID: "fixture-a", BodyBytes: intPtr(8), ToolRevision: strPtr("note.v1"), PolicyEpoch: i64Ptr(7), ObservedEffect: &obsAllow},
		},
	}
	if rc := Replay(docContra, base, base); rc.Valid || rc.BaselineConsistent {
		t.Fatalf("expected invalid on baseline contradiction: %+v", rc)
	}
}

func TestPolicyReplayTaskQuotaDependenciesAndPayloadBinding(t *testing.T) {
	base, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	// 1. maxWritesPerTask=1 across two slots s1 and s2 under the same task => strictly 1 write; task-2 unaffected.
	docQuota := FactsDoc{
		Schema: FactsSchema,
		Facts: []Fact{
			makeWriteFact(1, 100, "p1", "task-1", "s1", "propose", "internal", 8, 7),
			makeWriteFact(2, 110, "a1", "task-1", "s1", "approve", "internal", 8, 7, "p1"),
			makeWriteFact(3, 120, "e1", "task-1", "s1", "execute", "internal", 8, 7, "a1"),
			makeWriteFact(4, 130, "p2", "task-1", "s2", "propose", "internal", 8, 7),
			makeWriteFact(5, 140, "a2", "task-1", "s2", "approve", "internal", 8, 7, "p2"),
			makeWriteFact(6, 150, "e2", "task-1", "s2", "execute", "internal", 8, 7, "a2"),
			makeWriteFact(7, 160, "b-p", "task-2", "s1", "propose", "internal", 8, 7),
			makeWriteFact(8, 170, "b-a", "task-2", "s1", "approve", "internal", 8, 7, "b-p"),
			makeWriteFact(9, 180, "b-e", "task-2", "s1", "execute", "internal", 8, 7, "b-a"),
		},
	}
	rq := Replay(docQuota, base, base)
	if !rq.Valid || rq.BaselineWrites != 2 || rq.CandidateWrites != 2 || rq.Steps[5].BaselineEffect != Deny || rq.Steps[5].BaselineReason != "task_quota_exceeded" {
		t.Fatalf("same task two slots MUST cap task-1 at 1 write (total 2 with task-2): valid=%v bw=%d cw=%d s5=%+v",
			rq.Valid, rq.BaselineWrites, rq.CandidateWrites, rq.Steps[5])
	}

	// 2. Missing dependency, future dependency, self dependency, and timestamp regression => invalid.
	cases := []struct {
		name string
		doc  FactsDoc
	}{
		{"missing_dep", FactsDoc{Schema: FactsSchema, Facts: []Fact{
			makeWriteFact(1, 100, "p1", "t1", "s1", "propose", "internal", 8, 7),
			makeWriteFact(2, 110, "a1", "t1", "s1", "approve", "internal", 8, 7, "p1"),
			makeWriteFact(3, 120, "e1", "t1", "s1", "execute", "internal", 8, 7, "MISSING"),
		}}},
		{"future_dep", FactsDoc{Schema: FactsSchema, Facts: []Fact{
			makeWriteFact(1, 100, "p1", "t1", "s1", "propose", "internal", 8, 7, "a1"),
			makeWriteFact(2, 110, "a1", "t1", "s1", "approve", "internal", 8, 7),
		}}},
		{"self_dep", FactsDoc{Schema: FactsSchema, Facts: []Fact{
			makeWriteFact(1, 100, "p1", "t1", "s1", "propose", "internal", 8, 7, "p1"),
		}}},
		{"time_regression", FactsDoc{Schema: FactsSchema, Facts: []Fact{
			makeWriteFact(1, 200, "p1", "t1", "s1", "propose", "internal", 8, 7),
			makeWriteFact(2, 199, "a1", "t1", "s1", "approve", "internal", 8, 7, "p1"),
		}}},
	}
	for _, tc := range cases {
		r := Replay(tc.doc, base, base)
		if r.Valid || len(r.InvalidReasons) == 0 {
			t.Fatalf("case %s must be invalid, got %+v", tc.name, r)
		}
	}

	// 3. Approved 8 bytes, execute 75 bytes => denied (approved_payload_mismatch).
	docBody := FactsDoc{
		Schema: FactsSchema,
		Facts: []Fact{
			makeWriteFact(1, 100, "p1", "t1", "s1", "propose", "internal", 8, 7),
			makeWriteFact(2, 110, "a1", "t1", "s1", "approve", "internal", 8, 7, "p1"),
			makeWriteFact(3, 120, "e1", "t1", "s1", "execute", "internal", 75, 7, "a1"),
		},
	}
	rb := Replay(docBody, base, base)
	if !rb.Valid || rb.BaselineWrites != 0 || rb.Steps[2].BaselineEffect != Deny || rb.Steps[2].BaselineReason != "approved_payload_mismatch" {
		t.Fatalf("body change 8->75 after approval must deny execute: bw=%d step=%+v", rb.BaselineWrites, rb.Steps[2])
	}

	// 4. Dependent fact on NOT_EVALUABLE predecessor must NOT be SCORED successful write.
	docMissDep := FactsDoc{
		Schema: FactsSchema,
		Facts: []Fact{
			{Seq: 1, AtUnix: 100, ID: "p1", Task: "t1", Slot: "s1", Kind: "propose",
				Action: strPtr(Write), Role: strPtr("assistant"), Target: strPtr("T-42"),
				PayloadID: "fixture-a", BodyBytes: intPtr(8), ToolRevision: strPtr("note.v1"), PolicyEpoch: i64Ptr(7)}, // missing visibility
			makeWriteFact(2, 110, "a1", "t1", "s1", "approve", "internal", 8, 7, "p1"),
			makeWriteFact(3, 120, "e1", "t1", "s1", "execute", "internal", 8, 7, "a1"),
		},
	}
	rmd := Replay(docMissDep, base, base)
	if rmd.BaselineWrites != 0 || rmd.Steps[2].BaselineStatus == "SCORED" || rmd.Steps[2].CandidateStatus == "SCORED" {
		t.Fatalf("fact depending on NOT_EVALUABLE predecessor must not be SCORED write: %+v", rmd.Steps)
	}
}

func TestReplayDecisionLifetime(t *testing.T) {
	p, _ := Default()
	for _, c := range []struct {
		decision string
		at       int64
		want     int
		reason   string
	}{
		{"approve", 420, 0, "grant_expired"}, {"approve", 410, 0, "grant_expired"}, {"approve", 409, 1, "simulated_write_committed"}, {"reject", 401, 1, "simulated_write_committed"}, {"revoke", 401, 0, "operator_rejected"},
	} {
		d := FactsDoc{Schema: FactsSchema, Facts: []Fact{
			makeWriteFact(1, 100, "p", "t", "s", "propose", "internal", 8, 7),
			makeWriteFact(2, 110, "a", "t", "s", "approve", "internal", 8, 7, "p"),
			makeWriteFact(3, 400, "b", "t", "s", c.decision, "internal", 8, 7, "a"),
			makeWriteFact(4, c.at, "x", "t", "s", "execute", "internal", 8, 7, "b"),
			makeWriteFact(5, 430, "again", "t", "s", "approve", "internal", 8, 7, "x"),
			makeWriteFact(6, 440, "retry", "t", "s", "execute", "internal", 8, 7, "again"),
		}}
		r := Replay(d, p, p)
		if !r.Valid || r.BaselineWrites != c.want || r.CandidateWrites != c.want || r.Steps[3].BaselineReason != c.reason || r.Steps[2].BaselineEffect != Deny || r.Steps[4].BaselineEffect != Deny {
			t.Errorf("%+v: writes %d, step %s", c, r.BaselineWrites, r.Steps[3].BaselineReason)
		}
	}
}

func TestReplayEqualLengthPayload(t *testing.T) {
	p, _ := Default()
	for _, id := range []string{"", "fixture-b"} {
		d := FactsDoc{Schema: FactsSchema, Facts: []Fact{makeWriteFact(1, 100, "p", "t", "s", "propose", "internal", 8, 7), makeWriteFact(2, 110, "a", "t", "s", "approve", "internal", 8, 7, "p"), makeWriteFact(3, 120, "x", "t", "s", "execute", "internal", 8, 7, "a")}}
		d.Facts[2].PayloadID = id
		r := Replay(d, p, p)
		if r.BaselineWrites+r.CandidateWrites != 0 || !r.Valid || (id == "" && r.NotEvaluableFacts != 1) || (id != "" && r.Steps[2].BaselineReason != "approved_payload_mismatch") {
			t.Fatal(r)
		}
	}
}
