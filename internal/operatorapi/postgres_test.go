//go:build dbintegration

package operatorapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/jackc/pgx/v5"
)

func login(t *testing.T, ctx context.Context, user, db, env string) *pgx.Conn {
	t.Helper()
	if os.Getenv(env) == "" || os.Getenv("PGHOST") == "" {
		t.Fatal("missing disposable cluster credentials")
	}
	cfg, err := pgx.ParseConfig("sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	cfg.User, cfg.Database, cfg.Password = user, db, os.Getenv(env)
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func makePending(t *testing.T, ctx context.Context, gw *pgx.Conn, ws, run string) string {
	t.Helper()
	e := proposal.Enrollment{
		Workspace: ws, Subject: "alice", Role: "assistant", Run: run, Task: "op-task", Slot: "only",
		Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: "verifier.v1",
		TargetVersion: 7, PolicyEpoch: 7, ExpiresAt: time.Now().Unix() + 180,
	}
	svc, err := proposal.Enroll(e, proposal.NewPostgres(gw))
	if err != nil {
		t.Fatal(err)
	}
	note, _ := json.Marshal(proposal.Note{Ticket: "T-42", Visibility: "internal", Body: "Reviewed"})
	st, err := svc.Call(ctx, "propose_note", note)
	if err != nil || st.State != "PENDING" {
		t.Fatalf("propose %s: %+v %v", ws, st, err)
	}
	return st.Operation
}

func doHTTP(t *testing.T, client *http.Client, baseURL, origin, method, path, body string, c *http.Cookie, csrf, ifMatch string) (int, http.Header, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, baseURL+path, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c != nil {
		req.AddCookie(c)
	}
	if csrf != "" {
		req.Header.Set(csrfHeaderName, csrf)
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, res.Header, data
}

func TestOperatorAPI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	gw := login(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD")
	revA := login(t, ctx, "review_a", "ww_journal", "WW_TEST_REVIEW")
	revB := login(t, ctx, "review_b", "ww_journal", "WW_TEST_REVIEW_B")
	revC := login(t, ctx, "review_c", "ww_journal", "WW_TEST_FOREIGN_REVIEW")

	storeA, err := NewPostgresReviewer(revA)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := NewPostgresReviewer(revB)
	if err != nil {
		t.Fatal(err)
	}
	storeC, err := NewPostgresReviewer(revC)
	if err != nil {
		t.Fatal(err)
	}

	demoOp := makePending(t, ctx, gw, "demo", "ww13-demo")
	foreignOp := makePending(t, ctx, gw, "foreign", "ww13-foreign")

	var logMu sync.Mutex
	var logs []AuditEntry
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host := ln.Addr().String()
	origin := "http://" + host
	srv, err := NewServer(Config{
		AllowedHosts:       []string{host},
		AllowedOrigin:      origin,
		SecureCookies:      false,
		SessionTTL:         2 * time.Minute,
		StreamPollInterval: 25 * time.Millisecond,
		HeartbeatInterval:  5 * time.Second,
		Logger: func(e AuditEntry) {
			logMu.Lock()
			logs = append(logs, e)
			logMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.Listener = ln
	ts.Start()
	defer ts.Close()
	client := ts.Client()

	openSession := func(opID, ws string, st ReviewerStore) (*http.Cookie, string, string) {
		t.Helper()
		tok, err := srv.IssueEnrollment(Principal{OperatorID: opID, Workspace: ws, Store: st}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		code, hdr, raw := doHTTP(t, client, ts.URL, origin, http.MethodPost, "/api/v1/session", `{"token":"`+tok+`"}`, nil, "", "")
		if code != http.StatusCreated {
			t.Fatalf("session %s: %d %s", opID, code, raw)
		}
		var resp SessionResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatal(err)
		}
		tmp := &http.Response{Header: hdr}
		ck := tmp.Cookies()[0]
		if !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("weak cookie attributes: %+v", ck)
		}
		return ck, resp.CSRFToken, tok
	}

	cookieA, csrfA, tokA := openSession("review_a", "demo", storeA)
	cookieB, csrfB, tokB := openSession("review_b", "demo", storeB)
	cookieC, csrfC, tokC := openSession("review_c", "foreign", storeC)

	// Cross-workspace snapshot and card isolation.
	code, _, raw := doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/runs/ww13-demo/snapshot", "", cookieC, "", "")
	if code != http.StatusOK || !strings.Contains(string(raw), `"items":[]`) || strings.Contains(string(raw), demoOp) {
		t.Fatalf("foreign snapshot leaked demo: %d %s", code, raw)
	}
	var bodies []string
	for _, h := range []string{demoOp, "99999999-9999-4999-8999-999999999999"} {
		code, _, raw = doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/operations/"+h, "", cookieC, "", "")
		if code != http.StatusNotFound {
			t.Fatalf("foreign card %s status=%d", h, code)
		}
		bodies = append(bodies, string(raw))
	}
	if bodies[0] != bodies[1] {
		t.Fatalf("foreign vs nonexistent 404 differed: %q", bodies)
	}
	code, _, raw = doHTTP(t, client, ts.URL, origin, http.MethodPost, "/api/v1/operations/"+demoOp+"/decision", `{"action":"approve"}`, cookieC, csrfC, `"1"`)
	if code != http.StatusNotFound {
		t.Fatalf("foreign decision allowed: %d %s", code, raw)
	}

	// Authorized snapshot omits raw note body; private detail includes it.
	code, _, raw = doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/runs/ww13-demo/snapshot", "", cookieA, "", "")
	if code != http.StatusOK || strings.Contains(string(raw), "Reviewed") || strings.Contains(string(raw), foreignOp) {
		t.Fatalf("demo snapshot unexpected: %d %s", code, raw)
	}
	var snap RunSnapshotResponse
	if err := json.Unmarshal(raw, &snap); err != nil || !snap.Complete || snap.TotalCount != 1 || snap.Watermark != 2 || len(snap.Items) != 1 || snap.Items[0].Operation != demoOp {
		t.Fatalf("snapshot mismatch: %+v %v", snap, err)
	}

	// Real PostgreSQL 64 / 65 snapshot boundary (prepared by db/fence-checks.sh).
	if run64 := os.Getenv("WW_RUN_64"); run64 != "" {
		code, _, raw = doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/runs/"+run64+"/snapshot", "", cookieA, "", "")
		var s64 RunSnapshotResponse
		if code != http.StatusOK || json.Unmarshal(raw, &s64) != nil || !s64.Complete || s64.TotalCount != 64 || len(s64.Items) != 64 || s64.Watermark != 128 {
			t.Fatalf("run64 mismatch: code=%d body=%s", code, raw)
		}
	}
	if run65 := os.Getenv("WW_RUN_65"); run65 != "" {
		code, _, raw = doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/runs/"+run65+"/snapshot", "", cookieA, "", "")
		if code != http.StatusConflict || !strings.Contains(string(raw), `"snapshot_truncated"`) ||
			!strings.Contains(string(raw), `"totalCount":65`) || strings.Contains(string(raw), `"watermark"`) {
			t.Fatalf("run65 mismatch: code=%d body=%s", code, raw)
		}
	}

	code, hdr, raw := doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/operations/"+demoOp, "", cookieA, "", "")
	if code != http.StatusOK || hdr.Get("ETag") != `"1"` || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("detail unexpected: %d %v", code, hdr)
	}
	var card OperationDetailResponse
	if err := json.Unmarshal(raw, &card); err != nil || card.Body != "Reviewed" || card.BodyBytes != 8 {
		t.Fatalf("card mismatch: %+v %v", card, err)
	}

	// Two distinct database logins compete over real TCP HTTP; strictly one wins.
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for _, pair := range []struct {
		c      *http.Cookie
		csrf   string
		action string
	}{{cookieA, csrfA, "approve"}, {cookieB, csrfB, "reject"}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, _, _ := doHTTP(t, client, ts.URL, origin, http.MethodPost, "/api/v1/operations/"+demoOp+"/decision", `{"action":"`+pair.action+`"}`, pair.c, pair.csrf, `"1"`)
			codes <- st
		}()
	}
	wg.Wait()
	close(codes)
	c200, c412 := 0, 0
	for c := range codes {
		if c == http.StatusOK {
			c200++
		} else if c == http.StatusPreconditionFailed {
			c412++
		}
	}
	if c200 != 1 || c412 != 1 {
		t.Fatalf("competing HTTP decisions: 200=%d 412=%d", c200, c412)
	}

	// Replay stale decision and non-required acknowledgement both return 412.
	code, _, _ = doHTTP(t, client, ts.URL, origin, http.MethodPost, "/api/v1/operations/"+demoOp+"/decision", `{"action":"approve"}`, cookieA, csrfA, `"1"`)
	if code != http.StatusPreconditionFailed {
		t.Fatalf("stale replay status=%d", code)
	}
	code, _, _ = doHTTP(t, client, ts.URL, origin, http.MethodPost, "/api/v1/operations/"+demoOp+"/acknowledgement", `{}`, cookieA, csrfA, `"2"`)
	if code != http.StatusPreconditionFailed {
		t.Fatalf("non-required ack status=%d", code)
	}

	// Real PostgreSQL required -> acknowledged round-trip + stale 412 + replay parity.
	if ackOp := os.Getenv("WW_ACK_HANDLE"); ackOp != "" {
		code, hdr, raw = doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/operations/"+ackOp, "", cookieA, "", "")
		var ackCard OperationDetailResponse
		if code != http.StatusOK || hdr.Get("ETag") != `"4"` || json.Unmarshal(raw, &ackCard) != nil ||
			ackCard.State != "UNKNOWN" || ackCard.Disposition != "required" || ackCard.Version != 4 {
			t.Fatalf("ack card unexpected: code=%d etag=%s body=%s", code, hdr.Get("ETag"), raw)
		}
		code, hdr, raw = doHTTP(t, client, ts.URL, origin, http.MethodPost, "/api/v1/operations/"+ackOp+"/acknowledgement", `{}`, cookieA, csrfA, `"4"`)
		var ackResp AcknowledgementResponse
		if code != http.StatusOK || hdr.Get("ETag") != `"5"` || json.Unmarshal(raw, &ackResp) != nil ||
			ackResp.State != "UNKNOWN" || ackResp.Disposition != "acknowledged" || ackResp.Version != 5 {
			t.Fatalf("ack response unexpected: code=%d etag=%s body=%s", code, hdr.Get("ETag"), raw)
		}
		code, _, _ = doHTTP(t, client, ts.URL, origin, http.MethodPost, "/api/v1/operations/"+ackOp+"/acknowledgement", `{}`, cookieA, csrfA, `"4"`)
		if code != http.StatusPreconditionFailed {
			t.Fatalf("stale ack status=%d", code)
		}
		h, err := proposal.ReadHistory(ctx, gw, "demo", "ww14-ack")
		if err != nil {
			t.Fatal(err)
		}
		ops, err := proposal.Replay(h)
		if err != nil || len(ops) != 1 || ops[0].State != "UNKNOWN" || ops[0].Disposition != "acknowledged" || ops[0].Version != 5 || !ops[0].Claimed {
			t.Fatalf("ack replay mismatch: %+v %v", ops, err)
		}
		dbCard, err := proposal.Review(ctx, revA, ackOp)
		if err != nil || dbCard.State != ops[0].State || dbCard.Disposition != ops[0].Disposition || dbCard.Version != ops[0].Version {
			t.Fatalf("ack DB vs replay mismatch: %+v vs %+v (%v)", dbCard, ops, err)
		}
	}

	// WW-15 real TCP SSE backfill from Last-Event-ID=<stream>:2 matches fresh snapshot watermark 3.
	code, _, raw = doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/runs/ww13-demo/snapshot", "", cookieA, "", "")
	var afterSnap RunSnapshotResponse
	if code != http.StatusOK || json.Unmarshal(raw, &afterSnap) != nil || afterSnap.Stream == "" || afterSnap.Watermark != 3 {
		t.Fatalf("post-decision snapshot mismatch: code=%d body=%s", code, raw)
	}
	sseCtx, cancelSSE := context.WithTimeout(ctx, 5*time.Second)
	defer cancelSSE()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/runs/ww13-demo/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set("Origin", origin)
	sseReq.Header.Set("Last-Event-ID", afterSnap.Stream+":2")
	sseReq.AddCookie(cookieA)
	sseRes, err := client.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	if sseRes.StatusCode != http.StatusOK || !strings.HasPrefix(sseRes.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE backfill status=%d hdr=%v", sseRes.StatusCode, sseRes.Header)
	}
	var batchID, batchEvent, batchData string
	sc := bufio.NewScanner(sseRes.Body)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if batchEvent != "" {
				break
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "id: "):
			batchID = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			batchEvent = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			batchData = strings.TrimPrefix(line, "data: ")
		}
	}
	cancelSSE()
	_ = sseRes.Body.Close()
	if batchEvent != "batch" || batchID != afterSnap.Stream+":3" || strings.Contains(batchData, "Reviewed") {
		t.Fatalf("unexpected SSE backfill id=%q event=%q data=%q", batchID, batchEvent, batchData)
	}
	var batch SSEBatchPayload
	if err := json.Unmarshal([]byte(batchData), &batch); err != nil || batch.FromSeq != 3 || batch.ToSeq != 3 ||
		len(batch.Events) != 1 || batch.Events[0].Operation != demoOp ||
		(batch.Events[0].Kind != "review.approved" && batch.Events[0].Kind != "review.denied") {
		t.Fatalf("SSE batch payload mismatch: %+v %v", batch, err)
	}

	// Foreign reviewer cannot backfill demo stream.
	forCtx, cancelFor := context.WithTimeout(ctx, 5*time.Second)
	defer cancelFor()
	forReq, _ := http.NewRequestWithContext(forCtx, http.MethodGet, ts.URL+"/api/v1/runs/ww13-demo/events", nil)
	forReq.Header.Set("Origin", origin)
	forReq.Header.Set("Last-Event-ID", afterSnap.Stream+":2")
	forReq.AddCookie(cookieC)
	forRes, err := client.Do(forReq)
	if err != nil {
		t.Fatal(err)
	}
	forRaw, _ := io.ReadAll(forRes.Body)
	_ = forRes.Body.Close()
	if !strings.Contains(string(forRaw), "stream_changed") || strings.Contains(string(forRaw), demoOp) || strings.Contains(string(forRaw), "Reviewed") {
		t.Fatalf("foreign SSE leaked demo: %q", string(forRaw))
	}

	// Over-limit run emits snapshot_truncated reset without a watermark.
	if run65 := os.Getenv("WW_RUN_65"); run65 != "" {
		oCtx, cancelO := context.WithTimeout(ctx, 5*time.Second)
		defer cancelO()
		oReq, _ := http.NewRequestWithContext(oCtx, http.MethodGet, ts.URL+"/api/v1/runs/"+run65+"/events", nil)
		oReq.Header.Set("Origin", origin)
		oReq.AddCookie(cookieA)
		oRes, err := client.Do(oReq)
		if err != nil {
			t.Fatal(err)
		}
		oRaw, _ := io.ReadAll(oRes.Body)
		_ = oRes.Body.Close()
		if !strings.Contains(string(oRaw), `"snapshot_truncated"`) || !strings.Contains(string(oRaw), `"totalCount":65`) || strings.Contains(string(oRaw), `"watermark"`) {
			t.Fatalf("run65 SSE unexpected: %q", string(oRaw))
		}
	}

	// Active stream closes when session signs out.
	openCtx, cancelOpen := context.WithTimeout(ctx, 5*time.Second)
	defer cancelOpen()
	openReq, _ := http.NewRequestWithContext(openCtx, http.MethodGet, ts.URL+"/api/v1/runs/ww13-demo/events", nil)
	openReq.Header.Set("Origin", origin)
	openReq.Header.Set("Last-Event-ID", afterSnap.Stream+":3")
	openReq.AddCookie(cookieA)
	openRes, err := client.Do(openReq)
	if err != nil {
		t.Fatal(err)
	}
	openDone := make(chan struct{})
	go func() {
		defer close(openDone)
		_, _ = io.ReadAll(openRes.Body)
		_ = openRes.Body.Close()
	}()
	time.Sleep(50 * time.Millisecond)

	// Sign out revokes session and terminates the open stream.
	code, _, _ = doHTTP(t, client, ts.URL, origin, http.MethodDelete, "/api/v1/session", "", cookieA, csrfA, "")
	if code != http.StatusNoContent {
		t.Fatalf("logout status=%d", code)
	}
	select {
	case <-openDone:
	case <-time.After(2 * time.Second):
		t.Fatal("logout did not cancel open SSE stream")
	}
	code, _, _ = doHTTP(t, client, ts.URL, origin, http.MethodGet, "/api/v1/operations/"+demoOp, "", cookieA, "", "")
	if code != http.StatusUnauthorized {
		t.Fatalf("signed-out session accepted: %d", code)
	}

	// Redaction check on structured audit logs.
	rawLogs, _ := json.Marshal(logs)
	for _, secret := range []string{tokA, tokB, tokC, cookieA.Value, cookieB.Value, cookieC.Value, csrfA, csrfB, csrfC, "Reviewed"} {
		if bytes.Contains(rawLogs, []byte(secret)) {
			t.Fatalf("operator API audit log leaked secret")
		}
	}
	t.Log("WW-13/WW-14/WW-15 real TCP Go HTTP listener + PostgreSQL: 3 logins, 2 workspaces, 64/65 boundary, required->acknowledged, SSE backfill/reset/isolation/logout, replay, CSRF/ETag and redaction verified")
}

// TestOperatorAPILiveServe runs an ephemeral loopback HTTP API listener backed
// by real PostgreSQL so the host Node script can drive web/src/operator/api.ts.
func TestOperatorAPILiveServe(t *testing.T) {
	addr := os.Getenv("WW_LIVE_SERVE_ADDR")
	if addr == "" {
		t.Skip("started only by db/smoke.sh live TypeScript client check")
	}
	publicHost := os.Getenv("WW_LIVE_PUBLIC_HOST")
	readyFile := os.Getenv("WW_LIVE_READY_FILE")
	stopFile := os.Getenv("WW_LIVE_STOP_FILE")
	ackOp := os.Getenv("WW_TS_ACK_HANDLE")
	run64 := os.Getenv("WW_RUN_64")
	run65 := os.Getenv("WW_RUN_65")
	if publicHost == "" || readyFile == "" || stopFile == "" || ackOp == "" || run64 == "" || run65 == "" {
		t.Fatal("missing live serve configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	gw := login(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD")
	revA := login(t, ctx, "review_a", "ww_journal", "WW_TEST_REVIEW")
	revB := login(t, ctx, "review_b", "ww_journal", "WW_TEST_REVIEW_B")
	storeA, err := NewPostgresReviewer(revA)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := NewPostgresReviewer(revB)
	if err != nil {
		t.Fatal(err)
	}
	demoOp := makePending(t, ctx, gw, "demo", "ww14-ts-demo")
	srv, err := NewServer(Config{
		AllowedHosts:       []string{publicHost},
		AllowedOrigin:      "http://" + publicHost,
		SecureCookies:      false,
		SessionTTL:         2 * time.Minute,
		StreamPollInterval: 25 * time.Millisecond,
		HeartbeatInterval:  5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokA, err := srv.IssueEnrollment(Principal{OperatorID: "review_a", Workspace: "demo", Store: storeA}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	tokB, err := srv.IssueEnrollment(Principal{OperatorID: "review_b", Workspace: "demo", Store: storeB}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}
	serveErr := make(chan error, 1)
	go func() { serveErr <- httpSrv.Serve(ln) }()
	meta, _ := json.Marshal(map[string]string{
		"url": "http://" + publicHost, "tokA": tokA, "tokB": tokB,
		"demoOp": demoOp, "ackOp": ackOp, "run64": run64, "run65": run65, "tsDemoRun": "ww14-ts-demo",
	})
	tmpReady := readyFile + ".tmp"
	if err := os.WriteFile(tmpReady, meta, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpReady, readyFile); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(stopFile); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for live TypeScript client")
		case err := <-serveErr:
			t.Fatalf("HTTP server stopped early: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	shutCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	_ = httpSrv.Shutdown(shutCtx)
	h, err := proposal.ReadHistory(ctx, gw, "demo", "ww14-ts-ack")
	if err != nil {
		t.Fatal(err)
	}
	ops, err := proposal.Replay(h)
	if err != nil || len(ops) != 1 || ops[0].State != "UNKNOWN" || ops[0].Disposition != "acknowledged" || ops[0].Version != 5 {
		t.Fatalf("live TS ack replay mismatch: %+v %v", ops, err)
	}
}
