package operatorapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
)

type sseFrame struct {
	id      string
	event   string
	data    string
	comment string
}

func readSSEFrames(t *testing.T, r io.Reader, want int) []sseFrame {
	t.Helper()
	sc := bufio.NewScanner(r)
	var frames []sseFrame
	var cur sseFrame
	hasFields := false
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if hasFields {
				frames = append(frames, cur)
				if want > 0 && len(frames) >= want {
					return frames
				}
				cur = sseFrame{}
				hasFields = false
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			frames = append(frames, sseFrame{comment: strings.TrimSpace(strings.TrimPrefix(line, ":"))})
			if want > 0 && len(frames) >= want {
				return frames
			}
			continue
		}
		hasFields = true
		switch {
		case strings.HasPrefix(line, "id: "):
			cur.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			cur.event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.data = strings.TrimPrefix(line, "data: ")
		}
	}
	if hasFields {
		frames = append(frames, cur)
	}
	return frames
}

func waitForReset(t *testing.T, srv *Server, ck *http.Cookie, path, lastID string) (int, sseFrame, string) {
	t.Helper()
	req := newReq(http.MethodGet, path, "")
	req.AddCookie(ck)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.Handler().ServeHTTP(rec, req)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("SSE handler did not exit for Last-Event-ID=%q", lastID)
	}
	raw := rec.Body.String()
	frames := readSSEFrames(t, strings.NewReader(raw), 1)
	if len(frames) == 0 {
		return rec.Code, sseFrame{}, raw
	}
	return rec.Code, frames[0], raw
}

func TestParseEventCursor(t *testing.T) {
	const s = "44444444-4444-4444-8444-444444444444"
	cases := []struct {
		raw       string
		hasCursor bool
		seq       int64
		ok        bool
	}{
		{"", false, 0, true},
		{s + ":0", true, 0, true},
		{s + ":25", true, 25, true},
		{s + ":01", false, 0, false},
		{s + ":-1", false, 0, false},
		{s + ":", false, 0, false},
		{s + ":abc", false, 0, false},
		{s + ":1:2", false, 0, false},
		{"not-a-uuid:1", false, 0, false},
	}
	for _, tc := range cases {
		gotStream, gotSeq, gotHas, gotOK := parseEventCursor(tc.raw)
		if gotOK != tc.ok || gotHas != tc.hasCursor || gotSeq != tc.seq || (tc.ok && tc.hasCursor && gotStream != s) {
			t.Fatalf("parseEventCursor(%q) = (%q,%d,%v,%v), want ok=%v has=%v seq=%d", tc.raw, gotStream, gotSeq, gotHas, gotOK, tc.ok, tc.hasCursor, tc.seq)
		}
	}
}

func TestSSEGuardsBackfillResetsAndRedaction(t *testing.T) {
	const s1 = "44444444-4444-4444-8444-444444444444"
	const s2 = "55555555-5555-4555-8555-555555555555"
	now := time.Date(2026, 12, 27, 22, 0, 0, 0, time.UTC)
	db := newFakeDB(now)

	var logMu sync.Mutex
	var logs []AuditEntry
	var batchFnMu sync.Mutex
	var batchFn func(afterSeq int64, limit int) (proposal.ReviewEventBatch, error)

	rev := &fakeReviewer{
		db:     db,
		login:  "rev-a",
		expiry: now.Add(5 * time.Minute),
		eventsFn: func(_ context.Context, _, _ string, afterSeq int64, limit int) (proposal.ReviewEventBatch, error) {
			batchFnMu.Lock()
			fn := batchFn
			batchFnMu.Unlock()
			return fn(afterSeq, limit)
		},
	}
	setBatch := func(fn func(afterSeq int64, limit int) (proposal.ReviewEventBatch, error)) {
		batchFnMu.Lock()
		batchFn = fn
		batchFnMu.Unlock()
	}

	srv, err := NewServer(Config{
		AllowedHosts:       []string{testHost},
		AllowedOrigin:      testOrigin,
		SecureCookies:      false,
		SessionTTL:         2 * time.Minute,
		StreamPollInterval: 15 * time.Millisecond,
		HeartbeatInterval:  40 * time.Millisecond,
		StreamMaxBacklog:   10,
		Now:                func() time.Time { return now },
		Logger: func(e AuditEntry) {
			logMu.Lock()
			logs = append(logs, e)
			logMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ck, csrf, tok := enroll(t, srv, Principal{OperatorID: "alice", Workspace: "demo", Store: rev})

	// Unauthorized, bad Host, Origin, Sec-Fetch-Site, query string and bad cursor checks.
	setBatch(func(_ int64, _ int) (proposal.ReviewEventBatch, error) {
		return proposal.ReviewEventBatch{Stream: s1, LastSeq: 2, TotalProposals: 1}, nil
	})
	badReqs := []struct {
		name string
		req  *http.Request
		want int
	}{
		{"missing-cookie", newReq(http.MethodGet, "/api/v1/runs/ww15/events", ""), http.StatusUnauthorized},
		{"bad-host", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/runs/ww15/events", ""); r.Host = "evil.example"; r.AddCookie(ck); return r }(), http.StatusBadRequest},
		{"bad-origin", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/runs/ww15/events", ""); r.Header.Set("Origin", "https://evil.example"); r.AddCookie(ck); return r }(), http.StatusForbidden},
		{"cross-site", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/runs/ww15/events", ""); r.Header.Set("Sec-Fetch-Site", "cross-site"); r.AddCookie(ck); return r }(), http.StatusForbidden},
		{"query-param", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/runs/ww15/events?after=1", ""); r.AddCookie(ck); return r }(), http.StatusBadRequest},
		{"bad-cursor", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/runs/ww15/events", ""); r.Header.Set("Last-Event-ID", "oops"); r.AddCookie(ck); return r }(), http.StatusBadRequest},
	}
	for _, tc := range badReqs {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, tc.req)
		if rec.Code != tc.want {
			t.Fatalf("%s: got %d (%s), want %d", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}

	// Reset cases: gap, expired cursor, cursor ahead, stream changed, snapshot truncated.
	resetCases := []struct {
		name       string
		lastID     string
		batch      proposal.ReviewEventBatch
		wantReason string
	}{
		{
			name:   "gap",
			lastID: s1 + ":1",
			batch: proposal.ReviewEventBatch{
				Stream: s1, LastSeq: 3, TotalProposals: 1,
				Events: []proposal.ReviewEvent{{Seq: 3, Operation: demoHandle, Stage: 3, Kind: "review.approved"}},
			},
			wantReason: "gap",
		},
		{
			name:       "cursor_expired",
			lastID:     s1 + ":1",
			batch:      proposal.ReviewEventBatch{Stream: s1, LastSeq: 12, TotalProposals: 1},
			wantReason: "cursor_expired",
		},
		{
			name:       "cursor_ahead",
			lastID:     s1 + ":9",
			batch:      proposal.ReviewEventBatch{Stream: s1, LastSeq: 5, TotalProposals: 1},
			wantReason: "cursor_ahead",
		},
		{
			name:       "stream_changed",
			lastID:     s1 + ":2",
			batch:      proposal.ReviewEventBatch{Stream: s2, LastSeq: 2, TotalProposals: 1},
			wantReason: "stream_changed",
		},
		{
			name:       "snapshot_truncated",
			lastID:     s1 + ":2",
			batch:      proposal.ReviewEventBatch{Stream: s1, LastSeq: 130, TotalProposals: 65},
			wantReason: "snapshot_truncated",
		},
	}
	for _, tc := range resetCases {
		setBatch(func(_ int64, _ int) (proposal.ReviewEventBatch, error) {
			return tc.batch, nil
		})
		code, frame, raw := waitForReset(t, srv, ck, "/api/v1/runs/ww15/events", tc.lastID)
		if code != http.StatusOK || frame.event != "reset" {
			t.Fatalf("%s: code=%d frame=%+v raw=%q", tc.name, code, frame, raw)
		}
		var payload SSEResetPayload
		if err := json.Unmarshal([]byte(frame.data), &payload); err != nil || payload.Reason != tc.wantReason {
			t.Fatalf("%s: payload=%+v err=%v", tc.name, payload, err)
		}
		if tc.wantReason == "snapshot_truncated" && (payload.TotalCount != 65 || payload.Limit != maxSnapshotItems || payload.Watermark != 0) {
			t.Fatalf("snapshot_truncated leaked watermark or wrong counts: %+v", payload)
		}
	}

	// Initial sync + live batch + duplicate-free cursor advance + heartbeat.
	var seq atomic.Int64
	seq.Store(2)
	setBatch(func(afterSeq int64, _ int) (proposal.ReviewEventBatch, error) {
		head := seq.Load()
		var out []proposal.ReviewEvent
		for i := afterSeq + 1; i <= head; i++ {
			out = append(out, proposal.ReviewEvent{Seq: i, Operation: demoHandle, Stage: int(i), Kind: "review.approved"})
		}
		return proposal.ReviewEventBatch{Stream: s1, LastSeq: head, TotalProposals: 1, Events: out}, nil
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	// Rebuild server with ts host/origin so real HTTP streaming works cleanly.
	srvLive, err := NewServer(Config{
		AllowedHosts:       []string{ts.Listener.Addr().String()},
		AllowedOrigin:      ts.URL,
		SecureCookies:      false,
		SessionTTL:         2 * time.Minute,
		StreamPollInterval: 15 * time.Millisecond,
		HeartbeatInterval:  45 * time.Millisecond,
		StreamMaxBacklog:   10,
		Now:                func() time.Time { return now },
		Logger: func(e AuditEntry) {
			logMu.Lock()
			logs = append(logs, e)
			logMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = srvLive.Handler()
	tokLive, err := srvLive.IssueEnrollment(Principal{OperatorID: "alice", Workspace: "demo", Store: rev}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	enReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/session", strings.NewReader(`{"token":"`+tokLive+`"}`))
	enReq.Header.Set("Origin", ts.URL)
	enReq.Header.Set("Content-Type", "application/json")
	enRes, err := ts.Client().Do(enReq)
	if err != nil || enRes.StatusCode != http.StatusCreated {
		t.Fatalf("live enroll failed: %v %v", enRes, err)
	}
	var enBody SessionResponse
	_ = json.NewDecoder(enRes.Body).Decode(&enBody)
	_ = enRes.Body.Close()
	ckLive := enRes.Cookies()[0]

	streamCtx, cancelStream := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelStream()
	sseReq, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, ts.URL+"/api/v1/runs/ww15/events", nil)
	sseReq.Header.Set("Origin", ts.URL)
	sseReq.AddCookie(ckLive)
	sseRes, err := ts.Client().Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseRes.Body.Close()
	if sseRes.StatusCode != http.StatusOK || !strings.HasPrefix(sseRes.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected SSE headers: %d %v", sseRes.StatusCode, sseRes.Header)
	}
	first := readSSEFrames(t, sseRes.Body, 1)
	if first[0].event != "reset" || !strings.Contains(first[0].data, `"initial_sync"`) || !strings.Contains(first[0].data, `"watermark":2`) {
		t.Fatalf("initial sync mismatch: %+v", first)
	}
	// Advance head from 2 -> 3 and expect batch + heartbeat with zero duplicates.
	seq.Store(3)
	var sawBatch, sawHeartbeat bool
	var rawBuf strings.Builder
	sc := bufio.NewScanner(sseRes.Body)
	var cur sseFrame
	hasFields := false
	for !(sawBatch && sawHeartbeat) && sc.Scan() {
		line := sc.Text()
		rawBuf.WriteString(line + "\n")
		if strings.HasPrefix(line, ":") {
			if strings.Contains(line, "heartbeat") {
				sawHeartbeat = true
			}
			continue
		}
		if line == "" {
			if hasFields {
				if cur.event == "batch" {
					if cur.id != s1+":3" || sawBatch {
						t.Fatalf("unexpected or duplicate batch frame: %+v", cur)
					}
					sawBatch = true
				}
				cur = sseFrame{}
				hasFields = false
			}
			continue
		}
		hasFields = true
		switch {
		case strings.HasPrefix(line, "id: "):
			cur.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			cur.event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.data = strings.TrimPrefix(line, "data: ")
		}
	}
	cancelStream()
	if !sawBatch || !sawHeartbeat {
		t.Fatalf("missing batch=%v or heartbeat=%v raw=%q", sawBatch, sawHeartbeat, rawBuf.String())
	}

	// Reconnecting with Last-Event-ID=s1:2 backfills seq 3 without re-emitting 1..2.
	recCtx, cancelRec := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelRec()
	recReq, _ := http.NewRequestWithContext(recCtx, http.MethodGet, ts.URL+"/api/v1/runs/ww15/events", nil)
	recReq.Header.Set("Origin", ts.URL)
	recReq.Header.Set("Last-Event-ID", s1+":2")
	recReq.AddCookie(ckLive)
	recRes, err := ts.Client().Do(recReq)
	if err != nil {
		t.Fatal(err)
	}
	defer recRes.Body.Close()
	backfill := readSSEFrames(t, recRes.Body, 1)
	if backfill[0].event != "batch" || backfill[0].id != s1+":3" || !strings.Contains(backfill[0].data, `"fromSeq":3,"toSeq":3`) {
		t.Fatalf("backfill mismatch: %+v", backfill)
	}
	cancelRec()

	// Redaction check across SSE body and audit logs.
	logMu.Lock()
	logJSON, _ := json.Marshal(logs)
	logMu.Unlock()
	for _, secret := range []string{tok, tokLive, ck.Value, ckLive.Value, csrf, enBody.CSRFToken, bodySecret, "FOREIGN-BODY"} {
		if bytes.Contains(logJSON, []byte(secret)) || strings.Contains(rawBuf.String(), secret) {
			t.Fatalf("SSE or audit log leaked secret %q", secret)
		}
	}
}

type blockingResponseWriter struct {
	hdr     http.Header
	started chan struct{}
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	writes  int
	status  int
}

func newBlockingResponseWriter() *blockingResponseWriter {
	return &blockingResponseWriter{
		hdr:     make(http.Header),
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
}

func (b *blockingResponseWriter) Header() http.Header { return b.hdr }
func (b *blockingResponseWriter) WriteHeader(code int) {
	b.mu.Lock()
	b.status = code
	b.mu.Unlock()
}
func (b *blockingResponseWriter) Flush() {}
func (b *blockingResponseWriter) Write(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	b.mu.Lock()
	b.writes++
	b.mu.Unlock()
	return len(p), nil
}

func TestSSESlowConsumerMaxStreamsAndCancellation(t *testing.T) {
	const s1 = "44444444-4444-4444-8444-444444444444"
	now := time.Date(2026, 12, 27, 22, 0, 0, 0, time.UTC)
	db := newFakeDB(now)
	secondPoll := make(chan context.Context, 1)
	var seq atomic.Int64
	seq.Store(0)
	var failErr atomic.Bool
	rev := &fakeReviewer{
		db:     db,
		login:  "rev-a",
		expiry: now.Add(5 * time.Minute),
		eventsFn: func(ctx context.Context, _, _ string, afterSeq int64, _ int) (proposal.ReviewEventBatch, error) {
			if failErr.Load() {
				return proposal.ReviewEventBatch{}, ErrUnavailable
			}
			// Only advance once the first batch has filled the single buffer slot.
			if afterSeq == 1 && seq.CompareAndSwap(1, 2) {
				secondPoll <- ctx
			}
			head := seq.Load()
			var out []proposal.ReviewEvent
			for i := afterSeq + 1; i <= head; i++ {
				out = append(out, proposal.ReviewEvent{Seq: i, Operation: demoHandle, Stage: 3, Kind: "review.approved"})
			}
			return proposal.ReviewEventBatch{Stream: s1, LastSeq: head, TotalProposals: 1, Events: out}, nil
		},
	}
	var logMu sync.Mutex
	var codes []string
	srv, err := NewServer(Config{
		AllowedHosts:          []string{testHost},
		AllowedOrigin:         testOrigin,
		SecureCookies:         false,
		SessionTTL:            2 * time.Minute,
		StreamPollInterval:    5 * time.Millisecond,
		HeartbeatInterval:     500 * time.Millisecond,
		StreamWriteTimeout:    50 * time.Millisecond,
		StreamBufferSize:      1,
		MaxStreamsPerOperator: 1,
		StreamMaxBacklog:      64,
		Now:                   func() time.Time { return now },
		Logger: func(e AuditEntry) {
			if e.Route == "/api/v1/runs/{run}/events" {
				logMu.Lock()
				codes = append(codes, e.Code)
				logMu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ck, csrf, _ := enroll(t, srv, Principal{OperatorID: "alice", Workspace: "demo", Store: rev})
	beforeG := runtime.NumGoroutine()

	// Slow consumer: writer blocks while buffer size is 1; enqueue drops subscriber cleanly.
	bw := newBlockingResponseWriter()
	slowReq := newReq(http.MethodGet, "/api/v1/runs/ww15/events", "")
	slowReq.AddCookie(ck)
	slowDone := make(chan struct{})
	go func() {
		defer close(slowDone)
		srv.Handler().ServeHTTP(bw, slowReq)
	}()
	select {
	case <-bw.started:
	case <-time.After(time.Second):
		t.Fatal("slow writer never received initial_sync")
	}
	// Second concurrent stream exceeds MaxStreamsPerOperator=1 -> 429.
	rec429 := httptest.NewRecorder()
	r429 := newReq(http.MethodGet, "/api/v1/runs/ww15/events", "")
	r429.AddCookie(ck)
	srv.Handler().ServeHTTP(rec429, r429)
	if rec429.Code != http.StatusTooManyRequests || !strings.Contains(rec429.Body.String(), "too_many_streams") {
		t.Fatalf("expected 429 too_many_streams, got %d %s", rec429.Code, rec429.Body.String())
	}
	// Pump 2 batches while writer is blocked to fill buffer=1 and trigger slow_consumer.
	seq.Store(1)
	select {
	case stream := <-secondPoll:
		select {
		case <-stream.Done():
		case <-time.After(time.Second):
			close(bw.release)
			t.Fatal("overflow did not cancel the blocked stream")
		}
	case <-time.After(time.Second):
		close(bw.release)
		t.Fatal("first batch never advanced the cursor")
	}
	close(bw.release)
	select {
	case <-slowDone:
	case <-time.After(2 * time.Second):
		t.Fatal("slow consumer did not exit")
	}

	// RevokeOperator cancels an active stream immediately.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	rec2 := httptest.NewRecorder()
	r2 := newReq(http.MethodGet, "/api/v1/runs/ww15/events", "").WithContext(ctx2)
	r2.AddCookie(ck)
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		srv.Handler().ServeHTTP(rec2, r2)
	}()
	time.Sleep(20 * time.Millisecond)
	srv.RevokeOperator("alice")
	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("RevokeOperator did not cancel active SSE stream")
	}

	// Mid-stream ErrUnavailable deletes session and exits with unauthorized.
	ck2, csrf2, _ := enroll(t, srv, Principal{OperatorID: "bob", Workspace: "demo", Store: rev})
	rec3 := httptest.NewRecorder()
	r3 := newReq(http.MethodGet, "/api/v1/runs/ww15/events", "")
	r3.AddCookie(ck2)
	done3 := make(chan struct{})
	go func() {
		defer close(done3)
		srv.Handler().ServeHTTP(rec3, r3)
	}()
	time.Sleep(20 * time.Millisecond)
	failErr.Store(true)
	select {
	case <-done3:
	case <-time.After(2 * time.Second):
		t.Fatal("mid-stream revocation did not stop SSE")
	}
	delRec := httptest.NewRecorder()
	delReq := newReq(http.MethodDelete, "/api/v1/session", "")
	delReq.AddCookie(ck2)
	delReq.Header.Set(csrfHeaderName, csrf2)
	srv.Handler().ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked session to return 401, got %d", delRec.Code)
	}
	_ = csrf
	// Initial connect when store returns ErrUnavailable must return HTTP 401 (before text/event-stream).
	ck3, _, _ := enroll(t, srv, Principal{OperatorID: "carol", Workspace: "demo", Store: rev})
	rec401 := httptest.NewRecorder()
	r401 := newReq(http.MethodGet, "/api/v1/runs/ww15/events", "")
	r401.AddCookie(ck3)
	srv.Handler().ServeHTTP(rec401, r401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("initial revoked connect got %d, want 401", rec401.Code)
	}
	if errors.Is(context.Background().Err(), context.Canceled) {
		t.Fatal("impossible")
	}
	time.Sleep(20 * time.Millisecond)
	if afterG := runtime.NumGoroutine(); afterG > beforeG+2 {
		t.Fatalf("possible goroutine leak: before=%d after=%d", beforeG, afterG)
	}
	logMu.Lock()
	joined := strings.Join(codes, ",")
	logMu.Unlock()
	for _, want := range []string{"slow_consumer", "too_many_streams", "unauthorized"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected audit code %q in %q", want, joined)
		}
	}
}

func TestSSEAtomicBatchPaginationAndMidGroupResets(t *testing.T) {
	const s = "44444444-4444-4444-8444-444444444444"
	opID := func(n int) string {
		return "11111111-1111-4111-8111-" + strings.Repeat("0", 12-len(strconvItoa(n))) + strconvItoa(n)
	}
	now := time.Date(2026, 12, 27, 22, 30, 0, 0, time.UTC)

	runPaged := func(t *testing.T, rows []proposal.ReviewEvent, afterStart int64, wantFrames int) []sseFrame {
		t.Helper()
		head := int64(len(rows))
		rev := &fakeReviewer{
			db:     newFakeDB(now),
			login:  "rev-a",
			expiry: now.Add(5 * time.Minute),
			eventsFn: func(_ context.Context, _, _ string, after int64, limit int) (proposal.ReviewEventBatch, error) {
				if after == head {
					return proposal.ReviewEventBatch{}, errors.New("stop polling")
				}
				end := min(int(after)+limit, len(rows))
				return proposal.ReviewEventBatch{
					Stream: s, LastSeq: head, TotalProposals: 16,
					Events: rows[after:end],
				}, nil
			},
		}
		srv, err := NewServer(Config{
			AllowedHosts: []string{testHost}, AllowedOrigin: testOrigin,
			SessionTTL: 2 * time.Minute, StreamPollInterval: 15 * time.Millisecond,
			StreamMaxBacklog: 64, Now: func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		ck, _, _ := enroll(t, srv, Principal{OperatorID: "alice", Workspace: "demo", Store: rev})
		req := newReq(http.MethodGet, "/api/v1/runs/ww15/events", "")
		req.AddCookie(ck)
		req.Header.Set("Last-Event-ID", s+":"+strconvItoa(int(afterStart)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return readSSEFrames(t, rec.Body, wantFrames)
	}

	build := func(spec []struct {
		op    int
		stage int
		kind  string
	}) []proposal.ReviewEvent {
		out := make([]proposal.ReviewEvent, 0, len(spec))
		for i, item := range spec {
			out = append(out, proposal.ReviewEvent{
				Seq: int64(i + 1), Operation: opID(item.op), Stage: item.stage, Kind: item.kind,
			})
		}
		return out
	}

	// Case 1 (exact Appendix B repro): 3..34 ends in readback.observed, 35 is verdict.CONFIRMED.
	var c1 []struct {
		op    int
		stage int
		kind  string
	}
	for i := 1; i <= 15; i++ {
		c1 = append(c1,
			struct{ op, stage int; kind string }{i, 1, "proposal.created"},
			struct{ op, stage int; kind string }{i, 2, "policy.review_required"},
		)
	}
	c1 = append(c1,
		struct{ op, stage int; kind string }{2, 3, "review.denied"},
		struct{ op, stage int; kind string }{1, 3, "review.approved"},
		struct{ op, stage int; kind string }{1, 4, "dispatch.claimed"},
		struct{ op, stage int; kind string }{1, 5, "readback.observed"},
		struct{ op, stage int; kind string }{1, 6, "verdict.CONFIRMED"},
	)
	frames := runPaged(t, build(c1), 2, 2)
	if len(frames) != 2 {
		t.Fatalf("case1 frames=%d", len(frames))
	}
	var b1, b2 SSEBatchPayload
	if err := json.Unmarshal([]byte(frames[0].data), &b1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(frames[1].data), &b2); err != nil {
		t.Fatal(err)
	}
	if b1.FromSeq != 3 || b1.ToSeq != 33 || b1.Events[len(b1.Events)-1].Kind != "dispatch.claimed" {
		t.Fatalf("case1 frame1 split or misaligned: %+v", b1)
	}
	if b2.FromSeq != 34 || b2.ToSeq != 35 || b2.Events[0].Kind != "readback.observed" || b2.Events[1].Kind != "verdict.CONFIRMED" {
		t.Fatalf("case1 frame2 mismatch: %+v", b2)
	}

	// Case 2: verdict.UNKNOWN at seq 32 followed by review.required at seq 33 must stay in one frame.
	var c2 []struct {
		op    int
		stage int
		kind  string
	}
	for i := 1; i <= 15; i++ {
		c2 = append(c2,
			struct{ op, stage int; kind string }{i, 1, "proposal.created"},
			struct{ op, stage int; kind string }{i, 2, "policy.review_required"},
		)
	}
	c2 = append(c2,
		struct{ op, stage int; kind string }{1, 5, "readback.observed"},
		struct{ op, stage int; kind string }{1, 6, "verdict.UNKNOWN"},
		struct{ op, stage int; kind string }{1, 7, "review.required"},
	)
	frames = runPaged(t, build(c2), 0, 2)
	if len(frames) != 2 {
		t.Fatalf("case2 frames=%d", len(frames))
	}
	if err := json.Unmarshal([]byte(frames[0].data), &b1); err != nil || b1.FromSeq != 1 || b1.ToSeq != 30 {
		t.Fatalf("case2 frame1 mismatch: %+v %v", b1, err)
	}
	if err := json.Unmarshal([]byte(frames[1].data), &b2); err != nil || b2.FromSeq != 31 || b2.ToSeq != 33 ||
		len(b2.Events) != 3 || b2.Events[2].Kind != "review.required" {
		t.Fatalf("case2 frame2 mismatch: %+v %v", b2, err)
	}

	// Case 3: proposal.created at seq 32 with policy.review_required at seq 33 trims to 31, then emits 32..33.
	var c3 []struct {
		op    int
		stage int
		kind  string
	}
	for i := 1; i <= 15; i++ {
		c3 = append(c3,
			struct{ op, stage int; kind string }{i, 1, "proposal.created"},
			struct{ op, stage int; kind string }{i, 2, "policy.review_required"},
		)
	}
	c3 = append(c3,
		struct{ op, stage int; kind string }{1, 3, "review.approved"},
		struct{ op, stage int; kind string }{16, 1, "proposal.created"},
		struct{ op, stage int; kind string }{16, 2, "policy.review_required"},
	)
	frames = runPaged(t, build(c3), 0, 2)
	if len(frames) != 2 {
		t.Fatalf("case3 frames=%d", len(frames))
	}
	if err := json.Unmarshal([]byte(frames[0].data), &b1); err != nil || b1.FromSeq != 1 || b1.ToSeq != 31 {
		t.Fatalf("case3 frame1 mismatch: %+v %v", b1, err)
	}
	if err := json.Unmarshal([]byte(frames[1].data), &b2); err != nil || b2.FromSeq != 32 || b2.ToSeq != 33 ||
		b2.Events[0].Kind != "proposal.created" || b2.Events[1].Kind != "policy.review_required" {
		t.Fatalf("case3 frame2 mismatch: %+v %v", b2, err)
	}

	// Case 4: complete pair ending cleanly at seq 32 followed by single event at seq 33 emits 32 then 1.
	var c4 []struct {
		op    int
		stage int
		kind  string
	}
	for i := 1; i <= 16; i++ {
		c4 = append(c4,
			struct{ op, stage int; kind string }{i, 1, "proposal.created"},
			struct{ op, stage int; kind string }{i, 2, "policy.review_required"},
		)
	}
	c4 = append(c4, struct{ op, stage int; kind string }{1, 3, "review.approved"})
	frames = runPaged(t, build(c4), 0, 2)
	if len(frames) != 2 {
		t.Fatalf("case4 frames=%d", len(frames))
	}
	if err := json.Unmarshal([]byte(frames[0].data), &b1); err != nil || b1.FromSeq != 1 || b1.ToSeq != 32 {
		t.Fatalf("case4 frame1 mismatch: %+v %v", b1, err)
	}
	if err := json.Unmarshal([]byte(frames[1].data), &b2); err != nil || b2.FromSeq != 33 || b2.ToSeq != 33 {
		t.Fatalf("case4 frame2 mismatch: %+v %v", b2, err)
	}

	// Case 5: cursor landing inside an atomic group triggers explicit mid_group_cursor reset.
	frames = runPaged(t, build(c1), 1, 1)
	if len(frames) != 1 || frames[0].event != "reset" || !strings.Contains(frames[0].data, `"mid_group_cursor"`) {
		t.Fatalf("mid-group cursor (policy.review_required) mismatch: %+v", frames)
	}
	frames = runPaged(t, build(c2), 31, 1)
	if len(frames) != 1 || frames[0].event != "reset" || !strings.Contains(frames[0].data, `"mid_group_cursor"`) {
		t.Fatalf("mid-group cursor (verdict.UNKNOWN) mismatch: %+v", frames)
	}
	frames = runPaged(t, build(c2), 32, 1)
	if len(frames) != 1 || frames[0].event != "reset" || !strings.Contains(frames[0].data, `"mid_group_cursor"`) {
		t.Fatalf("mid-group cursor (review.required) mismatch: %+v", frames)
	}

	// Case 6: mismatched operation inside a pair triggers group_boundary_error without looping.
	badRows := build([]struct {
		op    int
		stage int
		kind  string
	}{
		{1, 1, "proposal.created"},
		{2, 2, "policy.review_required"},
	})
	frames = runPaged(t, badRows, 0, 1)
	if len(frames) != 1 || frames[0].event != "reset" || !strings.Contains(frames[0].data, `"group_boundary_error"`) {
		t.Fatalf("mismatched group pair mismatch: %+v", frames)
	}
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
