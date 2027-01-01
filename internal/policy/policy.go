// Package policy compiles finite rules into an immutable decision table.
// There are no handles, credentials, grants or storage dependencies here.
package policy

import (
	"bytes"
	_ "embed"
	"errors"
	"io"
	"regexp"
	"slices"

	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
)

const (
	Write  = "ticket.add_note"
	Read   = "operation.read"
	Deny   = "deny"
	Review = "require_approval"
	Allow  = "allow"
)

var (
	roles        = []string{"assistant", "reviewer"}
	targets      = []string{"T-42", "T-99"}
	ticketID     = regexp.MustCompile(`^T-[0-9]{1,32}$`)
	visibilities = []string{"internal", "public"}
	ruleName     = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	errPolicy    = errors.New("invalid policy document")
	//go:embed default.json
	defaults []byte
)

type Limits struct {
	Writes  int `json:"maxWritesPerTask"`
	Seconds int `json:"approvalSeconds"`
	Body    int `json:"maxBodyBytes"`
}
type rule struct {
	ID         string   `json:"id"`
	Action     string   `json:"action"`
	Roles      []string `json:"roles,omitempty"`
	Targets    []string `json:"targets,omitempty"`
	Visibility []string `json:"visibility,omitempty"`
	Effect     string   `json:"effect"`
}
type document struct {
	Schema   string `json:"schema"`
	Revision int64  `json:"revision"`
	Default  string `json:"default"`
	Limits   Limits `json:"limits"`
	Rules    []rule `json:"rules"`
}
type Input struct {
	Action     string `json:"action"`
	Role       string `json:"role"`
	Target     string `json:"target"`
	Visibility string `json:"visibility"`
}
type Decision struct {
	Effect  string   `json:"effect"`
	Reason  string   `json:"reason"`
	Matches []string `json:"matches"`
}
type Row struct {
	Input
	Decision
}
type Report struct {
	Revision     int64    `json:"revision"`
	Limits       Limits   `json:"limits"`
	Rows         []Row    `json:"rows"`
	OverlapCount int      `json:"overlapCount"`
	Shadowed     []string `json:"shadowed"`
}
type Policy struct {
	targets  []string
	revision int64
	limits   Limits
	table    map[Input]Decision
	shadowed []string
}

func Default() (*Policy, error) { return Compile(bytes.NewReader(defaults)) }

func validSet(values, domain []string) bool {
	if values == nil {
		return true
	}
	if len(values) == 0 || len(values) > len(domain) {
		return false
	}
	for i, v := range values {
		if !slices.Contains(domain, v) || slices.Contains(values[:i], v) {
			return false
		}
	}
	return true
}

func matches(set []string, value string) bool { return set == nil || slices.Contains(set, value) }
func (r rule) applies(q Input) bool {
	return q.Action == r.Action && matches(r.Roles, q.Role) && matches(r.Targets, q.Target) && matches(r.Visibility, q.Visibility)
}

func domain(targets []string) []Input {
	var out []Input
	for _, action := range []string{Write, Read} {
		for _, role := range roles {
			for _, target := range targets {
				for _, visibility := range visibilities {
					out = append(out, Input{action, role, target, visibility})
				}
			}
		}
	}
	return out
}

// ForTicket substitutes the launcher's one ticket in the embedded profile.
// Never expand the set of allowed tickets or relax the public-note deny rule.
func ForTicket(ticket string) (*Policy, error) {
	if !ticketID.MatchString(ticket) || ticket == targets[1] {
		return nil, errPolicy
	}
	d, err := strictjson.Decode[document](bytes.NewReader(defaults))
	if err != nil {
		return nil, errPolicy
	}
	for _, r := range d.Rules {
		for i, target := range r.Targets {
			if target == targets[0] {
				r.Targets[i] = ticket
			}
		}
	}
	return compile(d, []string{ticket, targets[1]})
}

func Compile(r io.Reader) (*Policy, error) {
	d, err := strictjson.Decode[document](r)
	if err != nil {
		return nil, errPolicy
	}
	return compile(d, targets)
}

func compile(d document, targets []string) (*Policy, error) {
	if d.Schema != "ww.policy.v1" || d.Revision < 1 || d.Default != Deny || len(d.Rules) > 128 ||
		d.Limits.Writes != 1 || d.Limits.Seconds < 1 || d.Limits.Seconds > 3600 || d.Limits.Body < 1 || d.Limits.Body > 512 {
		return nil, errPolicy
	}
	rank := map[string]int{Deny: 3, Review: 2, Allow: 1}
	seen := map[string]bool{}
	for _, rule := range d.Rules {
		if !ruleName.MatchString(rule.ID) || seen[rule.ID] || rank[rule.Effect] == 0 ||
			(rule.Action != Write && rule.Action != Read) || !validSet(rule.Roles, roles) ||
			!validSet(rule.Targets, targets) || !validSet(rule.Visibility, visibilities) {
			return nil, errPolicy
		}
		if rule.Action == Write && rule.Effect != Deny && (rule.Roles == nil || rule.Targets == nil || rule.Visibility == nil) {
			return nil, errPolicy
		}
		seen[rule.ID] = true
	}
	p := &Policy{targets: targets, revision: d.Revision, limits: d.Limits, table: map[Input]Decision{}, shadowed: []string{}}
	effective := map[string]bool{}
	for _, q := range domain(p.targets) {
		decision := Decision{Effect: Deny, Reason: "default_deny", Matches: []string{}}
		best := 0
		for _, rule := range d.Rules {
			if !rule.applies(q) {
				continue
			}
			decision.Matches = append(decision.Matches, rule.ID)
			if rank[rule.Effect] > best {
				best = rank[rule.Effect]
				decision.Effect = rule.Effect
				decision.Reason = "matched_rule"
			}
		}
		slices.Sort(decision.Matches)
		for _, rule := range d.Rules {
			if rule.applies(q) && rank[rule.Effect] == best {
				effective[rule.ID] = true
			}
		}
		if q.Action == Write && decision.Effect == Allow {
			decision.Effect = Review
			decision.Reason = "write_requires_review"
		}
		p.table[q] = decision
	}
	for id := range seen {
		if !effective[id] {
			p.shadowed = append(p.shadowed, id)
		}
	}
	slices.Sort(p.shadowed)
	return p, nil
}

func (p *Policy) Evaluate(revision int64, q Input) Decision {
	if p == nil || revision != p.revision {
		return Decision{Deny, "inactive_policy", []string{}}
	}
	d, ok := p.table[q]
	if !ok {
		return Decision{Deny, "outside_domain", []string{}}
	}
	d.Matches = slices.Clone(d.Matches)
	return d
}

func (p *Policy) MaxBodyBytes() int { return p.limits.Body }

func (p *Policy) Simulate() Report {
	out := Report{Revision: p.revision, Limits: p.limits, Shadowed: slices.Clone(p.shadowed)}
	for _, q := range domain(p.targets) {
		d := p.Evaluate(p.revision, q)
		out.Rows = append(out.Rows, Row{q, d})
		if len(d.Matches) > 1 {
			out.OverlapCount++
		}
	}
	return out
}
