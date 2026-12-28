package perf_test

import (
	"path/filepath"
	"testing"
	"time"

	"writewitness.local/ww/internal/perf"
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
	if rep.FullPlan.Cells != 270 || rep.FullPlan.TotalEstimatedSeconds != 270*75 {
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
		if c.Completed == 0 || c.BusinessRejects != 0 || c.UnplannedTransportErrors != 0 {
			t.Fatalf("cell %s expected healthy completed ops without rejects/errors: completed=%d rejects=%d err=%d", c.Mode, c.Completed, c.BusinessRejects, c.UnplannedTransportErrors)
		}
	}
	if rep.Env.DBContainerRSS[:3] != "N/A" || rep.Env.EventToUI[:3] != "N/A" {
		t.Fatalf("unmeasured metrics must report N/A with reason: %+v", rep.Env)
	}
	if err := perf.WriteReport(filepath.Join(t.TempDir(), "perf"), rep); err != nil {
		t.Fatal(err)
	}
}
