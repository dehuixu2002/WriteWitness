//go:build dbintegration

package proposal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func freshWindow(t *testing.T, ctx context.Context, controller, observer *pgx.Conn, op string, mask bool) (string, readback.Window) {
	t.Helper()
	var run string
	if err := controller.QueryRow(ctx, "SELECT lab_api.start_window($1,$2)::text", op, mask).Scan(&run); err != nil {
		t.Fatal(err)
	}
	w, err := readback.Capture(ctx, observer, run, op)
	if err != nil || w.Version() != 7 {
		t.Fatalf("baseline: %v", err)
	}
	return run, w
}

const closeSQL = "SELECT lab_api.seal_window($1::text::uuid,$2)"

func seal(t *testing.T, ctx context.Context, db *pgx.Conn, run, op string) {
	t.Helper()
	var ok bool
	if err := db.QueryRow(ctx, closeSQL, run, op).Scan(&ok); err != nil || !ok {
		t.Fatalf("seal: %v", err)
	}
}

func wantVerdict(t *testing.T, got verify.Result, verdict, reason string) {
	t.Helper()
	if got.Verdict != verdict || got.Reason != reason {
		t.Fatalf("got %+v, want %s %s", got, verdict, reason)
	}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code {
		t.Fatalf("expected SQLSTATE %s, got %v", code, err)
	}
}

func TestTargetReadback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	controller := testLogin(t, ctx, "service_controller", "ww_ticket", "WW_TEST_CONTROL")
	observer := testLogin(t, ctx, "service_observer", "ww_ticket", "WW_TEST_OBSERVER")
	writer := testLogin(t, ctx, "service_fixture", "ww_ticket", "WW_TEST_WRITER")
	peer := testLogin(t, ctx, "service_fixture", "ww_ticket", "WW_TEST_WRITER")
	offline := testLogin(t, ctx, "service_observer", "ww_ticket", "WW_TEST_OBSERVER")
	if err := offline.Close(ctx); err != nil {
		t.Fatal(err)
	}
	const op = "approved-handle"
	const write = `INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,$3,$4,$5,$6)`
	type effect struct {
		kind, ticket, visibility string
		body                     any
	}
	exact := effect{"note.created", "T-42", "internal", "Reviewed"}
	public := effect{"note.created", "T-42", "public", "Reviewed"}
	cases := []struct {
		name                string
		effects             []effect
		seal, mask, offline bool
		verdict, reason     string
	}{
		{"exact", []effect{exact}, true, false, false, verify.Confirmed, "exact_change"},
		{"public", []effect{public}, true, false, false, verify.Conflict, "wrong_visibility"},
		{"changed", []effect{{"note.created", "T-42", "internal", "Reviewed "}}, true, false, false, verify.Conflict, "wrong_body"},
		{"duplicate", []effect{exact, exact}, true, false, false, verify.Conflict, "duplicate_creation"},
		{"open-empty", nil, false, false, false, verify.Unknown, "open_window"},
		{"unavailable", []effect{exact}, true, false, true, verify.Unknown, "observation_unavailable"},
		{"final-empty", nil, true, false, false, verify.NoEffect, "final_empty"},
		{"open-match", []effect{exact}, false, false, false, verify.Unknown, "open_window"},
		{"wrong-ticket", []effect{{"note.created", "T-99", "internal", "Reviewed"}}, true, false, false, verify.Conflict, "wrong_ticket"},
		{"collateral", []effect{exact, {"status.changed", "T-42", "internal", nil}}, true, false, false, verify.Conflict, "collateral_change"},
		{"masked-internal", []effect{exact}, true, true, false, verify.Unknown, "missing_visibility"},
		{"masked-public", []effect{public}, true, true, false, verify.Unknown, "missing_visibility"},
		{"empty-body", []effect{{"note.created", "T-42", "internal", ""}}, true, false, false, verify.Conflict, "wrong_body"},
		{"missing-body", []effect{{"note.created", "T-42", "internal", nil}}, true, false, false, verify.Unknown, "missing_body"},
		{"public-before-empty", []effect{public, {"note.created", "T-42", "internal", ""}}, true, false, false, verify.Conflict, "wrong_visibility"},
		{"collateral-before-empty", []effect{{"status.changed", "T-42", "internal", nil}, {"note.created", "T-42", "internal", ""}}, true, false, false, verify.Conflict, "collateral_change"},
	}
	attempted, unsupported := 0, 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run, w := freshWindow(t, ctx, controller, observer, op, tc.mask)
			for _, e := range tc.effects {
				if _, err := writer.Exec(ctx, write, run, op, e.kind, e.ticket, e.visibility, e.body); err != nil {
					t.Fatal(err)
				}
			}
			if tc.seal {
				seal(t, ctx, writer, run, op)
			}
			src := observer
			if tc.offline {
				src = offline
			}
			result := w.Inspect(ctx, src)
			wantVerdict(t, result, tc.verdict, tc.reason)
			if w.Inspect(ctx, src) != result {
				t.Fatal("re-read changed verdict")
			}
			if tc.seal || len(tc.effects) > 0 {
				if _, err := readback.Capture(ctx, observer, run, op); !errors.Is(err, readback.ErrBaseline) {
					t.Fatal("late baseline accepted")
				}
			}
			// Negative control: treat any successful INSERT as confirmation.
			// Count scenarios rather than individual rows or repeated reads.
			if len(tc.effects) > 0 {
				attempted++
				if tc.verdict != verify.Confirmed {
					unsupported++
				}
			}
		})
	}
	if t.Failed() {
		return
	}
	t.Logf("%d verdict/reason pairs, %d of %d successful-insert cases would be unsupported confirmations", len(cases), unsupported, attempted)

	run, w := freshWindow(t, ctx, controller, observer, op, false)
	if _, err := readback.Capture(ctx, observer, run, "other"); !errors.Is(err, readback.ErrBaseline) {
		t.Fatal("foreign operation accepted")
	}
	if _, err := readback.Capture(ctx, writer, run, op); !errors.Is(err, readback.ErrBaseline) {
		t.Fatal("fixture read baseline")
	}
	if _, err := peer.Exec(ctx, "SET lock_timeout='100ms'"); err != nil {
		t.Fatal(err)
	}
	appendNote := `INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created','T-42','internal','Reviewed')`
	// Hold the first write open. A second session cannot close past it.
	tx, err := writer.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, appendNote, run, op); err != nil {
		t.Fatal(err)
	}
	_, err = peer.Exec(ctx, closeSQL, run, op)
	wantCode(t, err, "55P03")
	wantVerdict(t, w.Inspect(ctx, observer), verify.Unknown, "open_window")
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	seal(t, ctx, peer, run, op)
	wantVerdict(t, w.Inspect(ctx, observer), verify.Confirmed, "exact_change")

	// Switch runs while retaining the handle. An old snapshot cannot
	// borrow the new window's closure. Reverse the lock order this time.
	run, next := freshWindow(t, ctx, controller, observer, op, false)
	wantVerdict(t, w.Inspect(ctx, observer), verify.Unknown, "observation_unavailable")
	tx, err = writer.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, closeSQL, run, op); err != nil {
		t.Fatal(err)
	}
	_, err = peer.Exec(ctx, appendNote, run, op)
	wantCode(t, err, "55P03")
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = peer.Exec(ctx, appendNote, run, op)
	wantCode(t, err, "44000")
	wantVerdict(t, next.Inspect(ctx, observer), verify.NoEffect, "final_empty")
}
