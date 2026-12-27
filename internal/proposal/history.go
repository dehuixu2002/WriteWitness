package proposal

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// ReadHistory is a trusted lab export, never a tool offered to the agent.
// Freeze the head and the as-of clock for the entire paginated snapshot.
func ReadHistory(ctx context.Context, db *pgx.Conn, workspace, run string) (History, error) {
	if db == nil || !identifier.MatchString(workspace) || !identifier.MatchString(run) {
		return History{}, ErrHistory
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return History{}, ErrStore
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	h := History{Schema: HistorySchema}
	for {
		before := int64(len(h.Events))
		rows, err := tx.Query(ctx, `SELECT stream_id::text,last_seq,as_of_us,checksum,seq,handle::text,stage,kind,
			occurred_us,deadline_us,window_state,changes,reason
			FROM journal.event_page($1,$2,$3,16) ORDER BY seq`, workspace, run, before)
		if err != nil {
			return History{}, ErrStore
		}
		for rows.Next() {
			var id, sum string
			var head, at int64
			var e Event
			if err := rows.Scan(&id, &head, &at, &sum, &e.Seq, &e.Operation, &e.Stage, &e.Kind, &e.OccurredUS,
				&e.DeadlineUS, &e.Window, &e.Changes, &e.Reason); err != nil {
				rows.Close()
				return History{}, ErrStore
			}
			if len(h.Events) == 0 {
				h.Stream, h.Head, h.AsOfUS, h.Checksum = id, head, at, sum
			}
			if head > maxHistory || head != h.Head || id != h.Stream || at != h.AsOfUS || sum != h.Checksum ||
				e.Seq != int64(len(h.Events))+1 || e.Seq > head {
				rows.Close()
				return History{}, ErrHistory
			}
			h.Events = append(h.Events, e)
		}
		if rows.Err() != nil {
			return History{}, ErrStore
		}
		if int64(len(h.Events)) == before {
			return History{}, ErrHistory
		}
		if int64(len(h.Events)) == h.Head {
			break
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return History{}, ErrStore
	}
	if _, err := Replay(h); err != nil {
		return History{}, err
	}
	return h, nil
}
