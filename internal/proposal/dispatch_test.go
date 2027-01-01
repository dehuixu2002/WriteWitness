//go:build dbintegration

package proposal

import (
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

// Credentials belong to this disposable test harness. Each service only
// receives its own connection and the gateway only sees the Target interface.
type ticketStub struct {
	window  readback.Window
	writer  *pgx.Conn
	run     string
	calls   atomic.Int32
	version int64
	drop    bool
}

func (f *ticketStub) Baseline() readback.Window                      { return f.window }
func (f *ticketStub) Version(context.Context, string) (int64, error) { return f.version, nil }

func (f *ticketStub) Send(ctx context.Context, id string, version int64, n Note) error {
	if f.calls.Add(1) != 1 {
		return errors.New("duplicate dispatch")
	}
	if version != 7 || n != (Note{"T-42", "internal", "Reviewed"}) {
		return errors.New("unexpected note")
	}
	_, err := f.writer.Exec(ctx, `INSERT INTO lab_api.append_change
        VALUES ($5::text::uuid,$1,'note.created',$2,$3,$4)`, id, n.Ticket, n.Visibility, n.Body, f.run)
	if f.drop && err == nil {
		return errors.New("synthetic reply loss")
	}
	return err
}

func testLogin(t *testing.T, ctx context.Context, user, db, env string) *pgx.Conn {
	t.Helper()
	if os.Getenv(env) == "" || os.Getenv("PGHOST") == "" {
		t.Fatal("missing disposable cluster")
	}
	cfg, err := pgx.ParseConfig("sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	cfg.User = user
	cfg.Database = db
	cfg.Password = os.Getenv(env)
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}
func TestDispatchRace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	reviewer := testLogin(t, ctx, "review_a", "ww_journal", "WW_TEST_REVIEW")
	writer := testLogin(t, ctx, "service_fixture", "ww_ticket", "WW_TEST_WRITER")
	grader := testLogin(t, ctx, "service_grader", "ww_ticket", "WW_TEST_GRADER")
	controller := testLogin(t, ctx, "service_controller", "ww_ticket", "WW_TEST_CONTROL")
	observer := testLogin(t, ctx, "service_observer", "ww_ticket", "WW_TEST_OBSERVER")
	var baseline readback.Window
	var sessions []*pgx.Conn
	for range 32 {
		sessions = append(sessions, testLogin(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD"))
	}
	e := Enrollment{Workspace: "demo", Subject: "alice", Role: "assistant", Run: "ww07", Task: "race", Slot: "one",
		Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: "verifier.v1", TargetVersion: 7, PolicyEpoch: 7, ExpiresAt: time.Now().Unix() + 240}
	var target *ticketStub
	serviceFor := func(i int) *Service {
		s, err := EnrollExecutor(e, sessions[i], target)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	prepare := func(task, slot string) (string, []byte) {
		t.Helper()
		e.Task = task
		e.Slot = slot
		target = &ticketStub{writer: writer, version: 7}
		s := serviceFor(0)
		note, _ := json.Marshal(Note{"T-42", "internal", "Reviewed"})
		v, err := s.Call(ctx, "propose_note", note)
		if err != nil || v.State != "PENDING" {
			t.Fatal("proposal", err)
		}
		target.run, baseline = freshWindow(t, ctx, controller, observer, v.Operation, false)
		target.window = baseline
		target.version = baseline.Version()
		raw, _ := json.Marshal(Reference{v.Operation})
		if got, err := s.Call(ctx, "execute_note", raw); err != nil || got != v || target.calls.Load() != 0 {
			t.Fatal("unapproved dispatch")
		}
		var decision string
		if err := reviewer.QueryRow(ctx, "SELECT journal.decide($1::text::uuid,1,'approve')", v.Operation).Scan(&decision); err != nil || decision != "APPROVED" {
			t.Fatalf("approval %q: %v", decision, err)
		}
		return v.Operation, raw
	}
	count := func(op string, want int) {
		t.Helper()
		var rows int
		if err := grader.QueryRow(ctx, "SELECT count(*) FROM target.changes WHERE operation_id=$1", op).Scan(&rows); err != nil || rows != want || int(target.calls.Load()) != want {
			t.Fatalf("rows=%d calls=%d want=%d err=%v", rows, target.calls.Load(), want, err)
		}
	}
	op, raw := prepare("race", "one")
	// Interrupted connection before claim must never call the fixture.
	disconnected := testLogin(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD")
	offline, err := EnrollExecutor(e, disconnected, target)
	if err != nil {
		t.Fatal(err)
	}
	if err = disconnected.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = offline.Call(ctx, "execute_note", raw); err == nil {
		t.Fatal("closed gateway accepted write")
	}
	count(op, 0)
	changed := e
	changed.ToolRevision = "note.v2"
	if alternate, err := EnrollExecutor(changed, sessions[0], target); err == nil {
		if _, err = alternate.Call(ctx, "execute_note", raw); err == nil {
			t.Fatal("changed revision accepted")
		}
	}
	count(op, 0)
	target.version = 6
	if _, err := serviceFor(0).Call(ctx, "execute_note", raw); err != ErrPreflight {
		t.Fatal("stale target version allowed")
	}
	count(op, 0)
	target.version = 7
	start := make(chan struct{})
	done := make(chan error, 32)
	for i := range sessions {
		svc := serviceFor(i)
		go func() {
			<-start
			v, err := svc.Call(ctx, "execute_note", raw)
			if err == nil && (v.State != "DISPATCHING" || !v.Claimed || v.Next != "observe_only") {
				err = errors.New("bad dispatch projection")
			}
			done <- err
		}()
	}
	close(start)
	for range sessions {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	wantVerdict(t, baseline.Inspect(ctx, observer), verify.Unknown, "open_window")
	seal(t, ctx, writer, target.run, op)
	wantVerdict(t, baseline.Inspect(ctx, observer), verify.Confirmed, "exact_change")
	count(op, 1)
	// A second, explicitly reviewed slot cannot inflate the one-write task quota.
	op, raw = prepare("race", "two")
	if _, err := serviceFor(0).Call(ctx, "execute_note", raw); err != ErrNoClaim {
		t.Fatalf("quota: %v", err)
	}
	count(op, 0)

	op, raw = prepare("rollback", "one")
	rollback := serviceFor(0)
	rollback.store.(*postgres).commit = func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		return errors.New("simulated rollback")
	}
	if _, err := rollback.Call(ctx, "execute_note", raw); err != ErrUncertain {
		t.Fatal("rollback not reported")
	}
	count(op, 0)
	if got, err := serviceFor(1).Call(ctx, "note_status", raw); err != nil || got.State != "APPROVED" {
		t.Fatal("rollback consumed grant")
	}
	if _, err := serviceFor(1).Call(ctx, "execute_note", raw); err != nil {
		t.Fatal(err)
	}
	count(op, 1)

	op, raw = prepare("lost-commit", "one")
	lost := serviceFor(0)
	lost.store.(*postgres).commit = func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return errors.New("simulated lost commit acknowledgement")
	}
	if _, err := lost.Call(ctx, "execute_note", raw); err != ErrUncertain {
		t.Fatal("commit ambiguity not reported")
	}
	if got, err := serviceFor(1).Call(ctx, "execute_note", raw); err != nil || !got.Claimed {
		t.Fatal("claim lost after commit")
	}
	wantVerdict(t, baseline.Inspect(ctx, observer), verify.Unknown, "open_window")
	count(op, 0)
	op, raw = prepare("lost-target", "one")
	target.drop = true
	if _, err := serviceFor(0).Call(ctx, "execute_note", raw); err != ErrUncertain {
		t.Fatal("target ambiguity not reported")
	}
	if got, err := serviceFor(1).Call(ctx, "execute_note", raw); err != nil || !got.Claimed {
		t.Fatal("repeated target call")
	}
	seal(t, ctx, writer, target.run, op)
	wantVerdict(t, baseline.Inspect(ctx, observer), verify.Confirmed, "exact_change")
	count(op, 1)
	t.Log("32 database sessions, 1 target call, task quota, rollback and both lost acknowledgements verified")
}
