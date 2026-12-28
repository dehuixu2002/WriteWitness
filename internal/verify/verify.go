// Package verify decides only what a projected ticket observation proves.
package verify

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

const (
	Schema    = "ww.verifier-input.v1"
	Confirmed = "CONFIRMED"
	Unknown   = "UNKNOWN"
	Conflict  = "CONFLICT"
	NoEffect  = "NO_EFFECT"
)

type Approval struct {
	Operation          string `json:"operation"`
	Ticket             string `json:"ticket"`
	Visibility         string `json:"visibility"`
	Body               string `json:"body"`
	Count              int    `json:"count"`
	ForbidOtherChanges bool   `json:"forbidOtherChanges"`
}

func LabApproval() Approval {
	return Approval{Operation: "demo-op", Ticket: "T-42", Visibility: "internal", Body: "Reviewed", Count: 1, ForbidOtherChanges: true}
}

// Contract comes from the trusted launcher, never from the observed change.
// Operation is the normalized ID after the observer has checked the real handle.
type Contract struct {
	Approval Approval `json:"approval"`
	Version  int      `json:"version"`
}

func LabContract() Contract { return Contract{Approval: LabApproval(), Version: 7} }

func (c Contract) Valid() bool {
	a := c.Approval
	return c.Version > 0 && c.Version <= 2147483647 && a.Operation != "" &&
		a.Ticket != "" && a.Body != "" && (a.Visibility == "internal" || a.Visibility == "public") &&
		a.Count == 1 && a.ForbidOtherChanges
}

type Baseline struct {
	Version int `json:"version"`
}

type Change struct {
	ID         string `json:"changeId"`
	Operation  string `json:"operation"`
	Kind       string `json:"kind"`
	NoteID     string `json:"noteId,omitempty"`
	Ticket     string `json:"ticket,omitempty"`
	Body       string `json:"body,omitempty"`
	Visibility string `json:"visibility,omitempty"`
	// An empty SQL value is evidence. An absent field in a JSON projection is not.
	knownEmptyBody bool
}

type changeWire struct {
	ID         string  `json:"changeId"`
	Operation  string  `json:"operation"`
	Kind       string  `json:"kind"`
	NoteID     string  `json:"noteId,omitempty"`
	Ticket     string  `json:"ticket,omitempty"`
	Body       *string `json:"body,omitempty"`
	Visibility string  `json:"visibility,omitempty"`
}

func (c Change) MarshalJSON() ([]byte, error) {
	w := changeWire{ID: c.ID, Operation: c.Operation, Kind: c.Kind, NoteID: c.NoteID, Ticket: c.Ticket, Visibility: c.Visibility}
	if c.Body != "" || c.knownEmptyBody {
		b := c.Body
		w.Body = &b
	}
	return json.Marshal(w)
}

func (c *Change) UnmarshalJSON(data []byte) error {
	var w changeWire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*c = Change{ID: w.ID, Operation: w.Operation, Kind: w.Kind, NoteID: w.NoteID, Ticket: w.Ticket, Visibility: w.Visibility}
	if w.Body != nil {
		c.ObserveBody(*w.Body)
	}
	return nil
}

func (c *Change) ObserveBody(value string) {
	c.Body = value
	c.knownEmptyBody = value == ""
}

type Observation struct {
	Source      string   `json:"source"`
	Scope       []string `json:"scope"`
	Closed      bool     `json:"targetEnforcedClose"`
	Complete    bool     `json:"completeChangeSet"`
	Attribution string   `json:"attribution"`
	RecordCount int      `json:"recordCount"`
	Missing     []string `json:"missingFields"`
	Changes     []Change `json:"changes"`
}

type Input struct {
	Schema        string      `json:"schema"`
	Authorization Approval    `json:"authorization"`
	Baseline      Baseline    `json:"baseline"`
	Observation   Observation `json:"observation"`
}

type Result struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
}

func uncertain(reason string) Result { return Result{Unknown, reason} }

// Evaluate assumes the lab's trusted projection. It never opens files or sees a case ID.
func Evaluate(input Input) (Result, error) {
	return LabContract().Evaluate(input)
}

func parseOrdinalID(id string) (uint64, bool) {
	if len(id) < 2 || id[0] != 'c' {
		return 0, false
	}
	rest := id[1:]
	if len(rest) > 1 && rest[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(rest, 10, 64)
	return n, err == nil
}

func compareChangeID(a, b string) int {
	an, aOK := parseOrdinalID(a)
	bn, bOK := parseOrdinalID(b)
	if aOK && bOK {
		return cmp.Compare(an, bn)
	}
	if aOK != bOK {
		if aOK {
			return -1
		}
		return 1
	}
	return cmp.Compare(a, b)
}

func (contract Contract) Evaluate(input Input) (Result, error) {
	a, o := input.Authorization, input.Observation
	if input.Schema != Schema || !contract.Valid() || a != contract.Approval || input.Baseline.Version != contract.Version || o.RecordCount < 0 {
		return Result{}, errors.New("unsupported lab contract")
	}
	if o.Source != "target.restricted_view" || o.Attribution != "target_stamped_operation" {
		return uncertain("untrusted_observation"), nil
	}
	if o.Changes == nil || o.Missing == nil {
		return uncertain("incomplete_history"), nil
	}
	if slices.Contains(o.Missing, "operation") || slices.Contains(o.Missing, "changeId") || slices.Contains(o.Missing, "kind") {
		return uncertain("missing_identity"), nil
	}
	unique := make(map[string]Change, len(o.Changes))
	hasMissingIdentity := false
	for _, c := range o.Changes {
		if c.ID == "" {
			return uncertain("missing_identity"), nil
		}
		if prev, ok := unique[c.ID]; ok && prev != c {
			return uncertain("inconsistent_change"), nil
		}
		unique[c.ID] = c
		if c.Operation == "" || c.Kind == "" {
			hasMissingIdentity = true
		}
	}
	// A trusted contradiction can be proven even before the window closes or
	// while another row lacks attribution. Sort ordinal IDs numerically so page
	// ordering cannot change the first reported reason.
	ids := make([]string, 0, len(unique))
	for id, c := range unique {
		if c.Operation == a.Operation && c.Kind != "" {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, compareChangeID)
	missing := ""
	for _, id := range ids {
		c := unique[id]
		if c.Kind != "note.created" {
			return Result{Conflict, "collateral_change"}, nil
		}
		fields := []struct{ name, got, want string }{
			{"ticket", c.Ticket, a.Ticket}, {"visibility", c.Visibility, a.Visibility}, {"body", c.Body, a.Body},
		}
		for _, f := range fields {
			knownEmpty := f.name == "body" && c.knownEmptyBody
			if (f.got == "" && !knownEmpty) || slices.Contains(o.Missing, f.name) {
				if missing == "" {
					missing = "missing_" + f.name
				}
			} else if f.got != f.want {
				return Result{Conflict, "wrong_" + f.name}, nil
			}
		}
		if c.NoteID == "" && missing == "" {
			missing = "missing_note_id"
		}
	}
	if len(ids) > 1 {
		return Result{Conflict, "duplicate_creation"}, nil
	}
	if hasMissingIdentity {
		return uncertain("missing_identity"), nil
	}
	if missing != "" {
		return uncertain(missing), nil
	}
	if len(o.Missing) > 0 {
		return uncertain("missing_fields"), nil
	}
	if !slices.Contains(o.Scope, "notes") || !slices.Contains(o.Scope, "ticket.status") {
		return uncertain("incomplete_scope"), nil
	}
	if !o.Complete || len(unique) != o.RecordCount {
		return uncertain("incomplete_history"), nil
	}
	if !o.Closed {
		return uncertain("open_window"), nil
	}
	if len(ids) == 0 {
		return Result{NoEffect, "final_empty"}, nil
	}
	return Result{Confirmed, "exact_change"}, nil
}
