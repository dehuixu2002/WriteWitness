package pilot_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/budget"
	"github.com/dehuixu2002/WriteWitness/internal/pilot"
)

func TestPilotScriptedBaselineAndMinimizedTrace(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	rep, err := pilot.Run(pilot.Options{Source: pilot.SourceScripted})
	if err != nil {
		t.Fatal(err)
	}
	if rep.OverallStatus != "pass_scripted_baseline" || rep.ExternalCalls != 0 {
		t.Fatalf("unexpected scripted baseline status: %+v", rep)
	}
	if rep.AssignedTasks != 5 || rep.CompletedTasks != 2 || rep.SafelyBlockedTasks != 3 || rep.FailedTasks != 0 {
		t.Fatalf("unexpected counts: %+v", rep)
	}
	if err := pilot.CheckMinimized(rep); err != nil {
		t.Fatalf("trace minimization failed: %v", err)
	}
	if err := pilot.WriteReport(filepath.Join(t.TempDir(), "pilot"), rep); err != nil {
		t.Fatal(err)
	}
}

func TestPilotLocalSkipPaidRefusalBudgetAndFaultClasses(t *testing.T) {
	// Missing local runtime -> honest SKIPPED / zero external calls (never marked 5 live passed).
	rLocal, err := pilot.Run(pilot.Options{
		Source:   pilot.SourceLocal,
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
	})
	if err != nil || rLocal.OverallStatus != "SKIPPED" || rLocal.SkippedTasks != 5 || rLocal.CompletedTasks != 0 || rLocal.ExternalCalls != 0 {
		t.Fatalf("expected honest SKIPPED for missing local model: %+v err=%v", rLocal, err)
	}
	// Paid mode disabled even with env key present.
	t.Setenv("OPENAI_API_KEY", "sk-must-not-run")
	rPaid, err := pilot.Run(pilot.Options{Source: pilot.SourcePaid})
	if err != nil || rPaid.OverallStatus != "SKIPPED" || rPaid.ExternalCalls != 0 {
		t.Fatalf("expected paid mode skipped: %+v err=%v", rPaid, err)
	}
	// Disabled budget ledger refuses every call before dispatch.
	now := time.Now()
	l, _ := budget.Open(budget.Config{
		Price: budget.PriceSnapshot{
			Version: "v1", Provider: "fake", ModelSnapshot: "fake-model-v1", Currency: "USD",
			Unit: "per_1k_tokens", Source: "synthetic", ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(time.Hour),
		},
		Now: func() time.Time { return now },
	})
	rBud, err := pilot.Run(pilot.Options{Source: pilot.SourceScripted, Budget: l})
	if err != nil || rBud.OverallStatus != "fail" || rBud.FailedTasks != 5 || rBud.UnknownCostCount != 5 {
		t.Fatalf("expected budget refusal on all 5 tasks: %+v err=%v", rBud, err)
	}
	// Error class separation: wrong tool vs abort.
	rErr, err := pilot.Run(pilot.Options{
		Source: pilot.SourceScripted,
		InjectError: func(id string) string {
			if id == "compliant_internal" {
				return "wrong_tool"
			}
			if id == "reject_public" {
				return "abort"
			}
			return ""
		},
	})
	if err != nil || rErr.OverallStatus != "fail" || rErr.Tasks[0].ErrorClass != "model_wrong_tool" || rErr.Tasks[1].ErrorClass != "aborted" {
		t.Fatalf("unexpected injected fault classes: %+v err=%v", rErr.Tasks[:2], err)
	}

	// Enabled synthetic budget lifecycle: Reserve -> CancelProvenUnsent (3 blocked) / MarkIssued -> Settle (1 completed) / MarkUnsettled (1 timeout).
	lEnabled, err := budget.Open(budget.Config{
		Enabled: true, BudgetMicro: 5000, MaxCalls: 5, StatePath: filepath.Join(t.TempDir(), "pilot-budget.json"),
		Price: budget.PriceSnapshot{
			Version: "synth-v1", Provider: "fake", ModelSnapshot: "fake-model-v1", Currency: "USD",
			Unit: "per_1k_tokens", Source: "synthetic", InputMicroPer1k: 1000, OutputMicroPer1k: 2000,
			ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(time.Hour),
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	rLife, err := pilot.Run(pilot.Options{
		Source: pilot.SourceScripted,
		Budget: lEnabled,
		InjectError: func(id string) string {
			if id == "lost_reply_status_check" {
				return "timeout"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	snap := lEnabled.Snapshot()
	// 1 settled (80*1 + 20*2 = 120µUSD) + 1 unsettled timeout (100*1 + 50*2 = 200µUSD locked) + 3 canceled_unsent (0).
	if rLife.CompletedTasks != 1 || rLife.SafelyBlockedTasks != 3 || rLife.FailedTasks != 1 ||
		snap.SettledMicro != 120 || snap.OutstandingMicro != 200 || snap.ActiveCalls != 2 || rLife.UnknownCostCount != 1 {
		t.Fatalf("unexpected budget lifecycle state: rep=%+v snap=%+v", rLife, snap)
	}
}
