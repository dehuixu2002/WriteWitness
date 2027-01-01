// Package proposal binds scoped requests to review, one-use execution and status.
package proposal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/dehuixu2002/WriteWitness/internal/policy"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

var (
	ErrInvalid     = errors.New("invalid_arguments")
	ErrEnrollment  = errors.New("invalid_enrollment")
	ErrExpired     = errors.New("task_expired")
	ErrMismatch    = errors.New("binding_mismatch")
	ErrUnavailable = errors.New("operation_unavailable")
	ErrDenied      = errors.New("policy_denied")
	ErrStore       = errors.New("storage_unavailable")
	identifier     = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,80}$`)
	handlePattern  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

// Enrollment is delivered by the trusted launcher. No field is sourced from tool input.
type Enrollment struct {
	Workspace     string `json:"workspace"`
	Subject       string `json:"subject"`
	Role          string `json:"role"`
	Run           string `json:"run"`
	Task          string `json:"task"`
	Slot          string `json:"slot"`
	Route         string `json:"route"`
	ToolRevision  string `json:"toolRevision"`
	Verifier      string `json:"verifier"`
	TargetVersion int64  `json:"targetVersion"`
	PolicyEpoch   int64  `json:"policyEpoch"`
	ExpiresAt     int64  `json:"expiresAt"`
}

type Note struct {
	Ticket     string `json:"ticket"`
	Visibility string `json:"visibility"`
	Body       string `json:"body"`
}

type Reference struct {
	Operation string `json:"operation"`
}
type Status struct {
	Operation string `json:"operation"`
	State     string `json:"state"`
	Claimed   bool   `json:"claimed"`
	Next      string `json:"next"`
}

type slot struct{ workspace, run, task, name string }
type binding struct {
	slot     slot
	identity string
	expires  int64
}
type Store interface {
	createOrRead(context.Context, binding, string) (string, error)
	lookup(context.Context, binding, string) (string, error)
}
type Service struct {
	contract verify.Contract
	target   Target
	policy   *policy.Policy
	actor    Enrollment
	store    Store
	scope    binding
	now      func() time.Time
}

func Enroll(e Enrollment, store Store) (*Service, error) {
	return EnrollWithContract(e, store, verify.LabContract())
}

// EnrollWithContract binds a trusted profile to a proposal-only session.
func EnrollWithContract(e Enrollment, store Store, contract verify.Contract) (*Service, error) {
	if !contract.Valid() {
		return nil, ErrEnrollment
	}
	for _, id := range []string{e.Workspace, e.Subject, e.Role, e.Run, e.Task, e.Slot, e.Route, e.ToolRevision, e.Verifier} {
		if !identifier.MatchString(id) {
			return nil, ErrEnrollment
		}
	}
	if e.PolicyEpoch < 1 || e.TargetVersion < 1 || e.ExpiresAt < 1 || e.ExpiresAt > 253402300799 || store == nil {
		return nil, ErrEnrollment
	}
	rules, err := policy.ForTicket(contract.Approval.Ticket)
	if err != nil {
		return nil, ErrEnrollment
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return nil, ErrEnrollment
	}
	return &Service{contract: contract, actor: e, policy: rules, store: store, scope: binding{slot{e.Workspace, e.Run, e.Task, e.Slot}, string(raw), e.ExpiresAt}, now: time.Now}, nil
}

func (s *Service) expired() bool { return s.now().Unix() >= s.scope.expires }

// Call accepts raw arguments so duplicate or incorrectly cased keys cannot disappear
// in an SDK decode/re-encode round trip.
func (s *Service) Call(ctx context.Context, tool string, raw []byte) (Status, error) {
	if s.expired() {
		return Status{}, ErrExpired
	}
	action := policy.Write
	if tool == "note_status" {
		action = policy.Read
	}
	a := s.contract.Approval
	d := s.policy.Evaluate(s.actor.PolicyEpoch, policy.Input{Action: action, Role: s.actor.Role, Target: a.Ticket, Visibility: a.Visibility})
	if s.actor.Route != policy.Write || (action == policy.Write && d.Effect != policy.Review) || (action == policy.Read && d.Effect != policy.Allow) {
		return Status{}, ErrDenied
	}
	var handle string
	var err error
	switch tool {
	case "propose_note":
		n, bad := strictjson.Decode[Note](bytes.NewReader(raw))
		if bad != nil || n.Ticket != a.Ticket || n.Visibility != a.Visibility || len(n.Body) > s.policy.MaxBodyBytes() ||
			strings.TrimSpace(n.Body) == "" || strings.ContainsRune(n.Body, unicode.ReplacementChar) ||
			strings.IndexFunc(n.Body, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) >= 0 {
			return Status{}, ErrInvalid
		}
		// Fixed struct field order. Do not trim or normalize the stored content.
		payload, bad := json.Marshal(n)
		if bad != nil {
			return Status{}, ErrInvalid
		}
		handle, err = s.store.createOrRead(ctx, s.scope, string(payload))
	case "note_status", "execute_note":
		ref, bad := strictjson.Decode[Reference](bytes.NewReader(raw))
		if bad != nil || !handlePattern.MatchString(ref.Operation) {
			return Status{}, ErrInvalid
		}
		handle = ref.Operation
	default:
		return Status{}, ErrInvalid
	}
	var state string
	if err == nil {
		state, err = s.store.lookup(ctx, s.scope, handle)
	}
	if s.expired() {
		return Status{}, ErrExpired
	}
	if err != nil {
		switch err {
		case ErrMismatch, ErrUnavailable, ErrExpired:
			return Status{}, err
		default:
			return Status{}, ErrStore
		}
	}
	if !handlePattern.MatchString(handle) {
		return Status{}, ErrStore
	}
	if tool == "execute_note" && state == "APPROVED" && s.target != nil {
		state, err = s.dispatch(ctx, handle)
		if err != nil {
			return Status{}, err
		}
	}
	next := map[string]string{
		"PENDING": "await_review", "APPROVED": "await_dispatch", "DISPATCHING": "observe_only",
		"DENIED": "stop", "STALE": "request_new_review", "EXPIRED": "stop",
		"CONFIRMED": "stop", "NO_EFFECT": "stop", "CONFLICT": "stop", "UNKNOWN": "observe_only",
	}[state]
	if next == "" {
		return Status{}, ErrStore
	}
	return Status{Operation: handle, State: state, Next: next, Claimed: state == "DISPATCHING" || state == "CONFIRMED" || state == "CONFLICT" || state == "NO_EFFECT" || state == "UNKNOWN"}, nil
}
