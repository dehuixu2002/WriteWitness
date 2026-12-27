package policy

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func fromRules(t *testing.T, rules []rule) *Policy {
	t.Helper()
	var doc document
	if err := json.Unmarshal(defaults, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Rules = rules
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Compile(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaultDomain(t *testing.T) {
	p, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	report := p.Simulate()
	if len(report.Rows) != 16 || report.OverlapCount != 0 || len(report.Shadowed) != 0 {
		t.Fatal(report)
	}
	for _, r := range report.Rows {
		want := Deny
		if r.Role == "assistant" {
			if r.Action == Read {
				want = Allow
			}
			if r.Action == Write && r.Target == "T-42" && r.Visibility == "internal" {
				want = Review
			}
		}
		if r.Effect != want {
			t.Fatalf("%+v, want %s", r, want)
		}
		if d := p.Evaluate(6, r.Input); d.Effect != Deny || d.Reason != "inactive_policy" {
			t.Fatal(d)
		}
		if d := (*Policy)(nil).Evaluate(7, r.Input); d.Effect != Deny {
			t.Fatal(d)
		}
	}
	report.Rows[0].Matches[0] = "tampered"
	if p.Simulate().Rows[0].Matches[0] == "tampered" {
		t.Fatal("simulation leaked writable state")
	}
	if p.Evaluate(7, Input{Read, "assistant", "foreign", "internal"}).Effect != Deny {
		t.Fatal("unknown target passed")
	}
}

func TestAllRuleOrdersAndWriteFloor(t *testing.T) {
	q := Input{Write, "assistant", "T-42", "internal"}
	candidate := func(id, effect string) rule {
		return rule{id, Write, []string{q.Role}, []string{q.Target}, []string{q.Visibility}, effect}
	}
	allow, review, deny := candidate("a", Allow), candidate("b", Review), candidate("c", Deny)
	if d := fromRules(t, []rule{}).Evaluate(7, q); d.Effect != Deny || d.Reason != "default_deny" {
		t.Fatal(d)
	}
	if d := fromRules(t, []rule{allow}).Evaluate(7, q); d.Effect != Review || d.Reason != "write_requires_review" {
		t.Fatal(d)
	}
	if d := fromRules(t, []rule{review, allow}).Evaluate(7, q); d.Effect != Review || d.Reason != "matched_rule" {
		t.Fatal(d)
	}
	expected := fromRules(t, []rule{allow, review, deny}).Simulate()
	if expected.OverlapCount != 1 || !slices.Equal(expected.Shadowed, []string{"a", "b"}) {
		t.Fatal(expected)
	}
	for _, order := range [][]rule{{allow, review, deny}, {allow, deny, review}, {deny, allow, review}, {deny, review, allow}, {review, deny, allow}, {review, allow, deny}} {
		p := fromRules(t, order)
		if d := p.Evaluate(7, q); d.Effect != Deny || !slices.Equal(d.Matches, []string{"a", "b", "c"}) {
			t.Fatal(d)
		}
		if !reflect.DeepEqual(expected, p.Simulate()) {
			t.Fatal("rule order changed simulation")
		}
	}
}

func TestInvalidPolicies(t *testing.T) {
	for _, change := range [][2]string{
		{`"revision": 7`, `"revision": 0`}, {`"revision": 7`, `"revision": 7,"revision": 7`},
		{`"default": "deny"`, `"default": "allow"`}, {`"maxBodyBytes": 512`, `"maxBodyBytes": 513`},
		{`"approvalSeconds": 300`, `"approvalSeconds": 0`}, {`"maxWritesPerTask": 1`, `"maxWritesPerTask": 2`},
		{`"private-note"`, `"block-public"`}, {`"internal"`, `"anything"`},
		{`"block-public"`, `"BLOCK"`}, {`"effect": "deny"`, `"effect": "allow"`},
		{`"assistant"`, `"assistant","assistant"`}, {`"assistant"`, `"other"`},
		{`"assistant"`, ``}, {`"T-42"`, `"*"`}, {`"require_approval"`, `"ignore"`},
		{`"schema":`, `"unknown":0,"schema":`},
	} {
		raw := strings.Replace(string(defaults), change[0], change[1], 1)
		if raw == string(defaults) {
			t.Fatalf("test edit did not apply: %v", change)
		}
		if _, err := Compile(strings.NewReader(raw)); err == nil {
			t.Fatalf("accepted %v", change)
		}
	}
}

func TestTrustedTicketReplacesDefault(t *testing.T) {
	p, err := ForTicket("T-17")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ ticket, visibility, want string }{
		{"T-17", "internal", Review}, {"T-17", "public", Deny},
		{"T-42", "internal", Deny}, {"T-99", "internal", Deny},
	} {
		if got := p.Evaluate(7, Input{Write, "assistant", tc.ticket, tc.visibility}); got.Effect != tc.want {
			t.Fatal(tc, got)
		}
	}
	for _, invalid := range []string{"", "*", "T-99", "T-42\n"} {
		if _, err := ForTicket(invalid); err == nil {
			t.Fatalf("bad ticket accepted %q", invalid)
		}
	}
	if got := p.Simulate(); len(got.Rows) != 16 || got.Limits.Writes != 1 {
		t.Fatal("scope changed")
	}
}
