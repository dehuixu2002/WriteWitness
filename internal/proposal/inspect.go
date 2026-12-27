package proposal

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"writewitness.local/ww/internal/readback"
	"writewitness.local/ww/internal/verify"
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
	result := evidence.Result
	store.mu.Lock()
	defer store.mu.Unlock()
	var recorded bool
	err = store.db.QueryRow(ctx, `SELECT journal.record_observation($1::text::uuid,$2,$3,$4,$5,$6)`,
		handle, []byte(s.scope.identity), result.Verdict, result.Reason, evidence.Window, evidence.Changes).Scan(&recorded)
	if err != nil {
		return verify.Result{}, ErrStore
	}
	if !recorded {
		return verify.Result{}, ErrNoClaim
	}
	return result, nil
}
