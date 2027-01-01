package proposal

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
)

var (
	ErrPreflight = errors.New("preflight_failed")
	ErrUncertain = errors.New("outcome_unknown_observe_only")
	ErrNoClaim   = errors.New("claim_unavailable")
)

// Target is installed by the launcher. Send must enforce the expected version
// at the target and issue one request with transport retries disabled.
type Target interface {
	Baseline() readback.Window
	Version(context.Context, string) (int64, error)
	Send(context.Context, string, int64, Note) error
}

// EnrollExecutor is the write-capable path. Enroll alone remains read-only for execution.
func EnrollExecutor(e Enrollment, db *pgx.Conn, target Target) (*Service, error) {
	return EnrollExecutorWithContract(e, db, target, verify.LabContract())
}

// EnrollExecutorWithContract accepts only trusted launcher configuration.
// The reviewer also checks the exact note against the database owner's profile.
func EnrollExecutorWithContract(e Enrollment, db *pgx.Conn, target Target, contract verify.Contract) (*Service, error) {
	if db == nil || target == nil || e.TargetVersion != int64(contract.Version) {
		return nil, ErrEnrollment
	}
	svc, err := EnrollWithContract(e, NewPostgres(db), contract)
	if err != nil {
		return nil, err
	}
	svc.target = target
	return svc, nil
}

type commitFunc func(context.Context, pgx.Tx) error

func (p *postgres) claim(ctx context.Context, b binding, op, run string, expected Note) (Note, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	tx, err := p.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Note{}, ErrStore
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT journal.claim_dispatch($1::text::uuid,$2,$3::text::uuid)`, op, []byte(b.identity), run).Scan(&raw); err != nil {
		return Note{}, ErrStore
	}
	if raw == nil {
		return Note{}, ErrNoClaim
	}
	n, err := strictjson.Decode[Note](bytes.NewReader(raw))
	if err != nil || n != expected {
		return Note{}, ErrDenied
	}
	// A write may have committed even when the client received an error.
	// Only return the private payload after a positive acknowledgement.
	if err := p.commit(ctx, tx); err != nil {
		return Note{}, ErrUncertain
	}
	return n, nil
}

func (s *Service) dispatch(ctx context.Context, handle string) (string, error) {
	a := s.contract.Approval
	w := s.target.Baseline()
	if !w.Matches(handle, s.contract) {
		return "", ErrPreflight
	}
	version, err := s.target.Version(ctx, a.Ticket)
	if err != nil || version != s.actor.TargetVersion {
		return "", ErrPreflight
	}
	if s.expired() {
		return "", ErrExpired
	}
	store, ok := s.store.(*postgres)
	if !ok {
		return "", ErrStore
	}
	n, err := store.claim(ctx, s.scope, handle, w.RunID(), Note{a.Ticket, a.Visibility, a.Body})
	if errors.Is(err, ErrNoClaim) {
		status, readErr := store.lookup(ctx, s.scope, handle)
		if readErr != nil {
			return "", ErrStore
		}
		if status == "APPROVED" {
			return "", ErrNoClaim
		}
		return status, nil
	}
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil || s.expired() {
		return "", ErrUncertain
	}
	if err := s.target.Send(ctx, handle, version, n); err != nil {
		return "", ErrUncertain
	}
	return "DISPATCHING", nil
}
