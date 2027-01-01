// Package readback observes one isolated PostgreSQL ticket window. Only the
// restricted observer login belongs here. Transport replies are never inputs.
package readback

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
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

const windowMetaQuery = `SELECT run_id::text, operation_id, baseline_version, sealed, record_count
    FROM lab_api.observed_window
    WHERE run_id=$1::text::uuid AND operation_id=$2 AND baseline_version=$3`

// Keyset pagination enumerates the entire active run window so background and
// masked-attribution rows cannot be hidden by an operation filter.
const changePageQuery = `SELECT change_id, source, operation_id, kind, ticket, visibility, body
    FROM lab_api.observed_changes
    WHERE run_id=$1::text::uuid AND change_id>$2
    ORDER BY change_id LIMIT $3`

// Evidence preserves the window state and a bounded count of reliably attributed
// self-operation changes from the same snapshot. -1 means unavailable and 2 means two or more.
type Evidence struct {
	Result  verify.Result
	Window  string
	Changes int
}

func (w Window) Inspect(ctx context.Context, db *pgx.Conn) verify.Result {
	return w.Observe(ctx, db).Result
}

func (w Window) Observe(ctx context.Context, db *pgx.Conn) Evidence {
	return w.ObserveWithBudget(ctx, db, DefaultBudget()).Evidence()
}

// ObserveWithBudget reads metadata and keyset pages inside a single read-only
// repeatable-read snapshot, releasing it before returning to the caller.
func (w Window) ObserveWithBudget(ctx context.Context, db *pgx.Conn, budget PageBudget) Merged {
	if !w.contract.Valid() || !ready(db) || w.run == "" || w.operation == "" || !budget.valid() {
		return unavailableMerged()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return unavailableMerged()
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = tx.Rollback(cleanup)
	}()
	var meta WindowMeta
	err = tx.QueryRow(ctx, windowMetaQuery, w.run, w.operation, w.contract.Version).
		Scan(&meta.Run, &meta.Handle, &meta.Baseline, &meta.Sealed, &meta.Total)
	if err != nil || !strings.EqualFold(meta.Run, w.run) || meta.Handle != w.operation || meta.Baseline != int64(w.contract.Version) {
		return unavailableMerged()
	}
	fetch := func(ctx context.Context, after int64, limit int) (Page, error) {
		rows, err := tx.Query(ctx, changePageQuery, w.run, after, limit)
		if err != nil {
			return Page{}, err
		}
		defer rows.Close()
		raw := make([]ProjectedChange, 0, min(limit, budget.PageSize+1))
		for rows.Next() {
			var c ProjectedChange
			if err := rows.Scan(&c.ID, &c.Source, &c.Operation, &c.Kind, &c.Ticket, &c.Visibility, &c.Body); err != nil {
				return Page{}, err
			}
			raw = append(raw, c)
		}
		if err := rows.Err(); err != nil {
			return Page{}, err
		}
		end := len(raw) <= budget.PageSize
		if !end {
			raw = raw[:budget.PageSize]
		}
		var next int64
		if len(raw) > 0 {
			next = raw[len(raw)-1].ID
		}
		return Page{Rows: raw, Next: next, End: end}, nil
	}
	return mergePages(ctx, meta, w.contract, budget, fetch)
}
