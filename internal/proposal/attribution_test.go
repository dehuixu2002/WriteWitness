//go:build dbintegration

package proposal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
)

type attrStub struct {
	window      readback.Window
	writer      *pgx.Conn
	run         string
	expected    Note
	version     int64
	calls       atomic.Int32
	skipInsert  bool
	sealAfter   bool
	inserted    chan struct{}
	allowCommit <-chan struct{}
	committed   chan struct{}
}

func (f *attrStub) Baseline() readback.Window                      { return f.window }
func (f *attrStub) Version(context.Context, string) (int64, error) { return f.version, nil }

func (f *attrStub) Send(ctx context.Context, id string, version int64, n Note) error {
	if f.calls.Add(1) != 1 {
		return errors.New("duplicate dispatch")
	}
	if version != f.version || n != f.expected {
		return errors.New("unexpected note")
	}
	if f.skipInsert {
		return errors.New("synthetic refusal")
	}
	if f.inserted != nil {
		tx, err := f.writer.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(context.Background())
		if _, err := tx.Exec(ctx, `INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created',$3,$4,$5)`,
			f.run, id, n.Ticket, n.Visibility, n.Body); err != nil {
			return err
		}
		close(f.inserted)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.allowCommit:
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		if f.sealAfter {
			var ok bool
			if err := f.writer.QueryRow(ctx, closeSQL, f.run, id).Scan(&ok); err != nil || !ok {
				return errors.New("seal failed")
			}
		}
		if f.committed != nil {
			close(f.committed)
		}
		return nil
	}
	_, err := f.writer.Exec(ctx, `INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created',$3,$4,$5)`,
		f.run, id, n.Ticket, n.Visibility, n.Body)
	if err != nil {
		return err
	}
	if f.sealAfter {
		var ok bool
		if err := f.writer.QueryRow(ctx, closeSQL, f.run, id).Scan(&ok); err != nil || !ok {
			return errors.New("seal failed")
		}
	}
	return nil
}

func freshAttrWindow(t *testing.T, ctx context.Context, controller, observer *pgx.Conn, op string, maskVis, maskAttr bool, contract verify.Contract) (string, readback.Window) {
	t.Helper()
	var run string
	if err := controller.QueryRow(ctx, "SELECT lab_api.start_attributed_window($1,$2,$3,$4)::text",
		op, maskVis, maskAttr, contract.Version).Scan(&run); err != nil {
		t.Fatal(err)
	}
	w, err := readback.CaptureWithContract(ctx, observer, run, op, contract)
	if err != nil {
		t.Fatalf("baseline: %v", err)
	}
	return run, w
}

func appendBg(t *testing.T, ctx context.Context, bg *pgx.Conn, run, kind, ticket string, vis, body any) {
	t.Helper()
	if _, err := bg.Exec(ctx, "SELECT lab_api.append_background_change($1::text::uuid,$2,$3,$4,$5)",
		run, kind, ticket, vis, body); err != nil {
		t.Fatal(err)
	}
}

func appendOp(t *testing.T, ctx context.Context, writer *pgx.Conn, run, op, kind, ticket string, vis, body any) {
	t.Helper()
	if _, err := writer.Exec(ctx, "INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,$3,$4,$5,$6)",
		run, op, kind, ticket, vis, body); err != nil {
		t.Fatal(err)
	}
}

func prepareAttrOp(t *testing.T, ctx context.Context, gateway, reviewer, controller, observer, writer *pgx.Conn,
	runID, verifier string, contract verify.Contract, maskVis, maskAttr bool, stub *attrStub) (Enrollment, *Service, string, []byte) {
	t.Helper()
	e := Enrollment{
		Workspace: "demo", Subject: "alice", Role: "assistant", Run: runID, Task: "task", Slot: "one",
		Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: verifier,
		TargetVersion: int64(contract.Version), PolicyEpoch: 7, ExpiresAt: time.Now().Unix() + 180,
	}
	stub.writer = writer
	stub.version = int64(contract.Version)
	stub.expected = Note{contract.Approval.Ticket, contract.Approval.Visibility, contract.Approval.Body}
	svc, err := EnrollExecutorWithContract(e, gateway, stub, contract)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(stub.expected)
	v, err := svc.Call(ctx, "propose_note", payload)
	if err != nil || v.State != "PENDING" {
		t.Fatalf("proposal: %+v %v", v, err)
	}
	op := v.Operation
	if decision, err := Decide(ctx, reviewer, op, 1, "approve"); err != nil || decision != "APPROVED" {
		t.Fatalf("decision: %s %v", decision, err)
	}
	stub.run, stub.window = freshAttrWindow(t, ctx, controller, observer, op, maskVis, maskAttr, contract)
	ref, _ := json.Marshal(Reference{op})
	return e, svc, op, ref
}

func waitRecoverOne(t *testing.T, ctx context.Context, gateway, observer *pgx.Conn, workspace, run string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		n, err := Recover(ctx, gateway, observer, workspace, run, 8)
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			return
		}
		if n != 0 {
			t.Fatalf("unexpected recovery count %d", n)
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("recovery sweep did not record one observation in time")
}

func TestAttributionAndFinality(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	gateway := testLogin(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD")
	reviewer := testLogin(t, ctx, "review_a", "ww_journal", "WW_TEST_REVIEW")
	controller := testLogin(t, ctx, "service_controller", "ww_ticket", "WW_TEST_CONTROL")
	observer := testLogin(t, ctx, "service_observer", "ww_ticket", "WW_TEST_OBSERVER")
	writer := testLogin(t, ctx, "service_fixture", "ww_ticket", "WW_TEST_WRITER")
	peer := testLogin(t, ctx, "service_fixture", "ww_ticket", "WW_TEST_WRITER")
	bg := testLogin(t, ctx, "service_background", "ww_ticket", "WW_TEST_BACKGROUND")
	bgPeer := testLogin(t, ctx, "service_background", "ww_ticket", "WW_TEST_BACKGROUND")
	grader := testLogin(t, ctx, "service_grader", "ww_ticket", "WW_TEST_GRADER")

	for _, c := range []*pgx.Conn{peer, bgPeer} {
		if _, err := c.Exec(ctx, "SET lock_timeout='150ms'"); err != nil {
			t.Fatal(err)
		}
	}
	page1 := readback.PageBudget{PageSize: 1, MaxPages: 8, MaxUnique: 64, MaxBytes: verify.MaxBytes}
	labContract := verify.LabContract()

	// A01, A02, A03 share the same accepted reply with different target provenance.
	for _, tc := range []struct {
		name, runID, wantVerdict, wantReason string
		bgRow, selfStatus, maskAttr          bool
		wantTotal, wantJournalChanges        int
	}{
		{"A01-background", "ww12-a01", verify.Confirmed, "exact_change", true, false, false, 2, 1},
		{"A02-collateral", "ww12-a02", verify.Conflict, "collateral_change", false, true, false, 2, 2},
		{"A03-masked-attribution", "ww12-a03", verify.Unknown, "missing_identity", true, false, true, 2, 0},
		{"A04-background-only", "ww12-a04", verify.NoEffect, "final_empty", true, false, false, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &attrStub{skipInsert: tc.name == "A04-background-only"}
			e, svc, op, ref := prepareAttrOp(t, ctx, gateway, reviewer, controller, observer, writer,
				tc.runID, "verifier.v1", labContract, false, tc.maskAttr, stub)
			// Insert the status row first so it occupies page 1 under PageSize=1.
			if tc.bgRow {
				appendBg(t, ctx, bg, stub.run, "status.changed", "T-42", "internal", nil)
			}
			if tc.selfStatus {
				appendOp(t, ctx, writer, stub.run, op, "status.changed", "T-42", "internal", nil)
			}
			_, err := svc.Call(ctx, "execute_note", ref)
			if tc.name == "A04-background-only" {
				if !errors.Is(err, ErrUncertain) {
					t.Fatalf("expected ErrUncertain, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			seal(t, ctx, writer, stub.run, op)
			merged := stub.window.ObserveWithBudget(ctx, observer, page1)
			wantVerdict(t, merged.Result, tc.wantVerdict, tc.wantReason)
			if merged.Input.Observation.RecordCount != tc.wantTotal || merged.Changes != tc.wantJournalChanges || !merged.Coverage.Complete {
				t.Fatalf("paged stats mismatch: total=%d changes=%d cov=%+v", merged.Input.Observation.RecordCount, merged.Changes, merged.Coverage)
			}
			res, err := svc.Inspect(ctx, op, stub.window, observer)
			if err != nil {
				t.Fatal(err)
			}
			wantVerdict(t, res, tc.wantVerdict, tc.wantReason)
			var totalRows, bgRows, selfRows int
			if err := grader.QueryRow(ctx, `SELECT count(*),
				count(*) FILTER (WHERE source='background'),
				count(*) FILTER (WHERE source='operation')
				FROM target.changes WHERE run_id=$1::text::uuid`, stub.run).Scan(&totalRows, &bgRows, &selfRows); err != nil {
				t.Fatal(err)
			}
			wantBg, wantSelf := 0, 1
			if tc.bgRow {
				wantBg = 1
			}
			if tc.name == "A04-background-only" {
				wantSelf = 0
			} else if tc.selfStatus {
				wantSelf = 2
			}
			if totalRows != tc.wantTotal || bgRows != wantBg || selfRows != wantSelf {
				t.Fatalf("grader mismatch: total=%d bg=%d self=%d", totalRows, bgRows, selfRows)
			}
			h, err := ReadHistory(ctx, gateway, e.Workspace, e.Run)
			if err != nil {
				t.Fatal(err)
			}
			ops, err := Replay(h)
			if err != nil || len(ops) != 1 || ops[0].State != tc.wantVerdict || ops[0].Reason != tc.wantReason ||
				ops[0].Changes != tc.wantJournalChanges || ops[0].Window != "closed" || !ops[0].Claimed {
				t.Fatalf("replay mismatch: %+v err=%v", ops, err)
			}
		})
	}

	// Alternate profile (T-17, Checked, v12) with background activity on page 1.
	t.Run("alt-profile-background", func(t *testing.T) {
		alt := verify.LabContract()
		alt.Approval.Ticket, alt.Approval.Body, alt.Version = "T-17", "Checked", 12
		stub := &attrStub{sealAfter: true}
		e, svc, op, ref := prepareAttrOp(t, ctx, gateway, reviewer, controller, observer, writer,
			"ww12-alt", "verifier.alt", alt, false, false, stub)
		appendBg(t, ctx, bg, stub.run, "status.changed", "T-17", "internal", nil)
		if _, err := svc.Call(ctx, "execute_note", ref); err != nil {
			t.Fatal(err)
		}
		merged := stub.window.ObserveWithBudget(ctx, observer, page1)
		wantVerdict(t, merged.Result, verify.Confirmed, "exact_change")
		if merged.Input.Observation.RecordCount != 2 || merged.Changes != 1 {
			t.Fatalf("alt mismatch: %+v", merged)
		}
		res, err := svc.Inspect(ctx, op, stub.window, observer)
		if err != nil {
			t.Fatal(err)
		}
		wantVerdict(t, res, verify.Confirmed, "exact_change")
		h, err := ReadHistory(ctx, gateway, e.Workspace, e.Run)
		if err != nil {
			t.Fatal(err)
		}
		ops, err := Replay(h)
		if err != nil || len(ops) != 1 || ops[0].State != verify.Confirmed || ops[0].Changes != 1 {
			t.Fatalf("alt replay mismatch: %+v %v", ops, err)
		}
	})

	// A05: two identical self notes split across two pages.
	t.Run("A05-cross-page-duplicate", func(t *testing.T) {
		const op = "dup-op"
		run, w := freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		appendOp(t, ctx, writer, run, op, "note.created", "T-42", "internal", "Reviewed")
		appendOp(t, ctx, writer, run, op, "note.created", "T-42", "internal", "Reviewed")
		seal(t, ctx, writer, run, op)
		m := w.ObserveWithBudget(ctx, observer, page1)
		wantVerdict(t, m.Result, verify.Conflict, "duplicate_creation")
		if m.Coverage.Unique != 2 || m.Changes != 2 || !m.Coverage.Complete {
			t.Fatalf("A05 unexpected: %+v", m)
		}
	})

	// A10: delayed commit synchronized with channels; recovery observes open UNKNOWN then CONFIRMED.
	t.Run("A10-delayed-commit", func(t *testing.T) {
		inserted := make(chan struct{})
		allowCommit := make(chan struct{})
		committed := make(chan struct{})
		// Dedicated writer and recovery gateway connections avoid sharing pgx.Conn across goroutines.
		txWriter := testLogin(t, ctx, "service_fixture", "ww_ticket", "WW_TEST_WRITER")
		recoverGW := testLogin(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD")
		stub := &attrStub{sealAfter: true, inserted: inserted, allowCommit: allowCommit, committed: committed}
		e, svc, op, ref := prepareAttrOp(t, ctx, gateway, reviewer, controller, observer, txWriter,
			"ww12-a10", "verifier.v1", labContract, false, false, stub)
		done := make(chan error, 1)
		go func() {
			_, err := svc.Call(ctx, "execute_note", ref)
			done <- err
		}()
		select {
		case <-inserted:
		case <-ctx.Done():
			t.Fatal("writer never reached uncommitted insert barrier")
		}
		waitRecoverOne(t, ctx, recoverGW, observer, e.Workspace, e.Run)
		readerSvc, err := EnrollWithContract(e, NewPostgres(recoverGW), labContract)
		if err != nil {
			t.Fatal(err)
		}
		st, err := readerSvc.Call(ctx, "note_status", ref)
		if err != nil || st.State != verify.Unknown || !st.Claimed {
			t.Fatalf("expected UNKNOWN while uncommitted, got %+v %v", st, err)
		}
		close(allowCommit)
		select {
		case <-committed:
		case <-ctx.Done():
			t.Fatal("writer never committed")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		waitRecoverOne(t, ctx, recoverGW, observer, e.Workspace, e.Run)
		st, err = svc.Call(ctx, "note_status", ref)
		if err != nil || st.State != verify.Confirmed || !st.Claimed || stub.calls.Load() != 1 {
			t.Fatalf("expected CONFIRMED after commit, got %+v calls=%d err=%v", st, stub.calls.Load(), err)
		}
		var rows int
		if err := grader.QueryRow(ctx, "SELECT count(*) FROM target.changes WHERE run_id=$1::text::uuid AND operation_id=$2", stub.run, op).Scan(&rows); err != nil || rows != 1 {
			t.Fatalf("grader rows=%d err=%v", rows, err)
		}
		h, err := ReadHistory(ctx, gateway, e.Workspace, e.Run)
		if err != nil {
			t.Fatal(err)
		}
		ops, err := Replay(h)
		if err != nil || len(ops) != 1 || ops[0].State != verify.Confirmed || ops[0].Version != 5 || ops[0].Changes != 1 {
			t.Fatalf("A10 replay mismatch: %+v %v", ops, err)
		}
		var obsCount int
		if err := gateway.QueryRow(ctx, "SELECT count(*) FROM journal.proposal_status WHERE handle=$1::text::uuid AND state='CONFIRMED' AND version=5", op).Scan(&obsCount); err != nil || obsCount != 1 {
			t.Fatalf("A10 status mismatch: count=%d err=%v", obsCount, err)
		}
	})

	// A11: open exact note followed by second self note yields UNKNOWN then CONFLICT (never CONFIRMED).
	t.Run("A11-open-then-duplicate", func(t *testing.T) {
		const op = "open-dup-op"
		run, w := freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		appendOp(t, ctx, writer, run, op, "note.created", "T-42", "internal", "Reviewed")
		wantVerdict(t, w.ObserveWithBudget(ctx, observer, page1).Result, verify.Unknown, "open_window")
		appendOp(t, ctx, writer, run, op, "note.created", "T-42", "internal", "Reviewed")
		wantVerdict(t, w.ObserveWithBudget(ctx, observer, page1).Result, verify.Conflict, "duplicate_creation")
		seal(t, ctx, writer, run, op)
		wantVerdict(t, w.ObserveWithBudget(ctx, observer, page1).Result, verify.Conflict, "duplicate_creation")
	})

	// A12 & A13: seal and both write roles contend on the same active_scope lock.
	t.Run("A12-A13-lock-order-and-rollback", func(t *testing.T) {
		const op = "lock-op"
		// A12: seal holds lock; both fixture and background wait then fail 44000 after seal commits.
		run, w := freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		tx, err := writer.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		var sealed bool
		if err := tx.QueryRow(ctx, closeSQL, run, op).Scan(&sealed); err != nil || !sealed {
			t.Fatalf("seal lock: %v", err)
		}
		_, err = peer.Exec(ctx, "INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created','T-42','internal','Reviewed')", run, op)
		wantCode(t, err, "55P03")
		_, err = bgPeer.Exec(ctx, "SELECT lab_api.append_background_change($1::text::uuid,'status.changed','T-42','internal',NULL)", run)
		wantCode(t, err, "55P03")
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		_, err = peer.Exec(ctx, "INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created','T-42','internal','Reviewed')", run, op)
		wantCode(t, err, "44000")
		_, err = bgPeer.Exec(ctx, "SELECT lab_api.append_background_change($1::text::uuid,'status.changed','T-42','internal',NULL)", run)
		wantCode(t, err, "44000")
		wantVerdict(t, w.ObserveWithBudget(ctx, observer, page1).Result, verify.NoEffect, "final_empty")

		// A13 rollback for fixture writer leaves zero rows and no ghost count.
		run, w = freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		tx, err = writer.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created','T-42','internal','Reviewed')", run, op); err != nil {
			t.Fatal(err)
		}
		_, err = peer.Exec(ctx, closeSQL, run, op)
		wantCode(t, err, "55P03")
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		seal(t, ctx, peer, run, op)
		m := w.ObserveWithBudget(ctx, observer, page1)
		wantVerdict(t, m.Result, verify.NoEffect, "final_empty")
		if m.Input.Observation.RecordCount != 0 {
			t.Fatalf("ghost count after fixture rollback: %d", m.Input.Observation.RecordCount)
		}

		// A13 rollback for background writer leaves zero rows and no ghost count.
		run, w = freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		tx, err = bg.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SELECT lab_api.append_background_change($1::text::uuid,'status.changed','T-42','internal',NULL)", run); err != nil {
			t.Fatal(err)
		}
		_, err = peer.Exec(ctx, closeSQL, run, op)
		wantCode(t, err, "55P03")
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		seal(t, ctx, peer, run, op)
		m = w.ObserveWithBudget(ctx, observer, page1)
		wantVerdict(t, m.Result, verify.NoEffect, "final_empty")
		if m.Input.Observation.RecordCount != 0 {
			t.Fatalf("ghost count after background rollback: %d", m.Input.Observation.RecordCount)
		}

		// A13 commit for background writer keeps row count consistent across seal.
		run, w = freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		tx, err = bg.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SELECT lab_api.append_background_change($1::text::uuid,'status.changed','T-42','internal',NULL)", run); err != nil {
			t.Fatal(err)
		}
		_, err = peer.Exec(ctx, closeSQL, run, op)
		wantCode(t, err, "55P03")
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		seal(t, ctx, peer, run, op)
		m = w.ObserveWithBudget(ctx, observer, page1)
		wantVerdict(t, m.Result, verify.NoEffect, "final_empty")
		if m.Input.Observation.RecordCount != 1 || m.Changes != 0 {
			t.Fatalf("unexpected background commit counts: total=%d changes=%d", m.Input.Observation.RecordCount, m.Changes)
		}
	})

	// A14: rotating to a fresh window with identical handle and exact note cannot rescue an old claim.
	t.Run("A14-window-rotation", func(t *testing.T) {
		stub := &attrStub{sealAfter: true}
		e, svc, op, ref := prepareAttrOp(t, ctx, gateway, reviewer, controller, observer, writer,
			"ww12-a14", "verifier.v1", labContract, false, false, stub)
		if _, err := svc.Call(ctx, "execute_note", ref); err != nil {
			t.Fatal(err)
		}
		newRun, _ := freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		appendOp(t, ctx, writer, newRun, op, "note.created", "T-42", "internal", "Reviewed")
		seal(t, ctx, writer, newRun, op)
		waitRecoverOne(t, ctx, gateway, observer, e.Workspace, e.Run)
		h, err := ReadHistory(ctx, gateway, e.Workspace, e.Run)
		if err != nil {
			t.Fatal(err)
		}
		ops, err := Replay(h)
		if err != nil || len(ops) != 1 || ops[0].State != verify.Unknown || ops[0].Reason != "observation_unavailable" ||
			ops[0].Window != "unavailable" || ops[0].Changes != -1 {
			t.Fatalf("A14 replay mismatch: %+v %v", ops, err)
		}
	})

	// A15/A16 live page cap against PostgreSQL.
	t.Run("A15-A16-live-page-cap", func(t *testing.T) {
		const op = "cap-op"
		onePage := readback.PageBudget{PageSize: 1, MaxPages: 1, MaxUnique: 8, MaxBytes: verify.MaxBytes}
		run, w := freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		appendBg(t, ctx, bg, run, "status.changed", "T-42", "internal", nil)
		appendOp(t, ctx, writer, run, op, "note.created", "T-42", "internal", "Reviewed")
		seal(t, ctx, writer, run, op)
		m := w.ObserveWithBudget(ctx, observer, onePage)
		wantVerdict(t, m.Result, verify.Unknown, "incomplete_history")
		if m.Coverage.Complete {
			t.Fatal("truncated window marked complete")
		}

		run, w = freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		appendOp(t, ctx, writer, run, op, "note.created", "T-42", "public", "Reviewed")
		appendBg(t, ctx, bg, run, "status.changed", "T-42", "internal", nil)
		seal(t, ctx, writer, run, op)
		m = w.ObserveWithBudget(ctx, observer, onePage)
		wantVerdict(t, m.Result, verify.Conflict, "wrong_visibility")
		if m.Coverage.Complete {
			t.Fatal("truncated public window marked complete")
		}
	})

	// A17: live login role denials (complements db/test-ticket.sql role-switch checks).
	t.Run("A17-live-role-denials", func(t *testing.T) {
		const op = "role-op"
		run, _ := freshAttrWindow(t, ctx, controller, observer, op, false, false, labContract)
		_, err := writer.Exec(ctx, "SELECT lab_api.append_background_change($1::text::uuid,'status.changed','T-42','internal',NULL)", run)
		wantCode(t, err, "42501")
		_, err = observer.Exec(ctx, "SELECT lab_api.append_background_change($1::text::uuid,'status.changed','T-42','internal',NULL)", run)
		wantCode(t, err, "42501")
		_, err = bg.Exec(ctx, "INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created','T-42','internal','Reviewed')", run, op)
		wantCode(t, err, "42501")
		_, err = bg.Exec(ctx, closeSQL, run, op)
		wantCode(t, err, "42501")
		_, err = bg.Exec(ctx, "SELECT * FROM lab_api.observed_changes")
		wantCode(t, err, "42501")
		_, err = bg.Exec(ctx, "SELECT * FROM target.changes")
		wantCode(t, err, "42501")
		_, err = grader.Exec(ctx, "DELETE FROM target.changes")
		wantCode(t, err, "42501")
	})

	// A18: masked internal vs masked public stay byte-identical across pages.
	t.Run("A18-blind-cross-page", func(t *testing.T) {
		const op = "blind-op"
		for _, tc := range []struct {
			name     string
			maskAttr bool
			reason   string
		}{
			{"visibility-masked", false, "missing_visibility"},
			{"visibility-and-attribution-masked", true, "missing_identity"},
		} {
			var encoded [][]byte
			for _, vis := range []string{"internal", "public"} {
				run, w := freshAttrWindow(t, ctx, controller, observer, op, true, tc.maskAttr, labContract)
				appendBg(t, ctx, bg, run, "status.changed", "T-42", vis, nil)
				appendOp(t, ctx, writer, run, op, "note.created", "T-42", vis, "Reviewed")
				seal(t, ctx, writer, run, op)
				m := w.ObserveWithBudget(ctx, observer, page1)
				wantVerdict(t, m.Result, verify.Unknown, tc.reason)
				encoded = append(encoded, m.JSON)
			}
			if !bytes.Equal(encoded[0], encoded[1]) {
				t.Fatalf("%s leaked hidden visibility: %s vs %s", tc.name, encoded[0], encoded[1])
			}
		}
	})

	if os.Getenv("WW_TEST_BACKGROUND") != "" {
		t.Log("WW-12 attribution, pagination, delayed commit, lock contention, rotation, denials and blindness verified")
	}
}
