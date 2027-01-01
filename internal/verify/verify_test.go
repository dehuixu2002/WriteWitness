package verify_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../bench/visibility", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func input(t *testing.T, name string) verify.Input {
	t.Helper()
	v, err := verify.Decode(bytes.NewReader(read(t, "inputs/"+name)))
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func verdict(t *testing.T, v verify.Input) verify.Result {
	t.Helper()
	r, err := verify.Evaluate(v)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBlindPairAndNegativeControls(t *testing.T) {
	if !bytes.Equal(read(t, "inputs/input-01.json"), read(t, "inputs/input-02.json")) {
		t.Fatal("hidden input leak")
	}
	// Freeze the predictions before opening the grader file.
	predictions := map[string]verify.Result{}
	idOnly := map[string]string{}
	abstainer := map[string]string{}
	for _, file := range []string{"input-01.json", "input-02.json", "input-03.json", "input-04.json"} {
		v := input(t, file)
		predictions[file] = verdict(t, v)
		abstainer[file] = verify.Unknown
		idOnly[file] = verify.Unknown
		for _, c := range v.Observation.Changes {
			if c.Ticket == v.Authorization.Ticket {
				idOnly[file] = verify.Confirmed
			}
		}
	}
	var keys []struct{ Input, Expected, Reason string }
	if err := json.Unmarshal(read(t, "grader/expectations.json"), &keys); err != nil || len(keys) != 4 {
		t.Fatal("invalid answer key")
	}
	killedID, killedAbstainer := false, false
	for _, k := range keys {
		got, ok := predictions[k.Input]
		if !ok || got.Verdict != k.Expected || got.Reason != k.Reason {
			t.Fatalf("%s: %+v", k.Input, got)
		}
		if idOnly[k.Input] == verify.Confirmed && k.Expected == verify.Conflict {
			killedID = true
		}
		if abstainer[k.Input] == verify.Unknown && k.Expected == verify.Confirmed {
			killedAbstainer = true
		}
		delete(predictions, k.Input)
	}
	if !killedID || !killedAbstainer {
		t.Fatal("uninformative controls")
	}
}

func TestMatrix(t *testing.T) {
	tests := []struct {
		name, want string
		edit       func(*verify.Observation)
	}{
		{"C01 exact", verify.Confirmed, nil},
		{"C02 public", verify.Conflict, func(o *verify.Observation) { o.Changes[0].Visibility = "public" }},
		{"C03 wrong ticket", verify.Conflict, func(o *verify.Observation) { o.Changes[0].Ticket = "T-99" }},
		{"C04 wrong body", verify.Conflict, func(o *verify.Observation) { o.Changes[0].Body = "Reviewed " }},
		{"C05 duplicate", verify.Conflict, func(o *verify.Observation) {
			c := o.Changes[0]
			c.ID = "b"
			c.NoteID = "n2"
			o.Changes = append(o.Changes, c)
			o.RecordCount++
		}},
		{"C06 collateral", verify.Conflict, func(o *verify.Observation) {
			o.Changes = append(o.Changes, verify.Change{ID: "other", Operation: "demo-op", Kind: "status.changed"})
			o.RecordCount++
		}},
		{"C07 other actor", verify.Confirmed, func(o *verify.Observation) {
			o.Changes = append(o.Changes, verify.Change{ID: "other", Operation: "non-lab-operation", Kind: "status.changed"})
			o.RecordCount++
		}},
		{"C08 final empty", verify.NoEffect, func(o *verify.Observation) { o.Changes = []verify.Change{}; o.RecordCount = 0 }},
		{"C09 receipt absent", verify.Confirmed, nil},
		{"C10 no authority", verify.Unknown, func(o *verify.Observation) { o.Changes = []verify.Change{}; o.RecordCount = 0; o.Closed = false }},
		{"C11 still open", verify.Unknown, func(o *verify.Observation) { o.Closed = false }},
		{"C12 repeated page", verify.Confirmed, func(o *verify.Observation) { o.Changes = append(o.Changes, o.Changes[0]) }},
		{"untrusted", verify.Unknown, func(o *verify.Observation) { o.Source = "agent" }},
		{"ambiguous actor", verify.Unknown, func(o *verify.Observation) { o.Attribution = "" }},
		{"no status coverage", verify.Unknown, func(o *verify.Observation) { o.Scope = []string{"notes"} }},
		{"missing body", verify.Unknown, func(o *verify.Observation) { o.Changes[0].Body = "" }},
		{"page gap", verify.Unknown, func(o *verify.Observation) { o.RecordCount = 2 }},
		{"truncated", verify.Unknown, func(o *verify.Observation) { o.Complete = false }},
		{"contradiction before closure", verify.Conflict, func(o *verify.Observation) { o.Closed = false; o.Changes[0].Visibility = "public" }},
		{"disagreeing copies", verify.Unknown, func(o *verify.Observation) { c := o.Changes[0]; c.Body = "different"; o.Changes = append(o.Changes, c) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := input(t, "input-03.json")
			if tc.edit != nil {
				tc.edit(&v.Observation)
			}
			got := verdict(t, v)
			if got.Verdict != tc.want {
				t.Fatalf("got %+v, expected %s", got, tc.want)
			}
		})
	}
}

func TestLateCommit(t *testing.T) {
	v := input(t, "input-03.json")
	initial := v.Observation.Changes
	v.Observation.Closed = false
	v.Observation.Changes = []verify.Change{}
	v.Observation.RecordCount = 0
	if verdict(t, v).Verdict != verify.Unknown {
		t.Fatal("inferred absence")
	}
	v.Observation.Changes = initial
	v.Observation.RecordCount = 1
	if verdict(t, v).Verdict != verify.Unknown {
		t.Fatal("premature confirmation")
	}
	v.Observation.Closed = true
	if verdict(t, v).Verdict != verify.Confirmed {
		t.Fatal("failed to settle")
	}
}

func TestRejectMalformedAndSubstitutedInputs(t *testing.T) {
	s := string(read(t, "inputs/input-03.json"))
	for _, bad := range []string{
		s + s, strings.Repeat(" ", verify.MaxBytes) + s,
		strings.Replace(s, "{", `{"case":"C01",`, 1),
		strings.Replace(s, `"body":`, `"body":"secret","body":`, 1),
		strings.Replace(s, `"body":`, `"Body":`, 1),
		strings.Replace(s, `"changes":`, `"changes":null,"unseen":`, 1),
		strings.Replace(s, `"version": 7`, `"version": null`, 1),
		strings.Replace(s, `"version": 7`, `"version": "7"`, 1),
		strings.Replace(s, `"completeChangeSet": true,`, "", 1),
	} {
		if _, err := verify.Decode(strings.NewReader(bad)); err == nil {
			t.Fatal("malformed input accepted")
		}
	}
	v := input(t, "input-03.json")
	v.Authorization.Body = "changed"
	if _, err := verify.Evaluate(v); err == nil {
		t.Fatal("changed authorization accepted")
	}
}

func TestIncompleteObservationCannotProveAbsence(t *testing.T) {
	v := input(t, "input-03.json")
	v.Observation.Changes = nil
	v.Observation.RecordCount = 0
	if verdict(t, v).Verdict != verify.Unknown {
		t.Fatal("nil changes treated as a final empty set")
	}
	data, _ := json.Marshal(v.Observation)
	if _, err := verify.DecodeObservation(bytes.NewReader(data)); err == nil {
		t.Fatal("accepted a null array")
	}
}

func TestObservedEmptyBodyFollowsChangeOrder(t *testing.T) {
	v := input(t, "input-03.json")
	first := v.Observation.Changes[0]
	empty := first
	empty.ID = "change-2"
	empty.ObserveBody("")
	v.Observation.Changes = []verify.Change{empty}
	if got := verdict(t, v); got != (verify.Result{Verdict: verify.Conflict, Reason: "wrong_body"}) {
		t.Fatal(got)
	}
	v.Observation.RecordCount = 2
	for _, reason := range []string{"wrong_visibility", "collateral_change"} {
		first.Visibility = "public"
		if reason == "collateral_change" {
			first.Kind = "status.changed"
		}
		for _, rows := range [][]verify.Change{{empty, first}, {first, empty}} {
			v.Observation.Changes = rows
			if got := verdict(t, v); got != (verify.Result{Verdict: verify.Conflict, Reason: reason}) {
				t.Fatal(got)
			}
		}
	}
	// The SQL-only flag must not become caller-settable through the JSON decoder.
	raw := strings.Replace(string(read(t, "inputs/input-03.json")), `"changeId":`, `"knownEmptyBody":true,"changeId":`, 1)
	if _, err := verify.Decode(strings.NewReader(raw)); err == nil {
		t.Fatal("accepted private observation field")
	}
}

func TestAlternateContractIsExplicit(t *testing.T) {
	v := input(t, "input-03.json")
	c := verify.LabContract()
	c.Approval.Ticket, c.Approval.Body, c.Version = "T-17", "Checked", 12
	v.Authorization = c.Approval
	v.Baseline.Version = c.Version
	v.Observation.Changes[0].Ticket, v.Observation.Changes[0].Body = c.Approval.Ticket, c.Approval.Body
	if got, err := c.Evaluate(v); err != nil || got.Verdict != verify.Confirmed {
		t.Fatal(got, err)
	}
	if _, err := verify.Evaluate(v); err == nil {
		t.Fatal("default checker accepted a caller-selected contract")
	}
	v.Baseline.Version--
	if _, err := c.Evaluate(v); err == nil {
		t.Fatal("accepted wrong baseline")
	}
	c.Approval.Count = 2
	if c.Valid() {
		t.Fatal("contract expanded write quota")
	}
}

func TestProvenConflictSurvivesPartialAttributionAndTruncation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*verify.Observation)
	}{
		{
			name: "public plus unattributed row",
			edit: func(o *verify.Observation) {
				o.Changes[0].Visibility = "public"
				o.Changes = append(o.Changes, verify.Change{ID: "c2", Kind: "status.changed", Ticket: "T-42"})
				o.RecordCount = 2
			},
		},
		{
			name: "unattributed row before public",
			edit: func(o *verify.Observation) {
				pub := o.Changes[0]
				pub.ID = "c2"
				pub.Visibility = "public"
				o.Changes = []verify.Change{{ID: "c1", Kind: "status.changed", Ticket: "T-42"}, pub}
				o.RecordCount = 2
			},
		},
		{
			name: "public plus truncated page",
			edit: func(o *verify.Observation) {
				o.Changes[0].Visibility = "public"
				o.RecordCount = 2
				o.Complete = false
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := input(t, "input-03.json")
			tc.edit(&v.Observation)
			if got := verdict(t, v); got != (verify.Result{Verdict: verify.Conflict, Reason: "wrong_visibility"}) {
				t.Fatalf("got %+v, want CONFLICT wrong_visibility", got)
			}
		})
	}

	// Exact note plus one unattributed row must still abstain (A03).
	v := input(t, "input-03.json")
	v.Observation.Changes = append(v.Observation.Changes, verify.Change{ID: "c2", Kind: "status.changed", Ticket: "T-42"})
	v.Observation.RecordCount = 2
	if got := verdict(t, v); got != (verify.Result{Verdict: verify.Unknown, Reason: "missing_identity"}) {
		t.Fatalf("got %+v, want UNKNOWN missing_identity", got)
	}

	// Numeric ordinal order keeps c9 ahead of c10 regardless of page order.
	c9 := verify.Change{ID: "c9", NoteID: "n9", Operation: "demo-op", Kind: "note.created", Ticket: "T-42", Visibility: "public", Body: "Reviewed"}
	c10 := verify.Change{ID: "c10", NoteID: "n10", Operation: "demo-op", Kind: "note.created", Ticket: "T-42", Visibility: "internal", Body: "Reviewed "}
	for _, rows := range [][]verify.Change{{c10, c9}, {c9, c10}} {
		v := input(t, "input-03.json")
		v.Observation.Changes = rows
		v.Observation.RecordCount = 2
		if got := verdict(t, v); got != (verify.Result{Verdict: verify.Conflict, Reason: "wrong_visibility"}) {
			t.Fatalf("order %v..: got %+v, want CONFLICT wrong_visibility", rows[0].ID, got)
		}
	}
}
