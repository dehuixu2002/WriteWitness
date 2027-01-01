package proposal

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

const (
	HistorySchema = "ww.journal.v1"
	maxHistory    = 128
)

var ErrHistory = errors.New("invalid or incomplete journal")

// History is an offline, redacted snapshot of one workspace/run. Its stream
// UUID is opaque. Neither timestamps nor operation IDs determine commit order.
type History struct {
	Schema   string  `json:"schema"`
	Stream   string  `json:"stream"`
	Head     int64   `json:"head"`
	AsOfUS   int64   `json:"asOfUs"`
	Checksum string  `json:"checksum"`
	Events   []Event `json:"events"`
}

type Event struct {
	Seq        int64  `json:"seq"`
	Operation  string `json:"operation"`
	Stage      int    `json:"stage"`
	Kind       string `json:"kind"`
	OccurredUS int64  `json:"occurredUs"`
	DeadlineUS int64  `json:"deadlineUs"`
	Window     string `json:"window"`
	Changes    int    `json:"changes"`
	Reason     string `json:"reason"`
}

// Version is the proposal's public revision. Stage numbers order individual
// facts inside a transition and do not grant any execution authority.
type Projection struct {
	Operation   string `json:"operation"`
	Version     int    `json:"version"`
	State       string `json:"state"`
	Claimed     bool   `json:"claimed"`
	Window      string `json:"window"`
	Changes     int    `json:"changes"`
	Reason      string `json:"reason"`
	Disposition string `json:"disposition,omitempty"`
}

type lifecycle struct {
	Projection
	stage    int
	deadline int64
}

// Match the database's canonical integer/UUID/enum representation. This
// checksum detects edits relative to a trusted head, not a replacement archive.
func (h History) checksum() string {
	prev := ""
	for _, e := range h.Events {
		line := fmt.Sprintf("%s|%s|%d|%s|%d|%s|%d|%d|%s|%d|%s", prev, h.Stream, e.Seq,
			e.Operation, e.Stage, e.Kind, e.OccurredUS, e.DeadlineUS, e.Window, e.Changes, e.Reason)
		prev = fmt.Sprintf("%x", sha256.Sum256([]byte(line)))
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s|%d", prev, h.AsOfUS))))
}

// Replay never consults a clock, database, live policy, grader or target.
// Return no partial projection if any event fails validation.
func Replay(h History) ([]Projection, error) {
	if h.Schema != HistorySchema || !handlePattern.MatchString(h.Stream) || h.Head < 1 ||
		h.Head > maxHistory || h.Head != int64(len(h.Events)) || h.AsOfUS <= 0 || h.Checksum != h.checksum() {
		return nil, ErrHistory
	}
	states := make(map[string]*lifecycle)
	var order []*lifecycle
	paired := ""
	for i, e := range h.Events {
		if e.Seq != int64(i+1) || !handlePattern.MatchString(e.Operation) || e.OccurredUS <= 0 ||
			(paired != "" && paired != e.Operation) {
			return nil, ErrHistory
		}
		s := states[e.Operation]
		if s == nil {
			s = &lifecycle{Projection: Projection{Operation: e.Operation, Changes: -1}}
			states[e.Operation] = s
			order = append(order, s)
		}
		if !s.advance(e) {
			return nil, ErrHistory
		}
		// Creation/policy and observation/verdict are atomic pairs.
		paired = ""
		if e.Stage == 1 || e.Kind == "readback.observed" {
			paired = e.Operation
		}
	}
	if paired != "" {
		return nil, ErrHistory
	}
	out := make([]Projection, 0, len(order))
	for _, s := range order {
		if (s.State == "PENDING" || s.State == "APPROVED") && s.deadline <= h.AsOfUS {
			s.State = "EXPIRED"
		}
		out = append(out, s.Projection)
	}
	return out, nil
}

func (s *lifecycle) advance(e Event) bool {
	if e.Stage != s.stage+1 || (!strings.HasPrefix(e.Kind, "verdict.") && e.Reason != "") ||
		(e.Kind != "readback.observed" && (e.Window != "" || e.Changes != -1)) ||
		(e.Kind != "proposal.created" && e.Kind != "review.approved" && e.DeadlineUS != 0) {
		return false
	}
	s.stage = e.Stage
	switch e.Stage {
	case 1:
		s.deadline = e.DeadlineUS
		return e.Kind == "proposal.created" && s.deadline > 0
	case 2:
		s.Version, s.State = 1, "PENDING"
		return e.Kind == "policy.review_required"
	case 3:
		s.Version = 2
		if e.Kind == "review.denied" {
			s.State = "DENIED"
			return true
		}
		if e.Kind != "review.approved" || e.DeadlineUS <= 0 || e.DeadlineUS > s.deadline {
			return false
		}
		s.State, s.deadline = "APPROVED", e.DeadlineUS
	case 4:
		if e.Kind != "dispatch.claimed" || s.State != "APPROVED" {
			return false
		}
		s.Version, s.State, s.Claimed = 3, "DISPATCHING", true
	case 5, 7, 9, 11, 13:
		if s.Disposition != "" || (e.Stage > 5 && s.State != verify.Unknown) {
			return false
		}
		if e.Kind == "review.required" && s.State == verify.Unknown {
			s.Disposition = "required"
			return true
		}
		if e.Stage == 13 || e.Kind != "readback.observed" {
			return false
		}
		s.Window, s.Changes = e.Window, e.Changes
		return (s.Window == "unavailable" && s.Changes == -1) ||
			((s.Window == "closed" || s.Window == "open") && s.Changes >= 0 && s.Changes <= 2)
	case 6, 8, 10, 12, 14:
		if s.Disposition == "required" {
			if e.Kind != "review.acknowledged" {
				return false
			}
			s.Disposition = "acknowledged"
			s.Version++
			return true
		}
		if e.Stage == 14 {
			return false
		}
		outcome, ok := strings.CutPrefix(e.Kind, "verdict.")
		if !ok || !s.supports(outcome, e.Reason) {
			return false
		}
		s.State, s.Reason, s.Version = outcome, e.Reason, s.Version+1
	default:
		return false
	}
	return true
}

func (s *lifecycle) supports(verdict, reason string) bool {
	if s.Window == "unavailable" {
		return verdict == verify.Unknown && reason == "observation_unavailable"
	}
	switch verdict {
	case verify.Confirmed:
		return s.Window == "closed" && s.Changes == 1 && reason == "exact_change"
	case verify.NoEffect:
		return s.Window == "closed" && s.Changes == 0 && reason == "final_empty"
	case verify.Conflict:
		switch reason {
		case "duplicate_creation":
			return s.Changes == 2
		case "wrong_ticket", "wrong_visibility", "wrong_body", "collateral_change":
			return s.Changes > 0
		}
	case verify.Unknown:
		switch reason {
		case "open_window":
			return s.Window == "open"
		case "missing_ticket", "missing_body", "missing_visibility", "incomplete_scope", "incomplete_history",
			"missing_identity", "missing_note_id", "inconsistent_change", "untrusted_observation", "missing_fields":
			return true
		}
	}
	return false
}
