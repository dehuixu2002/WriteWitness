// Package readback observes one isolated PostgreSQL ticket window. Only the
// restricted observer login belongs here. Transport replies are never inputs.
package readback

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"writewitness.local/ww/internal/verify"
)

var ErrBaseline = errors.New("target baseline unavailable")

// Window binds the controller's fresh run and approved handle to a baseline.
// Keep this value across dispatch. Capture must never run after a write.
type Window struct {
	run, operation string
	contract       verify.Contract
}

func Capture(ctx context.Context, db *pgx.Conn, run, operation string) (Window, error) {
	return CaptureWithContract(ctx, db, run, operation, verify.LabContract())
}

func CaptureWithContract(ctx context.Context, db *pgx.Conn, run, operation string, contract verify.Contract) (Window, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	w := Window{run: run, operation: operation, contract: contract}
	var version int
	if !contract.Valid() || !ready(db) || run == "" || operation == "" {
		return Window{}, ErrBaseline
	}
	err := db.QueryRow(ctx, `SELECT baseline_version FROM lab_api.observed_window
        WHERE run_id=$1::text::uuid AND operation_id=$2 AND NOT sealed AND record_count=0`,
		run, operation).Scan(&version)
	if err != nil || version != contract.Version {
		return Window{}, ErrBaseline
	}
	return w, nil
}

// Use a dedicated idle connection. A caller-owned transaction could retain an old snapshot.
func ready(db *pgx.Conn) bool {
	return db != nil && !db.IsClosed() && db.PgConn().TxStatus() == 'I' && !db.PgConn().IsBusy()
}

// Matches binds the observer capability to the proposal before persistence.
func (w Window) Matches(handle string, contract verify.Contract) bool {
	return w.run != "" && w.contract == contract && contract.Valid() && w.operation == handle
}

func (w Window) RunID() string { return w.run }

// ObserveSaved reads the original claim scope without capturing a new baseline.
// It returns evidence only, never a Window suitable for a new dispatch.
func ObserveSaved(ctx context.Context, db *pgx.Conn, run, op string, contract verify.Contract) Evidence {
	return Window{run: run, operation: op, contract: contract}.Observe(ctx, db)
}

func (w Window) Version() int64 { return int64(w.contract.Version) }

// The left join distinguishes a real empty window from an unavailable one.
// Two unique rows already prove a violation for the single-note profile.
// Do not fetch an unbounded set of duplicate writes.
const snapshot = `SELECT w.sealed, w.record_count, c.change_id, c.kind, c.ticket, c.visibility, c.body
    FROM lab_api.observed_window w
    LEFT JOIN lab_api.observed_changes c USING (run_id, operation_id)
    WHERE w.run_id=$1::text::uuid AND w.operation_id=$2 AND w.baseline_version=$3
    ORDER BY c.change_id LIMIT 2`

// Evidence preserves the window state and a bounded count from the same
// snapshot as the verdict. -1 means unavailable and 2 means two or more.
type Evidence struct {
	Result  verify.Result
	Window  string
	Changes int
}

func (w Window) Inspect(ctx context.Context, db *pgx.Conn) verify.Result {
	return w.Observe(ctx, db).Result
}

func (w Window) Observe(ctx context.Context, db *pgx.Conn) Evidence {
	unknown := Evidence{Result: verify.Result{Verdict: verify.Unknown, Reason: "observation_unavailable"}, Window: "unavailable", Changes: -1}
	if !w.contract.Valid() || !ready(db) {
		return unknown
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows, err := db.Query(ctx, snapshot, w.run, w.operation, w.contract.Version)
	if err != nil {
		return unknown
	}
	defer rows.Close()
	a := w.contract.Approval
	o := verify.Observation{
		Source: "target.restricted_view", Attribution: "target_stamped_operation",
		Scope: []string{"notes", "ticket.status"}, Missing: []string{}, Changes: []verify.Change{},
	}
	seen := false
	for rows.Next() {
		var id *int64
		var kind, ticket, visibility, body *string
		if err := rows.Scan(&o.Closed, &o.RecordCount, &id, &kind, &ticket, &visibility, &body); err != nil {
			return unknown
		}
		seen = true
		if id == nil {
			continue
		}
		if kind == nil || ticket == nil {
			return unknown
		}
		// SQL matched the real operation before normalization. Local ordinals
		// remain stable on re-read and do not expose a scenario or global ID.
		ordinal := strconv.FormatInt(*id, 10)
		c := verify.Change{ID: "c" + ordinal, NoteID: "n" + ordinal, Operation: a.Operation, Kind: *kind, Ticket: *ticket}
		if visibility != nil {
			c.Visibility = *visibility
		}
		if body != nil {
			c.ObserveBody(*body)
		}
		o.Changes = append(o.Changes, c)
	}
	if !seen || rows.Err() != nil {
		return unknown
	}
	o.Complete = len(o.Changes) == o.RecordCount
	result, err := w.contract.Evaluate(verify.Input{
		Schema: verify.Schema, Authorization: a, Baseline: verify.Baseline{Version: w.contract.Version}, Observation: o,
	})
	if err != nil {
		return unknown
	}
	state := "open"
	if o.Closed {
		state = "closed"
	}
	return Evidence{Result: result, Window: state, Changes: min(o.RecordCount, 2)}
}
