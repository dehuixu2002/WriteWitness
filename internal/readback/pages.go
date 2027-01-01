package readback

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

// PageBudget bounds pagination, deduplication and byte consumption when
// observing a single target window.
type PageBudget struct {
	PageSize  int
	MaxPages  int
	MaxUnique int
	MaxBytes  int
}

func DefaultBudget() PageBudget {
	return PageBudget{PageSize: 8, MaxPages: 8, MaxUnique: 64, MaxBytes: verify.MaxBytes}
}

func (b PageBudget) valid() bool {
	return b.PageSize > 0 && b.MaxPages > 0 && b.MaxUnique > 0 && b.MaxBytes > 0
}

// WindowMeta is the authoritative snapshot header for one target window.
type WindowMeta struct {
	Run      string
	Handle   string
	Baseline int64
	Sealed   bool
	Total    int64
}

// ProjectedChange is one row from the restricted observer view. Nil pointers
// denote SQL NULL (absent or masked), distinct from an observed empty string.
type ProjectedChange struct {
	ID         int64
	Source     *string
	Operation  *string
	Kind       *string
	Ticket     *string
	Visibility *string
	Body       *string
}

type Page struct {
	Rows []ProjectedChange
	Next int64
	End  bool
}

type Coverage struct {
	Unique     int
	Attributed int
	Unresolved int
	Complete   bool
}

// Merged carries both the verifier result and bounded coverage/audit facts.
type Merged struct {
	Input    verify.Input
	Coverage Coverage
	Window   string
	Changes  int
	Result   verify.Result
	JSON     []byte
}

func (m Merged) Evidence() Evidence {
	return Evidence{Result: m.Result, Window: m.Window, Changes: m.Changes}
}

type PageFetcher func(ctx context.Context, after int64, limit int) (Page, error)

func unavailableMerged() Merged {
	return Merged{
		Window:  "unavailable",
		Changes: -1,
		Result:  verify.Result{Verdict: verify.Unknown, Reason: "observation_unavailable"},
	}
}

func otherOperation(self string) string {
	if self == "non-lab-operation" {
		return "other-operation"
	}
	return "non-lab-operation"
}

func equalStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameProjected(a, b ProjectedChange) bool {
	return a.ID == b.ID &&
		equalStringPtr(a.Source, b.Source) &&
		equalStringPtr(a.Operation, b.Operation) &&
		equalStringPtr(a.Kind, b.Kind) &&
		equalStringPtr(a.Ticket, b.Ticket) &&
		equalStringPtr(a.Visibility, b.Visibility) &&
		equalStringPtr(a.Body, b.Body)
}

func ptrBytes(s *string) int {
	if s == nil {
		return 0
	}
	return len(*s)
}

func rowBytes(r ProjectedChange) int {
	return 32 + ptrBytes(r.Source) + ptrBytes(r.Operation) + ptrBytes(r.Kind) +
		ptrBytes(r.Ticket) + ptrBytes(r.Visibility) + ptrBytes(r.Body)
}

func mergePages(ctx context.Context, meta WindowMeta, contract verify.Contract, budget PageBudget, fetch PageFetcher) Merged {
	if !contract.Valid() || !budget.valid() || fetch == nil ||
		meta.Run == "" || meta.Handle == "" || meta.Baseline != int64(contract.Version) ||
		meta.Total < 0 || meta.Total > math.MaxInt {
		return unavailableMerged()
	}
	state := "open"
	if meta.Sealed {
		state = "closed"
	}
	unique := make(map[int64]ProjectedChange)
	attributed, unresolved, rawBytes := 0, 0, 0
	var after int64
	reachedEnd, incomplete := false, false
	early := func(reason string) Merged {
		return Merged{
			Coverage: Coverage{Unique: len(unique), Attributed: attributed, Unresolved: unresolved, Complete: false},
			Window:   state,
			Changes:  min(attributed, 2),
			Result:   verify.Result{Verdict: verify.Unknown, Reason: reason},
		}
	}
	for pageIdx := 0; pageIdx < budget.MaxPages; pageIdx++ {
		if ctx.Err() != nil {
			if pageIdx == 0 {
				return unavailableMerged()
			}
			incomplete = true
			break
		}
		p, err := fetch(ctx, after, budget.PageSize+1)
		if err != nil {
			if pageIdx == 0 {
				return unavailableMerged()
			}
			incomplete = true
			break
		}
		var maxID int64
		for _, r := range p.Rows {
			rawBytes += rowBytes(r)
			if rawBytes > budget.MaxBytes {
				incomplete = true
				break
			}
			if r.ID <= 0 {
				return early("missing_identity")
			}
			if r.ID > maxID {
				maxID = r.ID
			}
			if r.Source != nil {
				if *r.Source == "background" && r.Operation != nil {
					return early("inconsistent_change")
				}
				if *r.Source == "operation" && r.Operation != nil && *r.Operation != meta.Handle {
					return early("inconsistent_change")
				}
			}
			if prev, ok := unique[r.ID]; ok {
				if !sameProjected(prev, r) {
					return early("inconsistent_change")
				}
				continue
			}
			if len(unique) >= budget.MaxUnique {
				incomplete = true
				break
			}
			unique[r.ID] = r
			switch {
			case r.Source != nil && *r.Source == "operation" && r.Operation != nil && *r.Operation == meta.Handle:
				attributed++
			case r.Source != nil && *r.Source == "background":
				// Target-proven unrelated activity counts toward window totals only.
			default:
				unresolved++
			}
		}
		if incomplete {
			break
		}
		if p.End {
			reachedEnd = true
			break
		}
		next := p.Next
		if next == 0 {
			next = maxID
		}
		if next <= after {
			incomplete = true
			break
		}
		after = next
		if pageIdx == budget.MaxPages-1 {
			incomplete = true
		}
	}
	ids := make([]int64, 0, len(unique))
	for id := range unique {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	a := contract.Approval
	otherOp := otherOperation(a.Operation)
	changes := make([]verify.Change, 0, len(ids))
	for _, id := range ids {
		r := unique[id]
		ordinal := strconv.FormatInt(id, 10)
		c := verify.Change{ID: "c" + ordinal, NoteID: "n" + ordinal}
		switch {
		case r.Source != nil && *r.Source == "operation" && r.Operation != nil && *r.Operation == meta.Handle:
			c.Operation = a.Operation
		case r.Source != nil && *r.Source == "background":
			c.Operation = otherOp
		default:
			c.Operation = ""
		}
		if r.Kind != nil {
			c.Kind = *r.Kind
		}
		if r.Ticket != nil {
			c.Ticket = *r.Ticket
		}
		if r.Visibility != nil {
			c.Visibility = *r.Visibility
		}
		if r.Body != nil {
			c.ObserveBody(*r.Body)
		}
		changes = append(changes, c)
	}
	complete := reachedEnd && !incomplete && int64(len(unique)) == meta.Total
	input := verify.Input{
		Schema:        verify.Schema,
		Authorization: a,
		Baseline:      verify.Baseline{Version: contract.Version},
		Observation: verify.Observation{
			Source:      "target.restricted_view",
			Scope:       []string{"notes", "ticket.status"},
			Closed:      meta.Sealed,
			Complete:    complete,
			Attribution: "target_stamped_operation",
			RecordCount: int(meta.Total),
			Missing:     []string{},
			Changes:     changes,
		},
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return unavailableMerged()
	}
	if len(encoded) > budget.MaxBytes {
		input.Observation.Complete = false
		complete = false
		encoded = nil
	}
	result, err := contract.Evaluate(input)
	if err != nil {
		return unavailableMerged()
	}
	return Merged{
		Input:    input,
		Coverage: Coverage{Unique: len(unique), Attributed: attributed, Unresolved: unresolved, Complete: complete},
		Window:   state,
		Changes:  min(attributed, 2),
		Result:   result,
		JSON:     encoded,
	}
}
