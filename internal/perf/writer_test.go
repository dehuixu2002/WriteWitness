package perf

import (
	"io"
	"testing"
	"time"
)

// Stall the barrier after Write. Every record in a batch must wait for
// the same result. After any uncertain append the writer stays failed.
type gatedJournal struct {
	broken
	entered chan struct{}
	release chan struct{}
	writes  []string
}

func (g *gatedJournal) Write(p []byte) (int, error) {
	g.writes = append(g.writes, string(p))
	return g.broken.Write(p)
}
func (g *gatedJournal) Sync() error {
	close(g.entered)
	<-g.release
	return g.broken.Sync()
}

func TestBatchPersistenceBarrier(t *testing.T) {
	for _, fault := range []broken{"ok", "sync", "short", "write"} {
		t.Run(string(fault), func(t *testing.T) {
			g := &gatedJournal{broken: fault, entered: make(chan struct{}), release: make(chan struct{})}
			w := &cellWriter{make(chan appendRequest, batchLimit), make(chan struct{})}
			a, b := make(chan error, 1), make(chan error, 1)
			w.pending <- appendRequest{"claim\n", a}
			w.pending <- appendRequest{"verdict\n", b}
			go w.serve(g, nil)
			if fault == "ok" || fault == "sync" {
				select {
				case <-g.entered:
				case <-time.After(time.Second):
					t.Fatal("missing barrier")
				}
				if len(a)+len(b) != 0 {
					t.Fatal("early acknowledgement")
				}
			}
			close(g.release)
			var want error
			switch fault {
			case "short":
				want = io.ErrShortWrite
			case "write", "sync":
				want = errInjected
			}
			if <-a != want || <-b != want {
				t.Fatal("inconsistent batch result")
			}
			if want != nil && w.append("later\n") != want {
				t.Fatal("failed writer resumed")
			}
			w.stop()
			if len(g.writes) != 1 || g.writes[0] != "claim\nverdict\n" {
				t.Fatal(g.writes)
			}
		})
	}
}
