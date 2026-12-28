package proposal

import (
	"bytes"
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"writewitness.local/ww/internal/strictjson"
)

// ReviewCard is private to the separately authenticated reviewer. None of
// these functions are part of the MCP tool list or the gateway's Service.
type ReviewCard struct {
	Version          int
	State            string
	Disposition      string
	Enrollment       Enrollment
	Note             Note
	Expires, Session time.Time
	Epoch            int64
}

func Review(ctx context.Context, reviewer *pgx.Conn, handle string) (ReviewCard, error) {
	var card ReviewCard
	var scope, payload []byte
	if !handlePattern.MatchString(handle) {
		return ReviewCard{}, ErrUnavailable
	}
	err := reviewer.QueryRow(ctx, `SELECT version,state,binding,payload,expires_at,session_expires,active_epoch,disposition
        FROM journal.review_cards WHERE handle=$1::text::uuid`, handle).Scan(
		&card.Version, &card.State, &scope, &payload, &card.Expires, &card.Session, &card.Epoch, &card.Disposition)
	if err != nil {
		return ReviewCard{}, ErrUnavailable
	}
	card.Enrollment, err = strictjson.Decode[Enrollment](bytes.NewReader(scope))
	if err != nil {
		return ReviewCard{}, ErrUnavailable
	}
	card.Note, err = strictjson.Decode[Note](bytes.NewReader(payload))
	if err != nil {
		return ReviewCard{}, ErrUnavailable
	}
	return card, nil
}

func Decide(ctx context.Context, reviewer *pgx.Conn, handle string, version int, choice string) (string, error) {
	if !handlePattern.MatchString(handle) || version <= 0 || (choice != "approve" && choice != "reject") {
		return "", ErrInvalid
	}
	var result string
	if err := reviewer.QueryRow(ctx, "SELECT journal.decide($1::text::uuid,$2,$3)", handle, version, choice).Scan(&result); err != nil {
		return "", ErrUnavailable
	}
	return result, nil
}

func Acknowledge(ctx context.Context, reviewer *pgx.Conn, handle string, version int) (string, error) {
	if !handlePattern.MatchString(handle) || version <= 0 {
		return "", ErrInvalid
	}
	var result string
	if err := reviewer.QueryRow(ctx, "SELECT journal.acknowledge($1::text::uuid,$2)", handle, version).Scan(&result); err != nil {
		return "", ErrUnavailable
	}
	return result, nil
}

// ActiveReviewer verifies that the authenticated reviewer login still holds an
// active assignment for workspace and returns its expiry timestamp.
func ActiveReviewer(ctx context.Context, reviewer *pgx.Conn, workspace string) (time.Time, error) {
	if reviewer == nil || !identifier.MatchString(workspace) {
		return time.Time{}, ErrUnavailable
	}
	var expires *time.Time
	err := reviewer.QueryRow(ctx, "SELECT journal.active_reviewer($1)", workspace).Scan(&expires)
	if err != nil {
		return time.Time{}, ErrStore
	}
	if expires == nil {
		return time.Time{}, ErrUnavailable
	}
	return *expires, nil
}

type SnapshotItem struct {
	Operation    string
	Version      int
	State        string
	Disposition  string
	Task         string
	Slot         string
	ExpiresAt    time.Time
	ActivePolicy int64
}

type RunSnapshot struct {
	Stream         string
	Watermark      int64
	SessionExpires time.Time
	Items          []SnapshotItem
}

// ReviewSnapshot reads the redacted queue summary and stream watermark for one
// workspace and run inside a single read-only repeatable-read transaction.
func ReviewSnapshot(ctx context.Context, reviewer *pgx.Conn, workspace, run string, limit int) (RunSnapshot, error) {
	if reviewer == nil || !identifier.MatchString(workspace) || !identifier.MatchString(run) || limit < 1 || limit > 64 {
		return RunSnapshot{}, ErrInvalid
	}
	tx, err := reviewer.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return RunSnapshot{}, ErrStore
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = tx.Rollback(cleanup)
	}()
	var expires *time.Time
	if err := tx.QueryRow(ctx, "SELECT journal.active_reviewer($1)", workspace).Scan(&expires); err != nil || expires == nil {
		return RunSnapshot{}, ErrUnavailable
	}
	rows, err := tx.Query(ctx, `SELECT stream_id::text,watermark,handle::text,version,state,disposition,
		task,slot,expires_at,active_epoch FROM journal.review_snapshot($1,$2,$3)`, workspace, run, limit)
	if err != nil {
		return RunSnapshot{}, ErrStore
	}
	defer rows.Close()
	snap := RunSnapshot{SessionExpires: *expires, Items: []SnapshotItem{}}
	for rows.Next() {
		var stream *string
		var watermark *int64
		var item SnapshotItem
		if err := rows.Scan(&stream, &watermark, &item.Operation, &item.Version, &item.State, &item.Disposition,
			&item.Task, &item.Slot, &item.ExpiresAt, &item.ActivePolicy); err != nil {
			return RunSnapshot{}, ErrStore
		}
		if stream != nil && watermark != nil {
			snap.Stream = *stream
			snap.Watermark = *watermark
		}
		snap.Items = append(snap.Items, item)
	}
	if rows.Err() != nil {
		return RunSnapshot{}, ErrStore
	}
	return snap, nil
}
