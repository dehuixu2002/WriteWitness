package budget_test

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/budget"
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

func TestBudgetTwoInstancesShareFileAndBlockDoubleSpend(t *testing.T) {
	now := time.Now()
	p := syntheticPrice(now)
	statePath := filepath.Join(t.TempDir(), "shared.json")
	cfg := budget.Config{Enabled: true, BudgetMicro: 1000, MaxCalls: 1, StatePath: statePath, Price: p, Now: func() time.Time { return now }}
	a, err := budget.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := budget.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Reserve(budget.Request{LogicalID: "one", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); err != nil {
		t.Fatalf("A reserve failed: %v", err)
	}
	if err := a.MarkIssued("one"); err != nil {
		t.Fatalf("A mark issued failed: %v", err)
	}
	if _, _, err := b.Reserve(budget.Request{LogicalID: "two", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); !errors.Is(err, budget.ErrInsufficientBudget) {
		t.Fatalf("second instance B MUST be blocked by shared state, got err=%v", err)
	}
	if err := b.MarkIssued("two"); !errors.Is(err, budget.ErrInvalidTransition) {
		t.Fatalf("B mark issued on unreserved request must fail, got %v", err)
	}
}

func TestBudgetRestartLoweredLimitBlocksReserveAndPreReservedIssue(t *testing.T) {
	now := time.Now()
	p := syntheticPrice(now)
	statePath := filepath.Join(t.TempDir(), "lowered.json")
	cfg1 := budget.Config{Enabled: true, BudgetMicro: 2000, MaxCalls: 2, StatePath: statePath, Price: p, Now: func() time.Time { return now }}
	l1, err := budget.Open(cfg1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l1.Reserve(budget.Request{LogicalID: "issued-one", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); err != nil {
		t.Fatal(err)
	}
	if err := l1.MarkIssued("issued-one"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l1.Reserve(budget.Request{LogicalID: "pending-two", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); err != nil {
		t.Fatal(err)
	}
	// Reopen with BudgetMicro=0, MaxCalls=0: must reflect 0/0 limits while keeping historical liability 2000.
	cfgZero := budget.Config{Enabled: true, BudgetMicro: 0, MaxCalls: 0, StatePath: statePath, Price: p, Now: func() time.Time { return now }}
	l2, err := budget.Open(cfgZero)
	if err != nil {
		t.Fatal(err)
	}
	snap := l2.Snapshot()
	if snap.BudgetMicro != 0 || snap.MaxCalls != 0 || snap.OutstandingMicro != 2000 {
		t.Fatalf("reopen must apply new 0/0 limits while keeping 2000 liability: %+v", snap)
	}
	if _, _, err := l2.Reserve(budget.Request{LogicalID: "three", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1}}); !errors.Is(err, budget.ErrDisabled) {
		t.Fatalf("zero budget after reopen must block Reserve, got %v", err)
	}
	if err := l2.MarkIssued("pending-two"); !errors.Is(err, budget.ErrDisabled) {
		t.Fatalf("zero budget after reopen must block MarkIssued on pre-reserved item, got %v", err)
	}
	// Also test freeze before MarkIssued.
	l3, err := budget.Open(budget.Config{Enabled: true, BudgetMicro: 5000, MaxCalls: 5, StatePath: filepath.Join(t.TempDir(), "frz.json"), Price: p, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l3.Reserve(budget.Request{LogicalID: "f1", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l3.Reserve(budget.Request{LogicalID: "f2", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); err != nil {
		t.Fatal(err)
	}
	if err := l3.MarkIssued("f1"); err != nil {
		t.Fatal(err)
	}
	// Overage settles f1 and freezes ledger; f2 (still reserved) must NOT be issued.
	if _, _, err := l3.Settle("f1", budget.Usage{InputTokens: 2000}); err != nil {
		t.Fatal(err)
	}
	if err := l3.MarkIssued("f2"); !errors.Is(err, budget.ErrFrozen) {
		t.Fatalf("frozen ledger must block MarkIssued on pre-reserved item, got %v", err)
	}
}

func TestBudgetSettlesWithReservedPriceSnapshotNotNewConfigPrice(t *testing.T) {
	now := time.Now()
	pOld := syntheticPrice(now) // InputMicroPer1k = 1000
	statePath := filepath.Join(t.TempDir(), "price.json")
	l1, err := budget.Open(budget.Config{Enabled: true, BudgetMicro: 5000, MaxCalls: 5, StatePath: statePath, Price: pOld, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l1.Reserve(budget.Request{LogicalID: "old-rate", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); err != nil {
		t.Fatal(err)
	}
	if err := l1.MarkIssued("old-rate"); err != nil {
		t.Fatal(err)
	}
	// Update price snapshot to 10x cheaper rate (100 micro-USD / 1k).
	pNew := pOld
	pNew.Version = "synth-v2"
	pNew.InputMicroPer1k = 100
	l2, err := budget.Open(budget.Config{Enabled: true, BudgetMicro: 5000, MaxCalls: 5, StatePath: statePath, Price: pNew, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	res, _, err := l2.Settle("old-rate", budget.Usage{InputTokens: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if res.ActualMicro != 1000 || res.PriceVersion != "synth-2026-12-28" {
		t.Fatalf("settlement MUST use reserved price snapshot (1000, v1), got actual=%d ver=%s", res.ActualMicro, res.PriceVersion)
	}
}

func TestBudgetSubprocessHelper(t *testing.T) {
	if os.Getenv("WW_BUDGET_SUBPROC") != "1" {
		return
	}
	now := time.Now()
	p := syntheticPrice(now)
	statePath := os.Getenv("WW_BUDGET_PATH")
	id := os.Getenv("WW_BUDGET_ID")
	l, err := budget.Open(budget.Config{Enabled: true, BudgetMicro: 1000, MaxCalls: 1, StatePath: statePath, Price: p, Now: func() time.Time { return now }})
	if err != nil {
		os.Exit(3)
	}
	if _, _, err := l.Reserve(budget.Request{LogicalID: id, ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1000}}); err != nil {
		if errors.Is(err, budget.ErrInsufficientBudget) {
			os.Exit(10)
		}
		os.Exit(4)
	}
	if err := l.MarkIssued(id); err != nil {
		os.Exit(5)
	}
	os.Exit(0)
}

func TestBudgetCrossProcessRaceAndCorruptStateAndPersistRollback(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "subproc.json")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var wins, blocked atomic.Int32
	for i := range 2 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			cmd := exec.Command(exe, "-test.run=^TestBudgetSubprocessHelper$")
			cmd.Env = append(os.Environ(), "WW_BUDGET_SUBPROC=1", "WW_BUDGET_PATH="+statePath, fmt.Sprintf("WW_BUDGET_ID=proc-%d", n))
			err := cmd.Run()
			if err == nil {
				wins.Add(1)
			} else if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 10 {
				blocked.Add(1)
			} else {
				t.Errorf("unexpected child error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if wins.Load() != 1 || blocked.Load() != 1 {
		t.Fatalf("expected strictly 1 cross-process winner and 1 blocked, got wins=%d blocked=%d", wins.Load(), blocked.Load())
	}

	// Corrupt state fails closed.
	badPath := filepath.Join(t.TempDir(), "corrupt.json")
	if err := os.WriteFile(badPath, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := budget.Open(budget.Config{Enabled: true, BudgetMicro: 5000, MaxCalls: 5, StatePath: badPath, Price: syntheticPrice(now), Now: func() time.Time { return now }}); err == nil {
		t.Fatalf("corrupt state must fail closed")
	}

	// Persist failure must not leave phantom in-memory reservation.
	roDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(roDir, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := budget.Open(budget.Config{Enabled: true, BudgetMicro: 5000, MaxCalls: 5, StatePath: filepath.Join(roDir, "ledger.json"), Price: syntheticPrice(now), Now: func() time.Time { return now }}); err == nil {
		t.Fatalf("unwritable state lock path must fail closed")
	}
}

func TestRejectMalformedExistingState(t *testing.T) {
	now := time.Now()
	cfg := budget.Config{StatePath: filepath.Join(t.TempDir(), "state"), Enabled: true, BudgetMicro: 1000, MaxCalls: 1, Price: syntheticPrice(now)}
	for _, bad := range []string{"{}", "null", `{"reservations":{"lost":{"state":"unexpected"}}}`} {
		if err := os.WriteFile(cfg.StatePath, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if l, e := budget.Open(cfg); e == nil {
			_, _, e = l.Reserve(budget.Request{LogicalID: "x", ModelSnapshot: "fake-model-v1", MaxUsage: budget.Usage{InputTokens: 1}})
			t.Errorf("accepted %s reserve err %v", bad, e)
		}
		if b, _ := os.ReadFile(cfg.StatePath); string(b) != bad {
			t.Error("overwrote evidence")
		}
	}
}

func TestStaleWorkerAndStateLoss(t *testing.T) {
	cfg := budget.Config{Enabled: true, MaxCalls: 2, BudgetMicro: 1000, StatePath: filepath.Join(t.TempDir(), "ledger"), Price: syntheticPrice(time.Now())}
	a, e := budget.Open(cfg)
	if e != nil {
		t.Fatal(e)
	}
	req := budget.Request{LogicalID: "x", ModelSnapshot: cfg.Price.ModelSnapshot, MaxUsage: budget.Usage{InputTokens: 10}}
	if _, _, e = a.Reserve(req); e != nil {
		t.Fatal(e)
	}
	cfg.MaxCalls = 0
	if _, e = budget.Open(cfg); e != nil {
		t.Fatal(e)
	}
	if a.MarkIssued("x") == nil {
		t.Fatal("stale limit")
	}
	if e = os.Remove(cfg.StatePath); e != nil {
		t.Fatal(e)
	}
	if _, e = budget.Open(cfg); e == nil || a.Snapshot().RemainingMicro != -1 {
		t.Fatal("missing state reset")
	}
}
