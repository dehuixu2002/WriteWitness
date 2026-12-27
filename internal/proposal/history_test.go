//go:build dbintegration

package proposal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const syntheticProposal = `INSERT INTO journal.proposals(workspace,run_id,task,slot,binding,payload,expires_at)
	VALUES($1,'ww10','sensitive-task',$2,convert_to('{"policyEpoch":7,"subject":"sensitive-actor"}','UTF8'),
	convert_to('{"body":"sensitive-note"}','UTF8'),clock_timestamp()+interval '10 minutes')
	ON CONFLICT (workspace,run_id,task,slot) DO NOTHING RETURNING handle::text`

// An older transaction may write after a newer one has already committed.
// Once a stream position is assigned, followers must wait for that writer.
func TestJournalOrdering(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	connect := func() *pgx.Conn { return testLogin(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD") }
	a, b, reader := connect(), connect(), connect()
	const ws = "sensitive-workspace"
	begin := func(c *pgx.Conn) pgx.Tx {
		tx, err := c.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		return tx
	}
	xid := func(tx pgx.Tx) int64 {
		var id int64
		if err := tx.QueryRow(ctx, "SELECT txid_current()").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	insert := func(tx pgx.Tx, workspace, slot string) string {
		var handle string
		if err := tx.QueryRow(ctx, syntheticProposal, workspace, slot).Scan(&handle); err != nil {
			t.Fatal(err)
		}
		return handle
	}
	commit := func(tx pgx.Tx) {
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	page := func(after int64, size int) []Event {
		rows, err := reader.Query(ctx, `SELECT seq,handle::text FROM journal.event_page($1,'ww10',$2,$3) ORDER BY seq`, ws, after, size)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var events []Event
		for rows.Next() {
			var e Event
			if err := rows.Scan(&e.Seq, &e.Operation); err != nil {
				t.Fatal(err)
			}
			events = append(events, e)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return events
	}
	older := begin(a)
	firstID := xid(older)
	later := begin(b)
	if xid(later) <= firstID {
		t.Fatal("expected a later transaction ID")
	}
	first := insert(later, ws, "first")
	commit(later)
	seen := page(0, 32)
	if len(seen) != 2 || seen[0].Operation != first || seen[1].Seq != 2 {
		t.Fatal("missing first commit")
	}
	// Negative control on the same two inserts. Treat the largest visible
	// inserting transaction ID as a cursor, only in this fresh test cluster.
	var naiveCursor int64
	if err := reader.QueryRow(ctx, `SELECT max(xmin::text::bigint) FROM journal.proposals
		WHERE workspace=$1 AND run_id='ww10'`, ws).Scan(&naiveCursor); err != nil {
		t.Fatal(err)
	}
	second := insert(older, ws, "second")
	// Another workspace shares the run name but does not wait on this stream.
	if _, err := b.Exec(ctx, "SET lock_timeout='200ms'"); err != nil {
		t.Fatal(err)
	}
	other := begin(b)
	foreign := insert(other, "other-workspace", "foreign")
	commit(other)
	if _, err := b.Exec(ctx, syntheticProposal, ws, "blocked"); err == nil {
		t.Fatal("follower bypassed uncommitted head")
	} else {
		wantCode(t, err, "55P03")
	}
	if len(page(2, 32)) != 0 {
		t.Fatal("dirty history visible")
	}
	commit(older)
	var committed, resumed int
	if err := reader.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE xmin::text::bigint>$2)
		FROM journal.proposals WHERE workspace=$1 AND run_id='ww10'`, ws, naiveCursor).Scan(&committed, &resumed); err != nil {
		t.Fatal(err)
	}
	following := page(2, 32)
	if committed != 2 || resumed != 0 || len(following) != 2 || following[0].Operation != second || following[1].Operation != second {
		t.Fatal("commit inversion did not distinguish the two cursors")
	}
	t.Log("reversed commits: transaction-ID cursor saw 1/2 proposals, scoped journal saw 2/2")
	if _, err := b.Exec(ctx, "RESET lock_timeout"); err != nil {
		t.Fatal(err)
	}
	abort := begin(a)
	discarded := insert(abort, ws, "rollback")
	if err := abort.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		tx := begin(b)
		insert(tx, ws, fmt.Sprintf("filler-%d", i))
		commit(tx)
	}
	if tag, err := a.Exec(ctx, syntheticProposal, ws, "first"); err != nil || tag.RowsAffected() != 0 {
		t.Fatal("duplicate slot changed history")
	}
	// Resume from the cursor saved before the older transaction wrote.
	for {
		next := page(seen[len(seen)-1].Seq, 3)
		if len(next) == 0 {
			break
		}
		seen = append(seen, next...)
		if len(seen) > 18 {
			t.Fatal("unexpected event or repeated cursor")
		}
	}
	if len(seen) != 18 || seen[2].Operation != second {
		t.Fatal("cursor skipped delayed commit")
	}
	h, err := ReadHistory(ctx, reader, ws, "ww10")
	if err != nil || len(h.Events) != 18 {
		t.Fatalf("history snapshot failed: %v", err)
	}
	for i, e := range seen {
		if e.Seq != int64(i+1) || e.Operation != h.Events[i].Operation || e.Operation == discarded || e.Operation == foreign {
			t.Fatal("cursor order, isolation or rollback violation")
		}
	}
	proj, err := Replay(h)
	if err != nil || len(proj) != 9 {
		t.Fatal("multi-page projection failed")
	}
	for _, op := range proj {
		if op.State != "PENDING" || op.Version != 1 {
			t.Fatal("wrong historical state")
		}
	}
	raw, err := json.Marshal(h)
	if err != nil || bytes.Contains(raw, []byte("sensitive-")) || bytes.Contains(raw, []byte("ww10")) {
		t.Fatal("private enrollment or note leaked")
	}
	isolated, err := ReadHistory(ctx, reader, "other-workspace", "ww10")
	if err != nil || isolated.Stream == h.Stream || isolated.Head != 2 || isolated.Events[0].Operation != foreign {
		t.Fatal("workspace isolation failed")
	}
	t.Log("18 ordered events, 9 proposals, 2 workspaces, reversed transaction completion, blocked follower, rollback and redaction verified")
}
