package perf_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/perf"
	"github.com/dehuixu2002/WriteWitness/internal/policy"
)

func TestPerfSmokeAccountingAndDescriptiveLabels(t *testing.T) {
	rep, err := perf.Run(perf.Options{
		Mode:    "smoke",
		Warmup:  20 * time.Millisecond,
		Measure: 160 * time.Millisecond,
		Rate:    50,
		Clients: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Targets.TargetOnly {
		t.Fatalf("frozen targets must remain labeled targetOnly")
	}
	if rep.FullPlan.Cells != 288 || rep.FullPlan.Primary != 270 || rep.FullPlan.Anchors != 18 || rep.FullPlan.TotalEstimatedSeconds != 288*75 {
		t.Fatalf("unexpected full matrix plan: %+v", rep.FullPlan)
	}
	if len(rep.Cells) != 14 {
		t.Fatalf("expected 14 smoke cells (noop + cold anchor + 2x5 interleaved + 512B full + anchor), got %d", len(rep.Cells))
	}
	for _, c := range rep.Cells {
		// Exact zero-leak request accounting.
		if c.Offered != c.Started+c.DroppedOrRejected+c.MissedArrivals {
			t.Fatalf("cell %s offered mismatch: %+v", c.Mode, c)
		}
		if c.Started != c.Completed+c.Timeouts+c.BusinessRejects+c.UnplannedTransportErrors {
			t.Fatalf("cell %s started mismatch: %+v", c.Mode, c)
		}
		if c.TotalLatency.Samples < perf.DescriptiveThreshold && c.TotalLatency.Confidence != "descriptive" {
			t.Fatalf("cell %s under 10k samples must be labeled descriptive, got %q", c.Mode, c.TotalLatency.Confidence)
		}
		if c.Completed == 0 || c.BusinessRejects != 0 || c.UnplannedTransportErrors != 0 || c.Status != "pass" {
			t.Fatalf("cell %s expected healthy completed ops without rejects/errors: status=%s completed=%d rejects=%d err=%d reason=%s",
				c.Mode, c.Status, c.Completed, c.BusinessRejects, c.UnplannedTransportErrors, c.ErrorReason)
		}
		if c.Mode != "noop_driver" && c.TargetEffects != c.Completed {
			t.Fatalf("cell %s targetEffects=%d != completed=%d", c.Mode, c.TargetEffects, c.Completed)
		}
		if (c.Mode == "claim_audit" || c.Mode == "full_verification") && (c.DurabilityTier != "fsync_append" || c.DurableEventsPerSec <= 0) {
			t.Fatalf("cell %s must record fsync-backed durable events: tier=%s durable=%.2f", c.Mode, c.DurabilityTier, c.DurableEventsPerSec)
		}
	}
	if rep.Env.DBContainerRSS[:3] != "N/A" || rep.Env.EventToUI[:3] != "N/A" {
		t.Fatalf("unmeasured metrics must report N/A with reason: %+v", rep.Env)
	}
	if err := perf.WriteReport(filepath.Join(t.TempDir(), "perf"), rep); err != nil {
		t.Fatal(err)
	}
	rep.Cells[0].Offered++
	if perf.WriteReport(t.TempDir(), rep) == nil {
		t.Fatal("inconsistent offered count exported as pass")
	}
}

func TestPerfUnwritableJournalFailsClosed(t *testing.T) {
	pol, err := policy.Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"claim_audit", "full_verification"} {
		// Pass a directory itself so opening the journal file fails deterministically.
		c := perf.RunCell(perf.CellSpec{
			Mode: mode, PayloadB: 256, Clients: 1, RateOpsSec: 20, Repeat: 1,
			Measure: 110 * time.Millisecond,
		}, pol, t.TempDir())
		if c.Status == "pass" || c.Completed != 0 || c.UnplannedTransportErrors == 0 {
			t.Fatalf("mode %s MUST fail closed when journal cannot open: status=%q completed=%d errors=%d durable=%.2f reason=%q",
				mode, c.Status, c.Completed, c.UnplannedTransportErrors, c.DurableEventsPerSec, c.ErrorReason)
		}
	}
}

func TestInvalidOptions(t *testing.T) {
	for _, opts := range []perf.Options{{Mode: "typo"}, {Measure: -1}, {Clients: -1}} {
		if _, err := perf.Run(opts); err == nil {
			t.Fatal("invalid options accepted")
		}
	}
}
