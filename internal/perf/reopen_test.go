package perf

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/policy"
)

// Abrupt process exit without Close after each acknowledged boundary.
// The harness has no replay executor. Reopen read-only and check the prefix.
func TestAcknowledgedPrefix(t *testing.T) {
	const claim = "{\"op\":1,\"ev\":\"claim.committed\",\"bytes\":256}\n"
	const verdict = "{\"op\":1,\"ev\":\"verdict.CONFIRMED\"}\n"
	if stage := os.Getenv("WW_PERF_CHILD_STAGE"); stage != "" {
		f, err := os.OpenFile("events", os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}
		w := startWriter(f, nil)
		if err := w.append(claim); err != nil {
			t.Fatal(err)
		}
		if stage == "both" {
			if err := w.append(verdict); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(37)
	}
	for stage, want := range map[string]string{"claim": claim, "both": claim + verdict} {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		c := exec.Command(exe, "-test.run=^TestAcknowledgedPrefix$")
		c.Dir = t.TempDir()
		c.Env = append(os.Environ(), "WW_PERF_CHILD_STAGE="+stage)
		out, err := c.CombinedOutput()
		if c.ProcessState == nil || c.ProcessState.ExitCode() != 37 {
			t.Fatalf("%s: %v %s", stage, err, out)
		}
		b, err := os.ReadFile(filepath.Join(c.Dir, "events"))
		if err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", stage, b, err)
		}
	}
}

// Check the actual worker path under contention, including interleaved batches.
func TestJournalOperationOrder(t *testing.T) {
	pol, err := policy.Default()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "events")
	c := RunCell(CellSpec{Mode: "full_verification", Clients: 8, PayloadB: 256, RateOpsSec: 500, Measure: 80 * time.Millisecond}, pol, path)
	if c.Status != "pass" || c.Completed == 0 || c.TargetEffects != c.Completed {
		t.Fatal(c.Status, c.ErrorReason)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	state := map[int64]string{}
	for s.Scan() {
		var e struct {
			Op int64
			Ev string
		}
		if err := json.Unmarshal(s.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		switch {
		case e.Ev == "claim.committed" && state[e.Op] == "":
		case e.Ev == "verdict.CONFIRMED" && state[e.Op] == "claim.committed":
		default:
			t.Fatalf("invalid transition for %d: %s -> %s", e.Op, state[e.Op], e.Ev)
		}
		state[e.Op] = e.Ev
	}
	if s.Err() != nil || int64(len(state)) != c.Completed {
		t.Fatal("journal count mismatch", s.Err())
	}
	for id, ev := range state {
		if ev != "verdict.CONFIRMED" {
			t.Fatalf("missing verdict for %d", id)
		}
	}
}
