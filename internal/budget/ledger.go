// Package budget implements WW-24: an offline, fail-closed, durable model
// spend ledger with versioned synthetic price snapshots, integer micro-dollar
// ceiling rounding with overflow checks, cross-instance/cross-process flock
// serialization, immutable per-reservation price binding, restart recovery,
// and zero auto-refund on ambiguous timeouts/crashes.
package budget

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	LedgerSchema = "ww.model-budget.v2"

	StateReserved       = "reserved"
	StateIssued         = "issued"
	StateSettled        = "settled"
	StateUnsettled      = "unsettled"
	StateCanceledUnsent = "canceled_unsent"
)

var (
	ErrDisabled           = errors.New("model execution is disabled by default")
	ErrFrozen             = errors.New("budget ledger is frozen after overage or conflict")
	ErrInvalidPrice       = errors.New("missing, invalid, or expired price snapshot")
	ErrOverflow           = errors.New("monetary calculation overflow")
	ErrInsufficientBudget = errors.New("insufficient remaining budget or call quota")
	ErrParamMismatch      = errors.New("logical request ID already bound to different parameters")
	ErrInvalidTransition  = errors.New("invalid reservation state transition")
	ErrSettlementConflict = errors.New("conflicting settlement receipt; flagged for reconciliation")
	ErrNotProvenUnsent    = errors.New("cannot cancel or refund reservation that may have been sent")

	pathMuGuard sync.Mutex
	pathMuMap   = map[string]*sync.Mutex{}
)

func pathMutex(absPath string) *sync.Mutex {
	pathMuGuard.Lock()
	defer pathMuGuard.Unlock()
	m, ok := pathMuMap[absPath]
	if !ok {
		m = &sync.Mutex{}
		pathMuMap[absPath] = m
	}
	return m
}

// PriceSnapshot versions synthetic or explicit provider token rates in integer
// micro-dollars (1 USD = 1_000_000 micro-dollars) per 1,000 tokens.
type PriceSnapshot struct {
	Version               string    `json:"version"`
	Provider              string    `json:"provider"`
	ModelSnapshot         string    `json:"modelSnapshot"`
	Currency              string    `json:"currency"`
	Unit                  string    `json:"unit"` // "per_1k_tokens"
	Source                string    `json:"source"`
	InputMicroPer1k       int64     `json:"inputMicroPer1k"`
	CachedInputMicroPer1k int64     `json:"cachedInputMicroPer1k"`
	OutputMicroPer1k      int64     `json:"outputMicroPer1k"`
	OtherFlatMicro        int64     `json:"otherFlatMicro"`
	ValidFrom             time.Time `json:"validFrom"`
	ValidUntil            time.Time `json:"validUntil"`
}

func (p PriceSnapshot) validateFields() error {
	if p.Version == "" || p.Provider == "" || p.ModelSnapshot == "" || p.Currency != "USD" || p.ValidFrom.IsZero() || !p.ValidUntil.After(p.ValidFrom) || p.Unit != "per_1k_tokens" || p.Source == "" {
		return ErrInvalidPrice
	}
	if p.InputMicroPer1k < 0 || p.CachedInputMicroPer1k < 0 || p.OutputMicroPer1k < 0 || p.OtherFlatMicro < 0 {
		return ErrInvalidPrice
	}
	return nil
}

func (p PriceSnapshot) Validate(now time.Time) error {
	if err := p.validateFields(); err != nil {
		return err
	}
	if p.ValidUntil.IsZero() || now.Before(p.ValidFrom) || now.After(p.ValidUntil) {
		return ErrInvalidPrice
	}
	return nil
}

// Usage breaks out distinct billable token categories to prevent double billing.
type Usage struct {
	InputTokens       int64 `json:"inputTokens"`
	CachedInputTokens int64 `json:"cachedInputTokens"`
	OutputTokens      int64 `json:"outputTokens"`
	OtherUnits        int64 `json:"otherUnits"`
}

func mulChecked(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, ErrOverflow
	}
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a > math.MaxInt64/b {
		return 0, ErrOverflow
	}
	return a * b, nil
}

func addChecked(a, b int64) (int64, error) {
	if a < 0 || b < 0 || a > math.MaxInt64-b {
		return 0, ErrOverflow
	}
	return a + b, nil
}

func ceilPer1k(tokens, microPer1k int64) (int64, error) {
	prod, err := mulChecked(tokens, microPer1k)
	if err != nil {
		return 0, err
	}
	if prod == 0 {
		return 0, nil
	}
	q := prod / 1000
	if prod%1000 != 0 {
		return addChecked(q, 1)
	}
	return q, nil
}

// ComputeCostMicro computes conservative ceiling-rounded micro-dollar cost with overflow checks.
func (p PriceSnapshot) ComputeCostMicro(u Usage) (int64, error) {
	inC, err := ceilPer1k(u.InputTokens, p.InputMicroPer1k)
	if err != nil {
		return 0, err
	}
	cacheC, err := ceilPer1k(u.CachedInputTokens, p.CachedInputMicroPer1k)
	if err != nil {
		return 0, err
	}
	outC, err := ceilPer1k(u.OutputTokens, p.OutputMicroPer1k)
	if err != nil {
		return 0, err
	}
	otherC, err := mulChecked(u.OtherUnits, p.OtherFlatMicro)
	if err != nil {
		return 0, err
	}
	sum, err := addChecked(inC, cacheC)
	if err != nil {
		return 0, err
	}
	sum, err = addChecked(sum, outC)
	if err != nil {
		return 0, err
	}
	return addChecked(sum, otherC)
}

type Request struct {
	LogicalID     string
	ModelSnapshot string
	MaxUsage      Usage
	PromptDigest  string // Pre-redacted hash only; raw prompts are never persisted.
}

func (r Request) ParamDigest() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|%d|%d|%d|%s", r.ModelSnapshot, r.MaxUsage.InputTokens, r.MaxUsage.CachedInputTokens, r.MaxUsage.OutputTokens, r.MaxUsage.OtherUnits, r.PromptDigest)
	return hex.EncodeToString(h.Sum(nil))
}

type Reservation struct {
	MaxUsage      Usage         `json:"maxUsage"`
	LogicalID     string        `json:"logicalId"`
	ParamDigest   string        `json:"paramDigest"`
	PriceVersion  string        `json:"priceVersion"`
	Price         PriceSnapshot `json:"price"` // Bound immutably at reserve time.
	State         string        `json:"state"`
	ReservedMicro int64         `json:"reservedMicro"`
	ActualMicro   int64         `json:"actualMicro,omitempty"`
	OverageMicro  int64         `json:"overageMicro,omitempty"`
	SettledUsage  *Usage        `json:"settledUsage,omitempty"`
	Note          string        `json:"note,omitempty"`
	ReconcileFlag bool          `json:"reconcileFlag,omitempty"`
}

type persistedState struct {
	Schema             string                  `json:"schema"`
	Enabled            bool                    `json:"enabled"`
	BudgetMicro        int64                   `json:"budgetMicro"`
	MaxCalls           int                     `json:"maxCalls"`
	Frozen             bool                    `json:"frozen"`
	FreezeReason       string                  `json:"freezeReason,omitempty"`
	SettledMicro       int64                   `json:"settledMicro"`
	OutstandingMicro   int64                   `json:"outstandingMicro"`
	ActiveCalls        int                     `json:"activeCalls"`
	TotalActualOverage int64                   `json:"totalActualOverage"`
	Reservations       map[string]*Reservation `json:"reservations"`
}

// Config defaults strictly fail-closed: Enabled=false, BudgetMicro=0, MaxCalls=0.
// Presence of provider API keys in environment variables NEVER enables spending.
type Config struct {
	Enabled     bool
	BudgetMicro int64
	MaxCalls    int
	StatePath   string
	Price       PriceSnapshot
	Now         func() time.Time
}

type Ledger struct {
	mu       sync.Mutex
	absState string
	lockPath string
	cfg      Config
	state    persistedState
}

func freshState(cfg Config) persistedState {
	return persistedState{
		Schema:       LedgerSchema,
		Enabled:      cfg.Enabled,
		BudgetMicro:  cfg.BudgetMicro,
		MaxCalls:     cfg.MaxCalls,
		Reservations: map[string]*Reservation{},
	}
}

func applyConfigBounds(st *persistedState, cfg Config) {
	// Never resurrect higher or enabled limits from stale disk state.
	st.Enabled = st.Enabled && cfg.Enabled
	st.BudgetMicro = min(st.BudgetMicro, cfg.BudgetMicro)
	st.MaxCalls = min(st.MaxCalls, cfg.MaxCalls)
}

var errCorrupt = errors.New("invalid budget state, reconcile before use")

func recompute(st *persistedState) error {
	var settled, outstanding, overage int64
	active := 0
	if st.Schema != LedgerSchema || st.Reservations == nil || st.MaxCalls < 0 || st.BudgetMicro < 0 || st.Frozen != (st.FreezeReason != "") {
		return errCorrupt
	}
	for id, r := range st.Reservations {
		if r == nil || id == "" || id != r.LogicalID || len(r.ParamDigest) != 64 || r.Price.validateFields() != nil || r.Price.Version != r.PriceVersion {
			return errCorrupt
		}
		if _, err := hex.DecodeString(r.ParamDigest); err != nil {
			return errCorrupt
		}
		cost, err := r.Price.ComputeCostMicro(r.MaxUsage)
		if err != nil || cost != r.ReservedMicro {
			return errCorrupt
		}
		if r.State != StateSettled && (r.SettledUsage != nil || r.ActualMicro != 0 || r.OverageMicro != 0 || r.ReconcileFlag) {
			return errCorrupt
		}
		switch r.State {
		case StateSettled:
			if r.SettledUsage == nil {
				return errCorrupt
			}
			actual, e := r.Price.ComputeCostMicro(*r.SettledUsage)
			if e != nil || r.ActualMicro != actual || r.OverageMicro != max(0, actual-cost) || (!st.Frozen && (r.OverageMicro > 0 || r.ReconcileFlag)) {
				return errCorrupt
			}
			settled, err = addChecked(settled, actual)
			if err == nil {
				overage, err = addChecked(overage, r.OverageMicro)
			}
			active++
		case StateReserved, StateIssued, StateUnsettled:
			outstanding, err = addChecked(outstanding, cost)
			active++
		case StateCanceledUnsent:
		default:
			return errCorrupt
		}
		if err != nil {
			return err
		}
	}
	if _, err := addChecked(settled, outstanding); err != nil {
		return err
	}
	st.SettledMicro, st.OutstandingMicro, st.ActiveCalls, st.TotalActualOverage = settled, outstanding, active, overage
	return nil
}

func readStateFile(path string, cfg Config) (persistedState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return freshState(cfg), nil
		}
		return persistedState{}, err
	}
	var st persistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		return persistedState{}, fmt.Errorf("corrupt budget ledger state: %w", err)
	}
	// Only accept the canonical writer format. This also rejects duplicate keys,
	// unknown fields, absent required zeroes and explicit null substitutions.
	var compact bytes.Buffer
	encoded, e := json.Marshal(st)
	if e != nil || json.Compact(&compact, raw) != nil || !bytes.Equal(compact.Bytes(), encoded) {
		return persistedState{}, errCorrupt
	}
	old := st
	if err := recompute(&st); err != nil || old.SettledMicro != st.SettledMicro || old.OutstandingMicro != st.OutstandingMicro || old.ActiveCalls != st.ActiveCalls || old.TotalActualOverage != st.TotalActualOverage {
		return persistedState{}, errCorrupt
	}
	applyConfigBounds(&st, cfg)
	return st, nil
}

func writeStateAtomic(path string, st persistedState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (l *Ledger) withLockedState(persistOnOK bool, fn func(*persistedState) (bool, error)) error {
	if l.absState == "" {
		l.mu.Lock()
		defer l.mu.Unlock()
		cp := l.cloneInMem()
		applyConfigBounds(&cp, l.cfg)
		dirty, err := fn(&cp)
		if dirty || err == nil {
			if e := recompute(&cp); e != nil {
				return e
			}
			l.state = cp
		}
		return err
	}

	pm := pathMutex(l.absState)
	pm.Lock()
	defer pm.Unlock()

	lf, err := os.OpenFile(l.lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)

	if _, err := os.Stat(l.absState); os.IsNotExist(err) {
		info, e := lf.Stat()
		if e != nil || info.Size() != 0 {
			return errCorrupt
		}
	}
	st, err := readStateFile(l.absState, l.cfg)
	if err != nil {
		return err
	}
	forcePersist, callErr := fn(&st)
	if (callErr == nil && persistOnOK) || forcePersist {
		if e := recompute(&st); e != nil {
			return e
		}
		if _, e := lf.WriteAt([]byte("v2"), 0); e != nil {
			return e
		}
		if e := lf.Sync(); e != nil {
			return e
		}
		if werr := writeStateAtomic(l.absState, st); werr != nil {
			return werr
		}
		l.mu.Lock()
		l.state = st
		l.mu.Unlock()
	} else {
		l.mu.Lock()
		l.state = st
		l.mu.Unlock()
	}
	return callErr
}

func (l *Ledger) cloneInMem() persistedState {
	b, _ := json.Marshal(l.state)
	var cp persistedState
	_ = json.Unmarshal(b, &cp)
	if cp.Reservations == nil {
		cp.Reservations = map[string]*Reservation{}
	}
	return cp
}

func Open(cfg Config) (*Ledger, error) {
	if cfg.MaxCalls < 0 || cfg.BudgetMicro < 0 {
		return nil, errCorrupt
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	l := &Ledger{
		cfg:   cfg,
		state: freshState(cfg),
	}
	if cfg.StatePath != "" {
		abs, err := filepath.Abs(cfg.StatePath)
		if err != nil {
			return nil, err
		}
		l.absState = abs
		l.lockPath = abs + ".lock"
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return nil, err
		}
		// Probe sidecar lock creation immediately so unwritable paths fail closed.
		lf, err := os.OpenFile(l.lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		_ = lf.Close()
		// Validate any existing state file right away.
		if err := l.withLockedState(true, func(*persistedState) (bool, error) { return false, nil }); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// Reserve atomically checks enablement, price validity, freeze flag, idempotency,
// and remaining budget + call quota before durably persisting the reservation
// together with an immutable copy of the active PriceSnapshot.
func (l *Ledger) Reserve(req Request) (Reservation, bool, error) {
	var out Reservation
	var dup bool
	err := l.withLockedState(true, func(st *persistedState) (bool, error) {
		if !st.Enabled || st.BudgetMicro <= 0 || st.MaxCalls <= 0 {
			return false, ErrDisabled
		}
		if req.LogicalID == "" || req.ModelSnapshot == "" {
			return false, errors.New("missing logicalId or modelSnapshot")
		}
		digest := req.ParamDigest()
		if existing, ok := st.Reservations[req.LogicalID]; ok {
			if existing.ParamDigest != digest {
				return false, ErrParamMismatch
			}
			out = *existing
			dup = true
			return false, nil
		}
		if st.Frozen {
			return false, ErrFrozen
		}
		if err := l.cfg.Price.Validate(l.cfg.Now()); err != nil || req.ModelSnapshot != l.cfg.Price.ModelSnapshot {
			return false, ErrInvalidPrice
		}
		cost, err := l.cfg.Price.ComputeCostMicro(req.MaxUsage)
		if err != nil {
			return false, err
		}
		recompute(st)
		used, err := addChecked(st.SettledMicro, st.OutstandingMicro)
		if err != nil {
			return false, err
		}
		nextUsed, err := addChecked(used, cost)
		if err != nil {
			return false, err
		}
		if nextUsed > st.BudgetMicro || st.ActiveCalls+1 > st.MaxCalls {
			return false, ErrInsufficientBudget
		}
		res := &Reservation{
			LogicalID:     req.LogicalID,
			ParamDigest:   digest,
			PriceVersion:  l.cfg.Price.Version,
			Price:         l.cfg.Price,
			State:         StateReserved,
			ReservedMicro: cost, MaxUsage: req.MaxUsage,
		}
		st.Reservations[req.LogicalID] = res
		recompute(st)
		out = *res
		return true, nil
	})
	if err != nil {
		return Reservation{}, false, err
	}
	return out, dup, nil
}

// MarkIssued durably records that dispatch to the adapter has started.
// It re-checks enablement, budget bounds, and freeze flag so disabled or frozen
// ledgers can NEVER issue even a previously reserved unsent request.
func (l *Ledger) MarkIssued(logicalID string) error {
	return l.withLockedState(true, func(st *persistedState) (bool, error) {
		r, ok := st.Reservations[logicalID]
		if !ok || r.State != StateReserved {
			return false, ErrInvalidTransition
		}
		if !st.Enabled || st.BudgetMicro <= 0 || st.MaxCalls <= 0 {
			return false, ErrDisabled
		}
		if st.Frozen {
			return false, ErrFrozen
		}
		if e := recompute(st); e != nil {
			return false, e
		}
		if st.SettledMicro+st.OutstandingMicro > st.BudgetMicro || st.ActiveCalls > st.MaxCalls {
			return false, ErrInsufficientBudget
		}
		if err := r.Price.Validate(l.cfg.Now()); err != nil {
			return false, err
		}
		r.State = StateIssued
		return true, nil
	})
}

// MarkUnsettled keeps the full reservation locked on timeout, crash, missing usage, or ambiguous provider error.
func (l *Ledger) MarkUnsettled(logicalID, reason string) error {
	return l.withLockedState(true, func(st *persistedState) (bool, error) {
		r, ok := st.Reservations[logicalID]
		if !ok || (r.State != StateIssued && r.State != StateUnsettled) {
			return false, ErrInvalidTransition
		}
		r.State = StateUnsettled
		r.Note = reason
		return true, nil
	})
}

// CancelProvenUnsent releases a reservation ONLY if MarkIssued was never entered.
func (l *Ledger) CancelProvenUnsent(logicalID, reason string) error {
	return l.withLockedState(true, func(st *persistedState) (bool, error) {
		r, ok := st.Reservations[logicalID]
		if !ok {
			return false, ErrInvalidTransition
		}
		if r.State != StateReserved {
			return false, ErrNotProvenUnsent
		}
		r.State = StateCanceledUnsent
		r.Note = reason
		recompute(st)
		return true, nil
	})
}

// Settle records final usage once using the immutable PriceSnapshot bound at Reserve time.
// Identical duplicate receipts are idempotent. Conflicting receipts flag reconciliation
// and freeze new requests without overwriting settled spend. Actual overages are recorded
// unclipped and freeze new requests.
func (l *Ledger) Settle(logicalID string, usage Usage) (Reservation, bool, error) {
	var out Reservation
	var dup bool
	err := l.withLockedState(true, func(st *persistedState) (bool, error) {
		r, ok := st.Reservations[logicalID]
		if !ok {
			return false, ErrInvalidTransition
		}
		if err := r.Price.validateFields(); err != nil || r.Price.Version != r.PriceVersion {
			return false, ErrInvalidPrice
		}
		actual, err := r.Price.ComputeCostMicro(usage)
		if err != nil {
			return false, err
		}
		if r.State == StateSettled {
			if r.SettledUsage != nil && *r.SettledUsage == usage && r.ActualMicro == actual {
				out = *r
				dup = true
				return false, nil
			}
			r.ReconcileFlag = true
			st.Frozen = true
			st.FreezeReason = "conflicting_settlement:" + logicalID
			out = *r
			return true, ErrSettlementConflict
		}
		if r.State != StateIssued && r.State != StateUnsettled {
			return false, ErrInvalidTransition
		}
		uCopy := usage
		r.State = StateSettled
		r.SettledUsage = &uCopy
		r.ActualMicro = actual
		if actual > r.ReservedMicro {
			r.OverageMicro = actual - r.ReservedMicro
			st.Frozen = true
			st.FreezeReason = "actual_overage:" + logicalID
		}
		if e := recompute(st); e != nil {
			return false, e
		}
		if st.SettledMicro+st.OutstandingMicro > st.BudgetMicro {
			st.Frozen = true
			if st.FreezeReason == "" {
				st.FreezeReason = "budget_exceeded:" + logicalID
			}
		}
		out = *r
		return true, nil
	})
	if err != nil {
		return out, false, err
	}
	return out, dup, nil
}

type Snapshot struct {
	Schema             string `json:"schema"`
	Enabled            bool   `json:"enabled"`
	BudgetMicro        int64  `json:"budgetMicro"`
	MaxCalls           int    `json:"maxCalls"`
	Frozen             bool   `json:"frozen"`
	FreezeReason       string `json:"freezeReason,omitempty"`
	SettledMicro       int64  `json:"settledMicro"`
	OutstandingMicro   int64  `json:"outstandingMicro"`
	ActiveCalls        int    `json:"activeCalls"`
	TotalActualOverage int64  `json:"totalActualOverage"`
	RemainingMicro     int64  `json:"remainingMicro"`
	Source             string `json:"source"`
}

func (l *Ledger) Snapshot() Snapshot {
	var snap Snapshot
	err := l.withLockedState(false, func(st *persistedState) (bool, error) {
		recompute(st)
		rem := st.BudgetMicro - st.SettledMicro - st.OutstandingMicro
		if rem < 0 {
			rem = 0
		}
		snap = Snapshot{
			Schema: LedgerSchema, Enabled: st.Enabled, BudgetMicro: st.BudgetMicro,
			MaxCalls: st.MaxCalls, Frozen: st.Frozen, FreezeReason: st.FreezeReason,
			SettledMicro: st.SettledMicro, OutstandingMicro: st.OutstandingMicro,
			ActiveCalls: st.ActiveCalls, TotalActualOverage: st.TotalActualOverage,
			RemainingMicro: rem, Source: "synthetic_offline_ledger",
		}
		return false, nil
	})
	if err != nil {
		return Snapshot{Frozen: true, RemainingMicro: -1, OutstandingMicro: -1, SettledMicro: -1, Source: "unavailable", FreezeReason: "read_error"}
	}
	return snap
}
