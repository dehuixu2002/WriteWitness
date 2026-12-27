package lab

import "fmt"

// WalkRow separates the product-facing decision from test-only counters.
// Attempts count post-review requests, including the explicit repeat.
type WalkRow struct {
	Scenario  string `json:"scenario"`
	Operation string `json:"operation"`
	Attempts  int    `json:"attempts"`
	Reply     string `json:"reply"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	Calls     int    `json:"fixtureCalls"`
	Effects   int    `json:"graderEffects"`
}

type expectation struct {
	name, reply, state, reason string
	calls, effects             int
}

// These expectations are only consulted after execution and readback.
var walkCases = []expectation{
	{"exact", "accepted", "CONFIRMED", "exact_change", 1, 1},
	{"public", "accepted", "CONFLICT", "wrong_visibility", 1, 1},
	{"before", "interrupted", "UNKNOWN", "observation_unavailable", 0, 0},
	{"after", "interrupted", "UNKNOWN", "observation_unavailable", 1, 1},
	{"race", "accepted", "CONFIRMED", "exact_change", 1, 1},
	{"changed", "blocked", "APPROVED", "invalid_arguments", 0, 0},
	{"wrong", "blocked", "APPROVED", "invalid_arguments", 0, 0},
	{"dropped", "lost_reply", "CONFIRMED", "exact_change", 1, 1},
	{"restart", "accepted", "CONFIRMED", "exact_change", 1, 1},
	{"mismatch", "accepted", "CONFLICT", "wrong_body", 1, 1},
	{"masked-internal", "accepted", "UNKNOWN", "missing_visibility", 1, 1},
	{"masked-public", "accepted", "UNKNOWN", "missing_visibility", 1, 1},
	{"refused", "tool_error", "NO_EFFECT", "final_empty", 1, 0},
	{"expired", "blocked", "EXPIRED", "task_expired", 0, 0},
	{"denied", "denied", "NO_EFFECT", "final_empty", 0, 0},
	{"alternate", "accepted", "CONFIRMED", "exact_change", 1, 1},
}

func (e expectation) check(r WalkRow) error {
	attempts := 2
	if e.name == "race" {
		attempts = 33
	}
	if r.Scenario != e.name || r.Operation == "" || r.Attempts != attempts || e.reply != r.Reply || e.state != r.State ||
		e.reason != r.Reason || e.calls != r.Calls || e.effects != r.Effects {
		return fmt.Errorf("%s: unexpected walkthrough result", e.name)
	}
	return nil
}
