package operatorapi

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/jackc/pgx/v5"
)

// PostgresReviewer wraps one dedicated database connection authenticated as a
// single ww_reviewer login. Create one instance per reviewer identity.
type PostgresReviewer struct {
	mu   sync.Mutex
	conn *pgx.Conn
}

func NewPostgresReviewer(conn *pgx.Conn) (*PostgresReviewer, error) {
	if conn == nil {
		return nil, ErrConfig
	}
	return &PostgresReviewer{conn: conn}, nil
}

func (p *PostgresReviewer) Active(ctx context.Context, workspace string) (time.Time, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	expires, err := proposal.ActiveReviewer(ctx, p.conn, workspace)
	if err != nil {
		if errors.Is(err, proposal.ErrUnavailable) {
			return time.Time{}, ErrUnavailable
		}
		return time.Time{}, ErrStore
	}
	return expires, nil
}

func (p *PostgresReviewer) Snapshot(ctx context.Context, workspace, run string, limit int) (proposal.RunSnapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	snap, err := proposal.ReviewSnapshot(ctx, p.conn, workspace, run, limit)
	if err != nil {
		if errors.Is(err, proposal.ErrUnavailable) {
			return proposal.RunSnapshot{}, ErrUnavailable
		}
		return proposal.RunSnapshot{}, ErrStore
	}
	return snap, nil
}

func (p *PostgresReviewer) Review(ctx context.Context, workspace, handle string) (proposal.ReviewCard, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	card, err := proposal.Review(ctx, p.conn, handle)
	if err != nil {
		if errors.Is(err, proposal.ErrUnavailable) {
			return proposal.ReviewCard{}, ErrUnavailable
		}
		return proposal.ReviewCard{}, ErrStore
	}
	if card.Enrollment.Workspace != workspace {
		return proposal.ReviewCard{}, ErrUnavailable
	}
	return card, nil
}

func (p *PostgresReviewer) Decide(ctx context.Context, _ string, handle string, version int, choice string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	res, err := proposal.Decide(ctx, p.conn, handle, version, choice)
	if err != nil {
		if errors.Is(err, proposal.ErrUnavailable) {
			return "", ErrUnavailable
		}
		return "", ErrStore
	}
	return res, nil
}

func (p *PostgresReviewer) Acknowledge(ctx context.Context, _ string, handle string, version int) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	res, err := proposal.Acknowledge(ctx, p.conn, handle, version)
	if err != nil {
		if errors.Is(err, proposal.ErrUnavailable) {
			return "", ErrUnavailable
		}
		return "", ErrStore
	}
	return res, nil
}

func (p *PostgresReviewer) Events(ctx context.Context, workspace, run string, afterSeq int64, limit int) (proposal.ReviewEventBatch, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	batch, err := proposal.ReviewEvents(ctx, p.conn, workspace, run, afterSeq, limit)
	if err != nil {
		if errors.Is(err, proposal.ErrUnavailable) {
			return proposal.ReviewEventBatch{}, ErrUnavailable
		}
		return proposal.ReviewEventBatch{}, ErrStore
	}
	return batch, nil
}
