//go:build dbintegration

package operatorapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"writewitness.local/ww/internal/proposal"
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
	const host = "127.0.0.1:8443"
	const origin = "https://127.0.0.1:8443"
	srv, err := NewServer(Config{
		AllowedHosts:  []string{host},
		AllowedOrigin: origin,
		SecureCookies: true,
		SessionTTL:    2 * time.Minute,
		Logger: func(e AuditEntry) {
			logMu.Lock()
			logs = append(logs, e)
			logMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	apiReq := func(method, path, body string, c *http.Cookie, csrf, ifMatch string) *http.Request {
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, origin+path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r = httptest.NewRequest(method, origin+path, nil)
		}
		r.Host = host
		r.Header.Set("Origin", origin)
		if c != nil {
			r.AddCookie(c)
		}
		if csrf != "" {
			r.Header.Set(csrfHeaderName, csrf)
		}
		if ifMatch != "" {
			r.Header.Set("If-Match", ifMatch)
		}
		return r
	}
	openSession := func(opID, ws string, st ReviewerStore) (*http.Cookie, string, string) {
		t.Helper()
		tok, err := srv.IssueEnrollment(Principal{OperatorID: opID, Workspace: ws, Store: st}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, apiReq(http.MethodPost, "/api/v1/session", `{"token":"`+tok+`"}`, nil, "", ""))
		if rec.Code != http.StatusCreated {
			t.Fatalf("session %s: %d %s", opID, rec.Code, rec.Body.String())
		}
		var resp SessionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		ck := rec.Result().Cookies()[0]
		if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("weak cookie attributes: %+v", ck)
		}
		return ck, resp.CSRFToken, tok
	}

	cookieA, csrfA, tokA := openSession("review_a", "demo", storeA)
	cookieB, csrfB, tokB := openSession("review_b", "demo", storeB)
	cookieC, csrfC, tokC := openSession("review_c", "foreign", storeC)

	// Cross-workspace snapshot and card isolation.
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, apiReq(http.MethodGet, "/api/v1/runs/ww13-demo/snapshot", "", cookieC, "", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) || strings.Contains(rec.Body.String(), demoOp) {
		t.Fatalf("foreign snapshot leaked demo: %d %s", rec.Code, rec.Body.String())
	}
	var bodies []string
	for _, h := range []string{demoOp, "99999999-9999-4999-8999-999999999999"} {
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, apiReq(http.MethodGet, "/api/v1/operations/"+h, "", cookieC, "", ""))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("foreign card %s status=%d", h, rec.Code)
		}
		bodies = append(bodies, rec.Body.String())
	}
	if bodies[0] != bodies[1] {
		t.Fatalf("foreign vs nonexistent 404 differed: %q", bodies)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, apiReq(http.MethodPost, "/api/v1/operations/"+demoOp+"/decision", `{"action":"approve"}`, cookieC, csrfC, `"1"`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("foreign decision allowed: %d %s", rec.Code, rec.Body.String())
	}

	// Authorized snapshot omits raw note body; private detail includes it.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, apiReq(http.MethodGet, "/api/v1/runs/ww13-demo/snapshot", "", cookieA, "", ""))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "Reviewed") || strings.Contains(rec.Body.String(), foreignOp) {
		t.Fatalf("demo snapshot unexpected: %d %s", rec.Code, rec.Body.String())
	}
	var snap RunSnapshotResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || snap.Watermark != 2 || len(snap.Items) != 1 || snap.Items[0].Operation != demoOp {
		t.Fatalf("snapshot mismatch: %+v %v", snap, err)
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, apiReq(http.MethodGet, "/api/v1/operations/"+demoOp, "", cookieA, "", ""))
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"1"` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("detail unexpected: %d %v", rec.Code, rec.Header())
	}
	var card OperationDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil || card.Body != "Reviewed" || card.BodyBytes != 8 {
		t.Fatalf("card mismatch: %+v %v", card, err)
	}

	// Two distinct database logins compete via HTTP API; strictly one wins.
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
			r := httptest.NewRecorder()
			srv.Handler().ServeHTTP(r, apiReq(http.MethodPost, "/api/v1/operations/"+demoOp+"/decision", `{"action":"`+pair.action+`"}`, pair.c, pair.csrf, `"1"`))
			codes <- r.Code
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
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, apiReq(http.MethodPost, "/api/v1/operations/"+demoOp+"/decision", `{"action":"approve"}`, cookieA, csrfA, `"1"`))
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale replay status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, apiReq(http.MethodPost, "/api/v1/operations/"+demoOp+"/acknowledgement", `{}`, cookieA, csrfA, `"2"`))
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("non-required ack status=%d", rec.Code)
	}

	// Sign out revokes session.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, apiReq(http.MethodDelete, "/api/v1/session", "", cookieA, csrfA, ""))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, apiReq(http.MethodGet, "/api/v1/operations/"+demoOp, "", cookieA, "", ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed-out session accepted: %d", rec.Code)
	}

	// Redaction check on structured audit logs.
	rawLogs, _ := json.Marshal(logs)
	for _, secret := range []string{tokA, tokB, tokC, cookieA.Value, cookieB.Value, cookieC.Value, csrfA, csrfB, csrfC, "Reviewed"} {
		if bytes.Contains(rawLogs, []byte(secret)) {
			t.Fatalf("operator API audit log leaked secret")
		}
	}
	t.Log("WW-13 real PostgreSQL operator API: 3 logins, 2 workspaces, competing decisions, CSRF/ETag, logout and redaction verified")
}
