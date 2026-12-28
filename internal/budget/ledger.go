// Package budget implements WW-24: an offline, fail-closed, durable model
// spend ledger with versioned synthetic price snapshots, integer micro-dollar
// ceiling rounding with overflow checks, atomic pre-reservation, restart
// recovery, and zero auto-refund on ambiguous timeouts/crashes.
package budget

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	LedgerSchema = "ww.model-budget.v1"

	StateReserved       = "reserved"
	StateIssued         = "issued"
	StateSettled        = "settled"
	StateUnsettled      = "unsettled"
	StateCanceledUnsent = "canceled_unsent"
)

var (
	ErrDisabled             = errors.New("model execution is disabled by default")
	ErrFrozen               = errors.New("budget ledger is frozen after overage or conflict")
	ErrInvalidPrice         = errors.New("missing, invalid, or expired price snapshot")
	ErrOverflow             = errors.New("monetary calculation overflow")
	ErrInsufficientBudget   = errors.New("insufficient remaining budget or call quota")
	ErrParamMismatch        = errors.New("logical request ID already bound to different parameters")
	ErrInvalidTransition    = errors.New("invalid reservation state transition")
	ErrSettlementConflict   = errors.New("conflicting settlement receipt; flagged for reconciliation")
	ErrNotProvenUnsent      = errors.New("cannot cancel or refund reservation that may have been sent")
)

// PriceSnapshot versions synthetic or explicit provider token rates in integer
// micro-dollars (1 USD = 1_000_000 micro-dollars) per 1,000 tokens.
type PriceSnapshot struct {
	Version              string    `json:"version"`
	Provider             string    `json:"provider"`
	ModelSnapshot        string    `json:"modelSnapshot"`
	Currency             string    `json:"currency"`
	Unit                 string    `json:"unit"` // "per_1k_tokens"
	Source               string    `json:"source"`
	InputMicroPer1k      int64     `json:"inputMicroPer1k"`
	CachedInputMicroPer1k int64    `json:"cachedInputMicroPer1k"`
	OutputMicroPer1k     int64     `json:"outputMicroPer1k"`
	OtherFlatMicro       int64     `json:"otherFlatMicro"`
	ValidFrom            time.Time `json:"validFrom"`
	ValidUntil           time.Time `json:"validUntil"`
}

func (p PriceSnapshot) Validate(now time.Time) error {
	if p.Version == "" || p.Provider == "" || p.ModelSnapshot == "" || p.Currency == "" || p.Unit != "per_1k_tokens" || p.Source == "" {
		return ErrInvalidPrice
	}
	if p.InputMicroPer1k < 0 || p.CachedInputMicroPer1k < 0 || p.OutputMicroPer1k < 0 || p.OtherFlatMicro < 0 {
		return ErrInvalidPrice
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
	LogicalID       string `json:"logicalId"`
	ParamDigest     string `json:"paramDigest"`
	PriceVersion    string `json:"priceVersion"`
	State           string `json:"state"`
	ReservedMicro   int64  `json:"reservedMicro"`
	ActualMicro     int64  `json:"actualMicro,omitempty"`
	OverageMicro    int64  `json:"overageMicro,omitempty"`
	SettledUsage    *Usage `json:"settledUsage,omitempty"`
	Note            string `json:"note,omitempty"`
	ReconcileFlag   bool   `json:"reconcileFlag,omitempty"`
}

type persistedState struct {
	Schema          string                  `json:"schema"`
	Enabled         bool                    `json:"enabled"`
	BudgetMicro     int64                   `json:"budgetMicro"`
	MaxCalls        int                     `json:"maxCalls"`
	Frozen          bool                    `json:"frozen"`
	FreezeReason    string                  `json:"freezeReason,omitempty"`
	SettledMicro    int64                   `json:"settledMicro"`
	OutstandingMicro int64                  `json:"outstandingMicro"`
	ActiveCalls     int                     `json:"activeCalls"`
	TotalActualOverage int64                `json:"totalActualOverage"`
	Reservations    map[string]*Reservation `json:"reservations"`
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
	mu    sync.Mutex
	cfg   Config
	state persistedState
}

func Open(cfg Config) (*Ledger, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	l := &Ledger{
		cfg: cfg,
		state: persistedState{
			Schema:       LedgerSchema,
			Enabled:      cfg.Enabled,
			BudgetMicro:  cfg.BudgetMicro,
			MaxCalls:     cfg.MaxCalls,
			Reservations: map[string]*Reservation{},
		},
	}
	if cfg.StatePath != "" {
		if raw, err := os.ReadFile(cfg.StatePath); err == nil {
			if err := json.Unmarshal(raw, &l.state); err != nil {
				return nil, fmt.Errorf("corrupt budget ledger state: %w", err)
			}
			if l.state.Reservations == nil {
				l.state.Reservations = map[string]*Reservation{}
			}
			// Keep configured enablement bounded by fail-closed defaults on restart.
			l.state.Enabled = cfg.Enabled
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return l, nil
}

func (l *Ledger) persistLocked() error {
	if l.cfg.StatePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(l.cfg.StatePath), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(l.state, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := l.cfg.StatePath + ".tmp"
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
	return os.Rename(tmp, l.cfg.StatePath)
}

func (l *Ledger) recomputeLocked() {
	var settled, outstanding, overage int64
	active := 0
	for _, r := range l.state.Reservations {
		switch r.State {
		case StateSettled:
			settled += r.ActualMicro
			overage += r.OverageMicro
			active++
		case StateReserved, StateIssued, StateUnsettled:
			outstanding += r.ReservedMicro
			active++
		case StateCanceledUnsent:
			// Proven unsent: releases reserved quota.
		}
	}
	l.state.SettledMicro = settled
	l.state.OutstandingMicro = outstanding
	l.state.ActiveCalls = active
	l.state.TotalActualOverage = overage
}

// Reserve atomically checks enablement, price validity, freeze flag, idempotency,
// and remaining budget + call quota before durably persisting the reservation.
func (l *Ledger) Reserve(req Request) (Reservation, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.state.Enabled || l.state.BudgetMicro <= 0 || l.state.MaxCalls <= 0 {
		return Reservation{}, false, ErrDisabled
	}
	if req.LogicalID == "" || req.ModelSnapshot == "" {
		return Reservation{}, false, errors.New("missing logicalId or modelSnapshot")
	}
	digest := req.ParamDigest()
	if existing, ok := l.state.Reservations[req.LogicalID]; ok {
		if existing.ParamDigest != digest {
			return Reservation{}, false, ErrParamMismatch
		}
		return *existing, true, nil
	}
	if l.state.Frozen {
		return Reservation{}, false, ErrFrozen
	}
	if err := l.cfg.Price.Validate(l.cfg.Now()); err != nil || req.ModelSnapshot != l.cfg.Price.ModelSnapshot {
		return Reservation{}, false, ErrInvalidPrice
	}
	cost, err := l.cfg.Price.ComputeCostMicro(req.MaxUsage)
	if err != nil {
		return Reservation{}, false, err
	}
	l.recomputeLocked()
	used, err := addChecked(l.state.SettledMicro, l.state.OutstandingMicro)
	if err != nil {
		return Reservation{}, false, err
	}
	nextUsed, err := addChecked(used, cost)
	if err != nil {
		return Reservation{}, false, err
	}
	if nextUsed > l.state.BudgetMicro || l.state.ActiveCalls+1 > l.state.MaxCalls {
		return Reservation{}, false, ErrInsufficientBudget
	}
	res := &Reservation{
		LogicalID:     req.LogicalID,
		ParamDigest:   digest,
		PriceVersion:  l.cfg.Price.Version,
		State:         StateReserved,
		ReservedMicro: cost,
	}
	l.state.Reservations[req.LogicalID] = res
	l.recomputeLocked()
	if err := l.persistLocked(); err != nil {
		delete(l.state.Reservations, req.LogicalID)
		l.recomputeLocked()
		return Reservation{}, false, err
	}
	return *res, false, nil
}

// MarkIssued durably records that dispatch to the adapter has started.
// After MarkIssued, timeouts or crashes can NEVER auto-refund.
func (l *Ledger) MarkIssued(logicalID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.state.Reservations[logicalID]
	if !ok {
		return ErrInvalidTransition
	}
	if r.State != StateReserved {
		return ErrInvalidTransition
	}
	prev := r.State
	r.State = StateIssued
	if err := l.persistLocked(); err != nil {
		r.State = prev
		return err
	}
	return nil
}

// MarkUnsettled keeps the full reservation locked on timeout, crash, missing usage, or ambiguous provider error.
func (l *Ledger) MarkUnsettled(logicalID, reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.state.Reservations[logicalID]
	if !ok || (r.State != StateIssued && r.State != StateUnsettled) {
		return ErrInvalidTransition
	}
	r.State = StateUnsettled
	r.Note = reason
	return l.persistLocked()
}

// CancelProvenUnsent releases a reservation ONLY if MarkIssued was never entered.
func (l *Ledger) CancelProvenUnsent(logicalID, reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.state.Reservations[logicalID]
	if !ok {
		return ErrInvalidTransition
	}
	if r.State != StateReserved {
		return ErrNotProvenUnsent
	}
	r.State = StateCanceledUnsent
	r.Note = reason
	l.recomputeLocked()
	return l.persistLocked()
}

// Settle records final usage once. Identical duplicate receipts are idempotent.
// Conflicting receipts flag reconciliation and freeze new requests without overwriting settled spend.
// Actual overages above reserved/budget are recorded accurately (never truncated) and freeze new requests.
func (l *Ledger) Settle(logicalID string, usage Usage) (Reservation, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.state.Reservations[logicalID]
	if !ok {
		return Reservation{}, false, ErrInvalidTransition
	}
	actual, err := l.cfg.Price.ComputeCostMicro(usage)
	if err != nil {
		return Reservation{}, false, err
	}
	if r.State == StateSettled {
		if r.SettledUsage != nil && *r.SettledUsage == usage && r.ActualMicro == actual {
			return *r, true, nil
		}
		r.ReconcileFlag = true
		l.state.Frozen = true
		l.state.FreezeReason = "conflicting_settlement:" + logicalID
		_ = l.persistLocked()
		return *r, false, ErrSettlementConflict
	}
	if r.State != StateIssued && r.State != StateUnsettled {
		return Reservation{}, false, ErrInvalidTransition
	}
	uCopy := usage
	r.State = StateSettled
	r.SettledUsage = &uCopy
	r.ActualMicro = actual
	if actual > r.ReservedMicro {
		r.OverageMicro = actual - r.ReservedMicro
		l.state.Frozen = true
		l.state.FreezeReason = "actual_overage:" + logicalID
	}
	l.recomputeLocked()
	if l.state.SettledMicro+l.state.OutstandingMicro > l.state.BudgetMicro {
		l.state.Frozen = true
		if l.state.FreezeReason == "" {
			l.state.FreezeReason = "budget_exceeded:" + logicalID
		}
	}
	if err := l.persistLocked(); err != nil {
		return Reservation{}, false, err
	}
	return *r, false, nil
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
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recomputeLocked()
	rem := l.state.BudgetMicro - l.state.SettledMicro - l.state.OutstandingMicro
	if rem < 0 {
		rem = 0
	}
	return Snapshot{
		Schema: LedgerSchema, Enabled: l.state.Enabled, BudgetMicro: l.state.BudgetMicro,
		MaxCalls: l.state.MaxCalls, Frozen: l.state.Frozen, FreezeReason: l.state.FreezeReason,
		SettledMicro: l.state.SettledMicro, OutstandingMicro: l.state.OutstandingMicro,
		ActiveCalls: l.state.ActiveCalls, TotalActualOverage: l.state.TotalActualOverage,
		RemainingMicro: rem, Source: "synthetic_offline_ledger",
	}
}
