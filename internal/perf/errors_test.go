package perf

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type broken string

var errInjected = errors.New("injected")

func (b broken) Write(p []byte) (int, error) {
	if b == "short" {
		return len(p) - 1, nil
	}
	if b == "write" {
		return 0, errInjected
	}
	return len(p), nil
}
func (b broken) Sync() error {
	if b == "sync" {
		return errInjected
	}
	return nil
}
func (b broken) Close() error {
	if b == "close" {
		return errInjected
	}
	return nil
}
func TestMicroFailures(t *testing.T) {
	f, e := os.CreateTemp(t.TempDir(), "file")
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
	for _, m := range []MicroResult{durable(nil, errInjected), durable(f, nil), durable(broken("write"), nil), durable(broken("short"), nil), durable(broken("sync"), nil), durable(broken("close"), nil), micro("", nil, 1, 1, ""), micro("", []float64{1}, 1, 0, "")} {
		if m.Status != "invalid" || m.OpsPerSec != nil || m.Latency != nil || m.Failures == 0 {
			t.Fatal(m)
		}
	}
	if RunCell(CellSpec{}, nil, "").Status != "invalid" {
		t.Fatal("duration")
	}
	d := t.TempDir()
	if WriteReport(d, Report{Mode: "smoke"}) == nil || WriteReport(filepath.Join(f.Name(), "bad"), Report{Mode: "plan"}) == nil {
		t.Fatal("export")
	}
}
