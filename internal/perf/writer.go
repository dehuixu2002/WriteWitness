package perf

import "io"

// Only the synthetic cell uses this writer. Each worker can have one
// outstanding append. Never wait for more work to fill a batch.
const batchLimit = 8

type appendRequest struct {
	line string
	done chan error
}

type cellWriter struct {
	pending chan appendRequest
	stopped chan struct{}
}

func startWriter(f journal, probe *cellProbe) *cellWriter {
	w := &cellWriter{make(chan appendRequest, batchLimit), make(chan struct{})}
	go w.serve(f, probe)
	return w
}

func (w *cellWriter) append(line string) error {
	r := appendRequest{line, make(chan error, 1)}
	w.pending <- r
	return <-r.done
}

// All producers must have returned before stop or file close.
func (w *cellWriter) stop() {
	close(w.pending)
	<-w.stopped
}

func (w *cellWriter) serve(f journal, probe *cellProbe) {
	defer close(w.stopped)
	var failed error
	var buf []byte
	for first := range w.pending {
		var batch [batchLimit]appendRequest
		batch[0] = first
		n := 1 + min(len(w.pending), batchLimit-1)
		for i := 1; i < n; i++ {
			batch[i] = <-w.pending
		}
		if failed == nil {
			buf = buf[:0]
			for _, r := range batch[:n] {
				buf = append(buf, r.line...)
			}
			var written int
			written, failed = f.Write(buf)
			if failed == nil && written != len(buf) {
				failed = io.ErrShortWrite
			}
			if failed == nil {
				failed = syncJournal(f, probe)
			}
		}
		// A partial tail or uncertain sync poisons every subsequent append.
		for _, r := range batch[:n] {
			r.done <- failed
		}
	}
}
