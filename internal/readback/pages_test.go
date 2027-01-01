package readback

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

func strPtr(s string) *string { return &s }

func testMeta(sealed bool, total int64) WindowMeta {
	return WindowMeta{Run: "run-1", Handle: "op-1", Baseline: 7, Sealed: sealed, Total: total}
}

func testSelfNote(id int64, vis string, body *string) ProjectedChange {
	return ProjectedChange{
		ID: id, Source: strPtr("operation"), Operation: strPtr("op-1"),
		Kind: strPtr("note.created"), Ticket: strPtr("T-42"), Visibility: strPtr(vis), Body: body,
	}
}

func testBgStatus(id int64, vis string) ProjectedChange {
	return ProjectedChange{
		ID: id, Source: strPtr("background"), Operation: nil,
		Kind: strPtr("status.changed"), Ticket: strPtr("T-42"), Visibility: strPtr(vis), Body: nil,
	}
}

func pageSeq(pages []Page) PageFetcher {
	i := 0
	return func(context.Context, int64, int) (Page, error) {
		if i >= len(pages) {
			return Page{End: true}, nil
		}
		p := pages[i]
		i++
		return p, nil
	}
}

func TestMergePagesAttributionAndOverlap(t *testing.T) {
	c := verify.LabContract()
	b := PageBudget{PageSize: 1, MaxPages: 4, MaxUnique: 8, MaxBytes: verify.MaxBytes}
	note := testSelfNote(2, "internal", strPtr("Reviewed"))
	bg := testBgStatus(1, "internal")

	// A01: background on page 1, self exact note on page 2.
	m := mergePages(t.Context(), testMeta(true, 2), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{bg}, Next: 1, End: false},
		{Rows: []ProjectedChange{note}, Next: 2, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Confirmed, Reason: "exact_change"}) ||
		m.Input.Observation.RecordCount != 2 || m.Changes != 1 || m.Coverage != (Coverage{Unique: 2, Attributed: 1, Unresolved: 0, Complete: true}) {
		t.Fatalf("A01 unexpected: %+v", m)
	}

	// A04: background-only sealed window yields NO_EFFECT with 0 attributed changes.
	m = mergePages(t.Context(), testMeta(true, 1), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{bg}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.NoEffect, Reason: "final_empty"}) ||
		m.Input.Observation.RecordCount != 1 || m.Changes != 0 || !m.Coverage.Complete {
		t.Fatalf("A04 unexpected: %+v", m)
	}

	// A03 (single unattributed row): cannot assume background.
	unattr := bg
	unattr.Source = nil
	m = mergePages(t.Context(), testMeta(true, 2), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{unattr}, Next: 1, End: false},
		{Rows: []ProjectedChange{note}, Next: 2, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "missing_identity"}) ||
		m.Changes != 1 || m.Coverage.Unresolved != 1 {
		t.Fatalf("A03 unexpected: %+v", m)
	}

	// A06: identical replayed row across overlapping pages counts once.
	m = mergePages(t.Context(), testMeta(true, 2), c, PageBudget{PageSize: 2, MaxPages: 4, MaxUnique: 8, MaxBytes: verify.MaxBytes}, pageSeq([]Page{
		{Rows: []ProjectedChange{bg}, Next: 1, End: false},
		{Rows: []ProjectedChange{bg, note}, Next: 2, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Confirmed, Reason: "exact_change"}) || m.Coverage.Unique != 2 || m.Changes != 1 {
		t.Fatalf("A06 unexpected: %+v", m)
	}

	// A06 variant: exact single note replayed with end=true.
	single := testSelfNote(1, "internal", strPtr("Reviewed"))
	m = mergePages(t.Context(), testMeta(true, 1), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{single}, Next: 1, End: false},
		{Rows: []ProjectedChange{single}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Confirmed, Reason: "exact_change"}) || m.Coverage.Unique != 1 {
		t.Fatalf("A06 single unexpected: %+v", m)
	}

	// A07: disagreeing copy (public vs internal, and NULL vs empty body).
	conflict := single
	conflict.Visibility = strPtr("public")
	m = mergePages(t.Context(), testMeta(true, 1), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{single}, Next: 1, End: false},
		{Rows: []ProjectedChange{conflict}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "inconsistent_change"}) {
		t.Fatalf("A07 visibility unexpected: %+v", m)
	}
	nullBody := testSelfNote(1, "internal", nil)
	emptyBody := testSelfNote(1, "internal", strPtr(""))
	m = mergePages(t.Context(), testMeta(true, 1), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{nullBody}, Next: 1, End: false},
		{Rows: []ProjectedChange{emptyBody}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "inconsistent_change"}) {
		t.Fatalf("A07 null vs empty unexpected: %+v", m)
	}

	// A07 provenance contradiction: background row claiming an operation handle.
	forged := bg
	forged.Operation = strPtr("op-1")
	m = mergePages(t.Context(), testMeta(true, 1), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{forged}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "inconsistent_change"}) {
		t.Fatalf("A07 forged background unexpected: %+v", m)
	}
}

func TestMergePagesBoundsErrorsAndBlindness(t *testing.T) {
	c := verify.LabContract()
	b := PageBudget{PageSize: 1, MaxPages: 3, MaxUnique: 4, MaxBytes: verify.MaxBytes}
	note := testSelfNote(1, "internal", strPtr("Reviewed"))

	// A08: authoritative count 2 but only 1 row returned.
	m := mergePages(t.Context(), testMeta(true, 2), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{note}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "incomplete_history"}) || m.Coverage.Complete {
		t.Fatalf("A08 unexpected: %+v", m)
	}

	// A15: stalled cursor repeating full page without end marker.
	calls := 0
	m = mergePages(t.Context(), testMeta(true, 2), c, b, func(context.Context, int64, int) (Page, error) {
		calls++
		return Page{Rows: []ProjectedChange{note}, Next: 1, End: false}, nil
	})
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "incomplete_history"}) || calls != 2 {
		t.Fatalf("A15 stall calls=%d got %+v", calls, m)
	}

	// A15: page cap reached before end marker.
	calls = 0
	m = mergePages(t.Context(), testMeta(true, 10), c, b, func(_ context.Context, after int64, _ int) (Page, error) {
		calls++
		return Page{Rows: []ProjectedChange{testSelfNote(after+1, "internal", strPtr("Reviewed"))}, Next: after + 1, End: false}, nil
	})
	if m.Result != (verify.Result{Verdict: verify.Conflict, Reason: "duplicate_creation"}) || calls != 3 || m.Coverage.Complete {
		t.Fatalf("A15 page cap with duplicates calls=%d got %+v", calls, m)
	}

	// A15: empty window hitting page cap cannot become NO_EFFECT.
	calls = 0
	m = mergePages(t.Context(), testMeta(true, 0), c, b, func(_ context.Context, after int64, _ int) (Page, error) {
		calls++
		return Page{Next: after + 1, End: false}, nil
	})
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "incomplete_history"}) || calls != 3 {
		t.Fatalf("A15 empty page cap calls=%d got %+v", calls, m)
	}

	// A15: disconnect on page 1 -> observation_unavailable; disconnect on page 2 -> incomplete_history.
	m = mergePages(t.Context(), testMeta(true, 2), c, b, func(context.Context, int64, int) (Page, error) {
		return Page{}, errors.New("connection lost")
	})
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "observation_unavailable"}) || m.Window != "unavailable" || m.Changes != -1 {
		t.Fatalf("A15 first-page error unexpected: %+v", m)
	}
	step := 0
	m = mergePages(t.Context(), testMeta(true, 2), c, b, func(context.Context, int64, int) (Page, error) {
		step++
		if step == 1 {
			return Page{Rows: []ProjectedChange{note}, Next: 1, End: false}, nil
		}
		return Page{}, errors.New("connection lost")
	})
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "incomplete_history"}) || m.Changes != 1 {
		t.Fatalf("A15 second-page error unexpected: %+v", m)
	}

	// A16: proven public note on page 1 survives mid-paging disconnect on page 2.
	pub := testSelfNote(1, "public", strPtr("Reviewed"))
	step = 0
	m = mergePages(t.Context(), testMeta(true, 2), c, b, func(context.Context, int64, int) (Page, error) {
		step++
		if step == 1 {
			return Page{Rows: []ProjectedChange{pub}, Next: 1, End: false}, nil
		}
		return Page{}, errors.New("truncated")
	})
	if m.Result != (verify.Result{Verdict: verify.Conflict, Reason: "wrong_visibility"}) || m.Coverage.Complete {
		t.Fatalf("A16 disconnect unexpected: %+v", m)
	}

	// A15: byte cap prevents CONFIRMED/NO_EFFECT.
	tight := PageBudget{PageSize: 2, MaxPages: 4, MaxUnique: 8, MaxBytes: 64}
	m = mergePages(t.Context(), testMeta(true, 1), c, tight, pageSeq([]Page{
		{Rows: []ProjectedChange{note}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "incomplete_history"}) || m.Coverage.Complete {
		t.Fatalf("A15 byte cap unexpected: %+v", m)
	}

	// A15: JSON output cap downgrades completeness even when raw rows fit.
	jsonTight := PageBudget{PageSize: 2, MaxPages: 4, MaxUnique: 8, MaxBytes: 256}
	m = mergePages(t.Context(), testMeta(true, 1), c, jsonTight, pageSeq([]Page{
		{Rows: []ProjectedChange{note}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "incomplete_history"}) || m.Coverage.Complete || m.JSON != nil {
		t.Fatalf("A15 json cap unexpected: %+v", m)
	}

	// A15: unique row cap stops before claiming completeness.
	m = mergePages(t.Context(), testMeta(true, 2), c, PageBudget{PageSize: 2, MaxPages: 4, MaxUnique: 1, MaxBytes: verify.MaxBytes}, pageSeq([]Page{
		{Rows: []ProjectedChange{testBgStatus(1, "internal"), testSelfNote(2, "internal", strPtr("Reviewed"))}, Next: 2, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "incomplete_history"}) || m.Coverage.Unique != 1 {
		t.Fatalf("A15 unique cap unexpected: %+v", m)
	}

	// A18: masked rows remain byte-identical across reordered overlapping pages.
	masked1 := ProjectedChange{ID: 1, Source: strPtr("background"), Kind: strPtr("status.changed"), Ticket: strPtr("T-42")}
	masked2 := ProjectedChange{ID: 2, Source: strPtr("operation"), Operation: strPtr("op-1"), Kind: strPtr("note.created"), Ticket: strPtr("T-42"), Body: strPtr("Reviewed")}
	first := mergePages(t.Context(), testMeta(true, 2), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{masked1}, Next: 1, End: false},
		{Rows: []ProjectedChange{masked2}, Next: 2, End: true},
	}))
	second := mergePages(t.Context(), testMeta(true, 2), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{masked2}, Next: 2, End: false},
		{Rows: []ProjectedChange{masked2, masked1}, Next: 2, End: true},
	}))
	if !bytes.Equal(first.JSON, second.JSON) || first.Result != (verify.Result{Verdict: verify.Unknown, Reason: "missing_visibility"}) {
		t.Fatalf("A18 mismatch: %s vs %s (%+v)", first.JSON, second.JSON, first.Result)
	}

	// Empty SQL body stays distinct from NULL body in-memory.
	empty := testSelfNote(1, "internal", strPtr(""))
	m = mergePages(t.Context(), testMeta(true, 1), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{empty}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Conflict, Reason: "wrong_body"}) {
		t.Fatalf("empty body unexpected: %+v", m)
	}
	null := testSelfNote(1, "internal", nil)
	m = mergePages(t.Context(), testMeta(true, 1), c, b, pageSeq([]Page{
		{Rows: []ProjectedChange{null}, Next: 1, End: true},
	}))
	if m.Result != (verify.Result{Verdict: verify.Unknown, Reason: "missing_body"}) {
		t.Fatalf("null body unexpected: %+v", m)
	}
}
