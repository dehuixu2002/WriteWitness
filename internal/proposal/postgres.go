package proposal

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// A dedicated gateway connection is serialized here. Independent gateway
// processes coordinate through the primary key, never through a shared mutex.
type postgres struct {
	mu     sync.Mutex
	db     *pgx.Conn
	commit commitFunc
}

func NewPostgres(db *pgx.Conn) Store {
	return &postgres{db: db, commit: func(ctx context.Context, tx pgx.Tx) error { return tx.Commit(ctx) }}
}

func (p *postgres) createOrRead(ctx context.Context, b binding, payload string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := b.slot
	// A separate SELECT gets a fresh read-committed snapshot after a competing
	// insert has committed. No UPDATE privilege or mutable retry path is needed.
	_, err := p.db.Exec(ctx, `INSERT INTO journal.proposals
        (workspace,run_id,task,slot,binding,payload,expires_at)
        SELECT $1,$2,$3,$4,$5,$6,$7::timestamptz
        WHERE clock_timestamp() < $7::timestamptz
        ON CONFLICT (workspace,run_id,task,slot) DO NOTHING`,
		key.workspace, key.run, key.task, key.name, []byte(b.identity), []byte(payload), time.Unix(b.expires, 0))
	if err != nil {
		return "", err
	}
	var handle string
	var match, active bool
	err = p.db.QueryRow(ctx, `SELECT handle::text,binding=$5 AND payload=$6,expires_at>clock_timestamp()
        FROM journal.proposals WHERE workspace=$1 AND run_id=$2 AND task=$3 AND slot=$4`,
		key.workspace, key.run, key.task, key.name, []byte(b.identity), []byte(payload)).Scan(&handle, &match, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrExpired
	}
	if err != nil {
		return "", err
	}
	if !match {
		return "", ErrMismatch
	}
	if !active {
		return "", ErrExpired
	}
	return handle, nil
}

func (p *postgres) lookup(ctx context.Context, b binding, handle string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var active bool
	var state string
	err := p.db.QueryRow(ctx, `SELECT expires_at>clock_timestamp(),state FROM journal.proposals JOIN journal.proposal_status USING(handle)
        WHERE handle=$1::text::uuid AND binding=$2 AND workspace=$3 AND run_id=$4 AND task=$5 AND slot=$6`,
		handle, []byte(b.identity), b.slot.workspace, b.slot.run, b.slot.task, b.slot.name).Scan(&active, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnavailable
	}
	if err != nil {
		return "", err
	}
	if !active {
		return "", ErrExpired
	}
	return state, nil
}
