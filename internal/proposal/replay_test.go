package proposal

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
)

const (
	sampleOperation = "10000000-0000-4000-8000-000000000001"
	sampleStream    = "20000000-0000-4000-8000-000000000002"
)

func snapshot(events []Event) History {
	h := History{Schema: HistorySchema, Stream: sampleStream, Head: int64(len(events)), AsOfUS: 100, Events: events}
	h.Checksum = h.checksum()
	return h
}

func sampleEvents() []Event {
	e := make([]Event, 6)
	for i, kind := range []string{"proposal.created", "policy.review_required", "review.approved", "dispatch.claimed", "readback.observed", "verdict.CONFIRMED"} {
		e[i] = Event{Operation: sampleOperation, Seq: int64(i + 1), Stage: i + 1, Kind: kind, OccurredUS: int64(i + 1), Changes: -1}
	}
	e[0].DeadlineUS = 300
	e[2].DeadlineUS = 200
	e[4].Window, e[4].Changes = "closed", 1
	e[5].Reason = "exact_change"
	return e
}

func TestReplayHistoricalStates(t *testing.T) {
	for _, tc := range []struct {
		n       int
		at      int64
		reject  bool
		state   string
		version int
	}{
		{2, 90, false, "PENDING", 1}, {2, 300, false, "EXPIRED", 1}, {3, 150, false, "APPROVED", 2},
		{3, 200, false, "EXPIRED", 2}, {3, 310, true, "DENIED", 2}, {4, 310, false, "DISPATCHING", 3},
		{6, 310, false, "CONFIRMED", 4},
	} {
		events := sampleEvents()[:tc.n]
		if tc.reject {
			events[2].Kind, events[2].DeadlineUS = "review.denied", 0
		}
		h := snapshot(events)
		h.AsOfUS = tc.at
		h.Checksum = h.checksum()
		got, err := Replay(h)
		if err != nil || len(got) != 1 || got[0].State != tc.state || got[0].Version != tc.version || got[0].Claimed != (tc.n >= 4) {
			t.Fatalf("wrong projection for %+v: %+v %v", tc, got, err)
		}
	}
}

func TestReplayVerdicts(t *testing.T) {
	for _, tc := range []struct {
		state, reason, window string
		changes               int
	}{
		{"CONFIRMED", "exact_change", "closed", 1},
		{"NO_EFFECT", "final_empty", "closed", 0},
		{"CONFLICT", "wrong_body", "closed", 1},
		{"CONFLICT", "duplicate_creation", "open", 2},
		{"UNKNOWN", "observation_unavailable", "unavailable", -1},
		{"UNKNOWN", "missing_visibility", "closed", 1},
		{"UNKNOWN", "open_window", "open", 0},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			t.Parallel()
			e := sampleEvents()
			e[4].Window, e[4].Changes = tc.window, tc.changes
			e[5].Kind, e[5].Reason = "verdict."+tc.state, tc.reason
			h := snapshot(e)
			original := slices.Clone(h.Events)
			want := Projection{sampleOperation, 4, tc.state, true, tc.window, tc.changes, tc.reason, ""}
			for range 2 {
				ops, err := Replay(h)
				if err != nil || len(ops) != 1 || ops[0] != want || !slices.Equal(original, h.Events) {
					t.Fatalf("replay drift: %+v %v", ops, err)
				}
			}
		})
	}
}

func TestReplayRejectsInvalidHistory(t *testing.T) {
	invalid := func(h History) {
		t.Helper()
		if got, err := Replay(h); !errors.Is(err, ErrHistory) || got != nil {
			t.Fatalf("accepted invalid journal: %+v", got)
		}
	}
	for _, alter := range []func(*History){
		func(h *History) { h.Events[0].OccurredUS++ },
		func(h *History) { h.AsOfUS++ },
		func(h *History) { h.Stream = sampleOperation },
		func(h *History) { h.Checksum = "" },
		func(h *History) { h.Events = h.Events[:4] },
		func(h *History) { h.Schema = "unknown" },
	} {
		h := snapshot(sampleEvents())
		alter(&h)
		invalid(h)
	}
	// Validate semantic invariants even for internally consistent encodings.
	for _, alter := range []func([]Event){
		func(e []Event) { e[1].Seq++ },
		func(e []Event) { e[1].Seq = 1 },
		func(e []Event) { e[2].Stage++ },
		func(e []Event) { e[4].Operation = sampleStream },
		func(e []Event) { e[2].Kind, e[2].DeadlineUS = "review.denied", 0 },
		func(e []Event) { e[2].DeadlineUS = 400 },
		func(e []Event) { e[5].Reason = "private-sentinel" },
		func(e []Event) { e[4].Window = "open" },
		func(e []Event) { e[4].Changes = 2 },
		func(e []Event) { e[4].Kind = "unknown" },
		func(e []Event) { e[0].Reason = "unexpected" },
	} {
		e := sampleEvents()
		alter(e)
		invalid(snapshot(e))
	}
	for _, n := range []int{0, 1, 5} {
		invalid(snapshot(sampleEvents()[:n]))
	}
	invalid(snapshot(make([]Event, maxHistory+1)))
}

// Serialized history must stay within the strict CLI input limit.
func TestReplaySizeAndMultipleOperations(t *testing.T) {
	var events []Event
	for i := 0; i < maxHistory/2; i++ {
		pair := sampleEvents()[:2]
		for j := range pair {
			pair[j].Seq = int64(len(events) + j + 1)
			pair[j].Operation = fmt.Sprintf("10000000-0000-4000-8000-%012d", i+1)
			pair[j].OccurredUS = 1800000000000000
			pair[j].DeadlineUS = 0
		}
		pair[0].DeadlineUS = 1810000000000000
		events = append(events, pair...)
	}
	h := snapshot(events)
	h.AsOfUS = 1800000000100000
	h.Checksum = h.checksum()
	raw, err := json.MarshalIndent(h, "", "  ")
	if err != nil || len(raw) > strictjson.MaxBytes {
		t.Fatal("archive exceeds strict CLI bound")
	}
	out, err := Replay(h)
	if err != nil || len(out) != maxHistory/2 {
		t.Fatal("full history failed")
	}
}
