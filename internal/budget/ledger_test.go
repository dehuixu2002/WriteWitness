package budget_test

import (
	"errors"
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"writewitness.local/ww/internal/budget"
)

func syntheticPrice(now time.Time) budget.PriceSnapshot {
	return budget.PriceSnapshot{
		Version: "synth-2026-12-28", Provider: "fake-offline", ModelSnapshot: "fake-model-v1",
		Currency: "USD", Unit: "per_1k_tokens", Source: "synthetic_test_snapshot",
		InputMicroPer1k: 1000, CachedInputMicroPer1k: 250, OutputMicroPer1k: 2000, OtherFlatMicro: 500,
		ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(time.Hour),
	}
}

func TestBudgetDefaultDisabledEvenWithEnvKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-synthetic-should-never-enable-spend")
	t.Setenv("GEMINI_API_KEY", "AIza-synthetic-should-never-enable-spend")
	now := time.Now()
	l, err := budget.Open(budget.Config{Price: syntheticPrice(now), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = l.Reserve(budget.Request{LogicalID: "r1", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 10}})
	if !errors.Is(err, budget.ErrDisabled) {
		t.Fatalf("expected ErrDisabled with default zero budget even when env keys exist, got %v", err)
	}
}

func TestBudgetCeilingRoundingOverflowAndInvalidPrice(t *testing.T) {
	now := time.Now()
	p := syntheticPrice(now)
	// 1 input token @ 1000/1k = 1µUSD; 1 cached token @ 250/1k rounds up to 1µUSD; 1 output @ 2000/1k = 2µUSD.
	c, err := p.ComputeCostMicro(budget.Usage{InputTokens: 1, CachedInputTokens: 1, OutputTokens: 1, OtherUnits: 1})
	if err != nil || c != 504 {
		t.Fatalf("expected ceiling-rounded cost 504 micro-USD, got %d err=%v", c, err)
	}
	if _, err := p.ComputeCostMicro(budget.Usage{InputTokens: math.MaxInt64}); !errors.Is(err, budget.ErrOverflow) {
		t.Fatalf("expected overflow error, got %v", err)
	}
	expired := p
	expired.ValidUntil = now.Add(-time.Second)
	l, _ := budget.Open(budget.Config{Enabled: true, BudgetMicro: 10000, MaxCalls: 5, Price: expired, Now: func() time.Time { return now }})
	if _, _, err := l.Reserve(budget.Request{LogicalID: "exp", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 10}}); !errors.Is(err, budget.ErrInvalidPrice) {
		t.Fatalf("expected ErrInvalidPrice for expired snapshot, got %v", err)
	}
	if _, _, err := l.Reserve(budget.Request{LogicalID: "missing", ModelSnapshot: "other-model", MaxUsage: budget.Usage{InputTokens: 10}}); !errors.Is(err, budget.ErrInvalidPrice) {
		t.Fatalf("expected ErrInvalidPrice for unknown model snapshot, got %v", err)
	}
}

func TestBudgetExactBoundaryConcurrentRaceAndParamMismatch(t *testing.T) {
	now := time.Now()
	p := syntheticPrice(now)
	// Each call reserves 1000 input (1000) + 500 output (1000) = 2000 micro-USD. Budget fits strictly 1 call.
	l, _ := budget.Open(budget.Config{Enabled: true, BudgetMicro: 2000, MaxCalls: 4, StatePath: filepath.Join(t.TempDir(), "ledger.json"), Price: p, Now: func() time.Time { return now }})
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, _, err := l.Reserve(budget.Request{LogicalID: "race-" + string(rune('a'+n)), ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000, OutputTokens: 500}})
			if err == nil {
				wins.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("expected strictly 1 winner for last budget slot, got %d", wins.Load())
	}
	// Idempotent same ID vs parameter mismatch.
	l2, _ := budget.Open(budget.Config{Enabled: true, BudgetMicro: 10000, MaxCalls: 4, Price: p, Now: func() time.Time { return now }})
	_, dup, err := l2.Reserve(budget.Request{LogicalID: "k1", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 500}})
	if err != nil || dup {
		t.Fatalf("first reserve failed: dup=%v err=%v", dup, err)
	}
	_, dup, err = l2.Reserve(budget.Request{LogicalID: "k1", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 500}})
	if err != nil || !dup {
		t.Fatalf("expected idempotent replay: dup=%v err=%v", dup, err)
	}
	if _, _, err := l2.Reserve(budget.Request{LogicalID: "k1", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 501}}); !errors.Is(err, budget.ErrParamMismatch) {
		t.Fatalf("expected ErrParamMismatch, got %v", err)
	}
}

func TestBudgetRestartNoAutoRefundDelayedConflictAndOverageFreeze(t *testing.T) {
	now := time.Now()
	p := syntheticPrice(now)
	statePath := filepath.Join(t.TempDir(), "state.json")
	cfg := budget.Config{Enabled: true, BudgetMicro: 5000, MaxCalls: 5, StatePath: statePath, Price: p, Now: func() time.Time { return now }}
	l, err := budget.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Case 1: Proven-unsent cancel releases quota.
	if _, _, err := l.Reserve(budget.Request{LogicalID: "unsent", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); err != nil {
		t.Fatal(err)
	}
	if err := l.CancelProvenUnsent("unsent", "aborted_before_dispatch"); err != nil {
		t.Fatal(err)
	}
	if l.Snapshot().OutstandingMicro != 0 {
		t.Fatalf("expected proven-unsent cancel to free reservation")
	}
	// Case 2: Reserve -> issue -> timeout/crash -> restart -> still outstanding (NO auto-refund!).
	if _, _, err := l.Reserve(budget.Request{LogicalID: "ambig", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000, OutputTokens: 500}}); err != nil {
		t.Fatal(err)
	}
	if err := l.MarkIssued("ambig"); err != nil {
		t.Fatal(err)
	}
	if err := l.MarkUnsettled("ambig", "provider_timeout"); err != nil {
		t.Fatal(err)
	}
	restarted, err := budget.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.CancelProvenUnsent("ambig", "attempt_refund"); !errors.Is(err, budget.ErrNotProvenUnsent) {
		t.Fatalf("issued/unsettled call must NEVER auto-refund, got %v", err)
	}
	if restarted.Snapshot().OutstandingMicro != 2000 {
		t.Fatalf("expected 2000 micro-USD still locked after restart, got %+v", restarted.Snapshot())
	}
	// Case 3: Delayed usage settles with overage (actual 6000 > reserved 2000 and > budget 5000) -> records actual & freezes!
	res, _, err := restarted.Settle("ambig", budget.Usage{InputTokens: 2000, OutputTokens: 2000})
	if err != nil || res.ActualMicro != 6000 || res.OverageMicro != 4000 {
		t.Fatalf("expected actual=6000 overage=4000 (never truncated), got %+v err=%v", res, err)
	}
	snap := restarted.Snapshot()
	if !snap.Frozen || snap.SettledMicro != 6000 || snap.TotalActualOverage != 4000 {
		t.Fatalf("expected frozen ledger recording full actual spend, got %+v", snap)
	}
	// Duplicate identical settlement is idempotent.
	if _, dup, err := restarted.Settle("ambig", budget.Usage{InputTokens: 2000, OutputTokens: 2000}); err != nil || !dup {
		t.Fatalf("expected idempotent duplicate settlement, dup=%v err=%v", dup, err)
	}
	// Conflicting settlement flags reconciliation without overwriting actual spend.
	if _, _, err := restarted.Settle("ambig", budget.Usage{InputTokens: 1000, OutputTokens: 100}); !errors.Is(err, budget.ErrSettlementConflict) {
		t.Fatalf("expected ErrSettlementConflict, got %v", err)
	}
	if restarted.Snapshot().SettledMicro != 6000 {
		t.Fatalf("conflicting receipt must not overwrite settled spend")
	}
	if _, _, err := restarted.Reserve(budget.Request{LogicalID: "after-freeze", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1}}); !errors.Is(err, budget.ErrFrozen) {
		t.Fatalf("expected ErrFrozen blocking new requests, got %v", err)
	}
}
