package proposal

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/jackc/pgx/v5"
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
	TotalCount     int64
	Limit          int
	Complete       bool
	Truncated      bool
	SessionExpires time.Time
	Items          []SnapshotItem
}

// ReviewSnapshot reads the redacted queue summary and stream watermark for one
// workspace and run inside a single read-only repeatable-read transaction.
// If total_count exceeds limit, Stream, Watermark and Items are withheld so
// callers cannot treat a truncated view as complete or advance past omitted rows.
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
	if err := tx.QueryRow(ctx, "SELECT journal.active_reviewer($1)", workspace).Scan(&expires); err != nil {
		return RunSnapshot{}, ErrStore
	}
	if expires == nil {
		return RunSnapshot{}, ErrUnavailable
	}
	rows, err := tx.Query(ctx, `SELECT stream_id::text,watermark,total_count,handle::text,version,state,disposition,
		task,slot,expires_at,active_epoch FROM journal.review_snapshot($1,$2,$3)`, workspace, run, limit)
	if err != nil {
		return RunSnapshot{}, ErrStore
	}
	defer rows.Close()
	snap := RunSnapshot{Limit: limit, Complete: true, SessionExpires: *expires, Items: []SnapshotItem{}}
	for rows.Next() {
		var stream *string
		var watermark *int64
		var total int64
		var item SnapshotItem
		if err := rows.Scan(&stream, &watermark, &total, &item.Operation, &item.Version, &item.State, &item.Disposition,
			&item.Task, &item.Slot, &item.ExpiresAt, &item.ActivePolicy); err != nil {
			return RunSnapshot{}, ErrStore
		}
		if total > snap.TotalCount {
			snap.TotalCount = total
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
	if snap.TotalCount > int64(len(snap.Items)) || snap.TotalCount > int64(limit) {
		return RunSnapshot{
			TotalCount:     snap.TotalCount,
			Limit:          limit,
			Complete:       false,
			Truncated:      true,
			SessionExpires: *expires,
			Items:          []SnapshotItem{},
		}, nil
	}
	return snap, nil
}

type ReviewEvent struct {
	Seq        int64
	Operation  string
	Stage      int
	Kind       string
	OccurredUS int64
	Window     string
	Changes    int
	Reason     string
}

type ReviewEventBatch struct {
	Stream         string
	LastSeq        int64
	TotalProposals int64
	Events         []ReviewEvent
}

// ReviewEvents reads the stream head, proposal count and a bounded ordered slice
// of redacted events after afterSeq in one read-only repeatable-read snapshot.
func ReviewEvents(ctx context.Context, reviewer *pgx.Conn, workspace, run string, afterSeq int64, limit int) (ReviewEventBatch, error) {
	if reviewer == nil || !identifier.MatchString(workspace) || !identifier.MatchString(run) || afterSeq < 0 || limit < 1 || limit > 32 {
		return ReviewEventBatch{}, ErrInvalid
	}
	tx, err := reviewer.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ReviewEventBatch{}, ErrStore
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = tx.Rollback(cleanup)
	}()
	var stream *string
	var lastSeq *int64
	var total int64
	err = tx.QueryRow(ctx, `SELECT stream_id::text,last_seq,total_proposals FROM journal.review_stream_head($1,$2)`, workspace, run).
		Scan(&stream, &lastSeq, &total)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReviewEventBatch{}, ErrUnavailable
	}
	if err != nil {
		return ReviewEventBatch{}, ErrStore
	}
	batch := ReviewEventBatch{TotalProposals: total, Events: []ReviewEvent{}}
	if stream != nil && lastSeq != nil {
		batch.Stream = *stream
		batch.LastSeq = *lastSeq
	}
	if batch.Stream == "" || batch.LastSeq <= afterSeq || total > 64 {
		return batch, nil
	}
	rows, err := tx.Query(ctx, `SELECT stream_id::text,last_seq,seq,handle::text,stage,kind,
		occurred_us,window_state,changes,reason FROM journal.review_events($1,$2,$3,$4)`,
		workspace, run, afterSeq, limit)
	if err != nil {
		return ReviewEventBatch{}, ErrStore
	}
	defer rows.Close()
	for rows.Next() {
		var rowStream string
		var rowLast int64
		var e ReviewEvent
		if err := rows.Scan(&rowStream, &rowLast, &e.Seq, &e.Operation, &e.Stage, &e.Kind,
			&e.OccurredUS, &e.Window, &e.Changes, &e.Reason); err != nil {
			return ReviewEventBatch{}, ErrStore
		}
		if rowStream != batch.Stream || rowLast != batch.LastSeq {
			return ReviewEventBatch{}, ErrStore
		}
		batch.Events = append(batch.Events, e)
	}
	if rows.Err() != nil {
		return ReviewEventBatch{}, ErrStore
	}
	return batch, nil
}
