package perf

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/policy"
)

// Each test process runs one cell so peak RSS is isolated by condition.
func TestJournalStudy(t *testing.T) {
	raw := os.Getenv("WW_STUDY_RATE")
	if raw == "" {
		t.Skip("opt-in single-cell measurement")
	}
	rate, err := strconv.Atoi(raw)
	if err != nil || rate < 1 || rate > 500 {
		t.Fatal("invalid rate")
	}
	pol, err := policy.Default()
	if err != nil {
		t.Fatal(err)
	}
	var probe cellProbe
	cell := runCell(CellSpec{Mode: "full_verification", Clients: 8, QueueCap: 64, PayloadB: 256, RateOpsSec: rate, Warmup: 100 * time.Millisecond, Measure: time.Second}, pol, filepath.Join(t.TempDir(), "log"), &probe)
	b, err := json.Marshal(struct {
		CellResult
		cellProbe
	}{cell, probe})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(string(b))
	if cell.Status != "pass" || cell.Completed != cell.Started || cell.TargetEffects != cell.Completed {
		t.Fatal("invalid study cell")
	}
}
