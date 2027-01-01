package proposal

import (
	"context"
	"encoding/json"

	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
)

// Inspect is a trusted gateway operation, never an agent tool. A result can
// only come from a bound readback window, never from the caller's assertion.
func (s *Service) Inspect(ctx context.Context, handle string, window readback.Window, observer *pgx.Conn) (verify.Result, error) {
	store, ok := s.store.(*postgres)
	if !ok || s.target == nil || !window.Matches(handle, s.contract) || window.Version() != s.actor.TargetVersion {
		return verify.Result{}, ErrUnavailable
	}
	raw, _ := json.Marshal(Reference{Operation: handle})
	st, err := s.Call(ctx, "note_status", raw)
	if err != nil {
		return verify.Result{}, err
	}
	if st.State != "DISPATCHING" || !st.Claimed {
		return verify.Result{}, ErrNoClaim
	}
	evidence := window.Observe(ctx, observer)
	store.mu.Lock()
	defer store.mu.Unlock()
	return recordEvidence(ctx, store.db, handle, []byte(s.scope.identity), window.RunID(), 0, evidence)
}

func recordEvidence(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, handle string, binding []byte, run string, generation int, evidence readback.Evidence) (verify.Result, error) {
	result := evidence.Result
	var recorded bool
	err := db.QueryRow(ctx, `SELECT journal.record_observation($1::text::uuid,$2,$3,$4,$5,$6,$7::text::uuid,$8)`,
		handle, binding, result.Verdict, result.Reason, evidence.Window, evidence.Changes, run, generation).Scan(&recorded)
	if err != nil {
		return verify.Result{}, ErrStore
	}
	if !recorded {
		return verify.Result{}, ErrNoClaim
	}
	return result, nil
}
