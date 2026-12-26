//go:build dbintegration

package proposal

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The isolated launcher supplies only the gateway credentials and a private socket.
func TestPostgresProposal(t *testing.T) {
	if os.Getenv("PGUSER") != "service_gateway" || os.Getenv("PGDATABASE") != "ww_journal" || os.Getenv("PGHOST") == "" {
		t.Fatal("missing dedicated test connection")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	e := Enrollment{Workspace: "ws", Subject: "alice", Role: "assistant", Run: "r1", Task: "task", Slot: "primary", Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: "verifier.v1", TargetVersion: 7, PolicyEpoch: 7, ExpiresAt: time.Now().Unix() + 600}
	connect := func() *pgx.Conn {
		conn, err := pgx.Connect(ctx, "sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close(context.Background()) })
		return conn
	}
	newService := func(c *pgx.Conn, e Enrollment) *Service {
		s, err := Enroll(e, NewPostgres(c))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first, second := connect(), connect()
	note := []byte(`{"ticket":"T-42","visibility":"internal","body":"Reviewed"}`)
	start := make(chan struct{})
	type outcome struct {
		status Status
		err    error
	}
	results := make(chan outcome, 2)
	for _, c := range []*pgx.Conn{first, second} {
		s := newService(c, e)
		go func() { <-start; v, err := s.Call(ctx, "propose_note", note); results <- outcome{v, err} }()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.status != b.status || a.status.State != "PENDING" || a.status.Claimed {
		t.Fatalf("concurrent proposals failed %v %v", a.err, b.err)
	}
	first.Close(ctx)
	second.Close(ctx)
	third := connect()
	restarted := newService(third, e)
	ref, _ := json.Marshal(Reference{Operation: a.status.Operation})
	for _, tool := range []string{"note_status", "execute_note", "propose_note"} {
		raw := ref
		if tool == "propose_note" {
			raw = note
		}
		got, err := restarted.Call(ctx, tool, raw)
		if err != nil || got != a.status {
			t.Fatalf("reconnect failed for %s: %v", tool, err)
		}
	}
	changed := []byte(`{"ticket":"T-42","visibility":"internal","body":"Reviewed "}`)
	if _, err := restarted.Call(ctx, "propose_note", changed); err != ErrMismatch {
		t.Fatalf("mutation accepted: %v", err)
	}
	e.Subject = "bob"
	if _, err := newService(third, e).Call(ctx, "note_status", ref); err != ErrUnavailable {
		t.Fatal("foreign status")
	}
	if _, err := newService(third, e).Call(ctx, "propose_note", note); err != ErrMismatch {
		t.Fatal("foreign takeover")
	}
	var count int
	if err := third.QueryRow(ctx, "SELECT count(*) FROM journal.proposals WHERE run_id='r1'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	t.Log("2 independent connections, 1 pending proposal, reconnect and scope checks passed")
}
