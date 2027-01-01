package operatorapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
)

const (
	testHost   = "127.0.0.1:8080"
	testOrigin = "http://127.0.0.1:8080"
	demoHandle = "11111111-1111-4111-8111-111111111111"
	forHandle  = "22222222-2222-4222-8222-222222222222"
	ackHandle  = "33333333-3333-4333-8333-333333333333"
	bodySecret = "SECRET-NOTE-SENTINEL "
)

type fakeDB struct {
	mu      sync.Mutex
	cards   map[string]proposal.ReviewCard
	revoked map[string]bool
	failAck error
	dropDec bool
}

func newFakeDB(now time.Time) *fakeDB {
	return &fakeDB{
		revoked: make(map[string]bool),
		cards: map[string]proposal.ReviewCard{
			demoHandle: {
				Version: 1, State: "PENDING", Epoch: 7,
				Enrollment: proposal.Enrollment{Workspace: "demo", Run: "ww13", Task: "t1", Slot: "s1", PolicyEpoch: 7, TargetVersion: 7},
				Note:       proposal.Note{Ticket: "T-42", Visibility: "internal", Body: bodySecret},
				Expires:    now.Add(5 * time.Minute), Session: now.Add(4 * time.Minute),
			},
			forHandle: {
				Version: 1, State: "PENDING", Epoch: 7,
				Enrollment: proposal.Enrollment{Workspace: "foreign", Run: "ww13", Task: "t2", Slot: "s1", PolicyEpoch: 7, TargetVersion: 7},
				Note:       proposal.Note{Ticket: "T-42", Visibility: "internal", Body: "FOREIGN-BODY"},
				Expires:    now.Add(5 * time.Minute), Session: now.Add(4 * time.Minute),
			},
			ackHandle: {
				Version: 5, State: "UNKNOWN", Disposition: "required", Epoch: 7,
				Enrollment: proposal.Enrollment{Workspace: "demo", Run: "ww13", Task: "t3", Slot: "s1", PolicyEpoch: 7, TargetVersion: 7},
				Note:       proposal.Note{Ticket: "T-42", Visibility: "internal", Body: "ACK-BODY"},
				Expires:    now.Add(5 * time.Minute), Session: now.Add(4 * time.Minute),
			},
		},
	}
}

type fakeReviewer struct {
	db       *fakeDB
	login    string
	expiry   time.Time
	eventsFn func(ctx context.Context, ws, run string, afterSeq int64, limit int) (proposal.ReviewEventBatch, error)
}

func (f *fakeReviewer) Active(_ context.Context, ws string) (time.Time, error) {
	f.db.mu.Lock()
	defer f.db.mu.Unlock()
	if f.db.revoked[f.login] || f.login == "rev-foreign" && ws != "foreign" || f.login != "rev-foreign" && ws != "demo" {
		return time.Time{}, ErrUnavailable
	}
	return f.expiry, nil
}

func (f *fakeReviewer) Snapshot(_ context.Context, ws, run string, _ int) (proposal.RunSnapshot, error) {
	f.db.mu.Lock()
	defer f.db.mu.Unlock()
	if f.db.revoked[f.login] {
		return proposal.RunSnapshot{}, ErrUnavailable
	}
	items := []proposal.SnapshotItem{}
	for h, c := range f.db.cards {
		if c.Enrollment.Workspace == ws && c.Enrollment.Run == run {
			items = append(items, proposal.SnapshotItem{
				Operation: h, Version: c.Version, State: c.State, Disposition: c.Disposition,
				Task: c.Enrollment.Task, Slot: c.Enrollment.Slot, ExpiresAt: c.Expires, ActivePolicy: c.Epoch,
			})
		}
	}
	return proposal.RunSnapshot{
		Stream: "44444444-4444-4444-8444-444444444444", Watermark: 6,
		TotalCount: int64(len(items)), Limit: maxSnapshotItems, Complete: true,
		SessionExpires: f.expiry, Items: items,
	}, nil
}

func (f *fakeReviewer) Review(_ context.Context, ws, handle string) (proposal.ReviewCard, error) {
	f.db.mu.Lock()
	defer f.db.mu.Unlock()
	if f.db.revoked[f.login] {
		return proposal.ReviewCard{}, ErrUnavailable
	}
	c, ok := f.db.cards[handle]
	if !ok || c.Enrollment.Workspace != ws {
		return proposal.ReviewCard{}, ErrUnavailable
	}
	return c, nil
}

func (f *fakeReviewer) Decide(_ context.Context, ws, handle string, version int, choice string) (string, error) {
	f.db.mu.Lock()
	defer f.db.mu.Unlock()
	if f.db.revoked[f.login] {
		return "UNAVAILABLE", nil
	}
	c, ok := f.db.cards[handle]
	if !ok || c.Enrollment.Workspace != ws {
		return "UNAVAILABLE", nil
	}
	if version != 1 || c.Version != 1 || c.State != "PENDING" {
		return "STALE", nil
	}
	c.Version = 2
	if choice == "approve" {
		c.State = "APPROVED"
	} else {
		c.State = "DENIED"
	}
	f.db.cards[handle] = c
	if f.db.dropDec {
		f.db.dropDec = false
		return "", ErrStore
	}
	return c.State, nil
}

func (f *fakeReviewer) Acknowledge(_ context.Context, ws, handle string, version int) (string, error) {
	f.db.mu.Lock()
	defer f.db.mu.Unlock()
	if f.db.failAck != nil {
		return "", f.db.failAck
	}
	if f.db.revoked[f.login] {
		return "UNAVAILABLE", nil
	}
	c, ok := f.db.cards[handle]
	if !ok || c.Enrollment.Workspace != ws {
		return "UNAVAILABLE", nil
	}
	if c.Disposition != "required" || c.Version != version {
		return "STALE", nil
	}
	c.Disposition = "acknowledged"
	c.Version++
	f.db.cards[handle] = c
	return "ACKNOWLEDGED", nil
}

func (f *fakeReviewer) Events(ctx context.Context, ws, run string, afterSeq int64, limit int) (proposal.ReviewEventBatch, error) {
	if f.eventsFn != nil {
		return f.eventsFn(ctx, ws, run, afterSeq, limit)
	}
	f.db.mu.Lock()
	defer f.db.mu.Unlock()
	if f.db.revoked[f.login] {
		return proposal.ReviewEventBatch{}, ErrUnavailable
	}
	return proposal.ReviewEventBatch{
		Stream:         "44444444-4444-4444-8444-444444444444",
		LastSeq:        6,
		TotalProposals: 1,
		Events:         []proposal.ReviewEvent{},
	}, nil
}

func newReq(method, path, body string) *http.Request {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, testOrigin+path, r)
	req.Host = testHost
	req.Header.Set("Origin", testOrigin)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func enroll(t *testing.T, srv *Server, p Principal) (*http.Cookie, string, string) {
	t.Helper()
	tok, err := srv.IssueEnrollment(p, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, newReq(http.MethodPost, "/api/v1/session", `{"token":"`+tok+`"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("enroll status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp SessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected cookie: %+v", cookies)
	}
	if strings.Contains(rec.Body.String(), tok) || strings.Contains(rec.Body.String(), cookies[0].Value) {
		t.Fatal("session response leaked token or cookie")
	}
	return cookies[0], resp.CSRFToken, tok
}

func TestEnrollmentHostOriginAndCSRF(t *testing.T) {
	now := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	db := newFakeDB(now)
	var logMu sync.Mutex
	var logs []AuditEntry
	srv, err := NewServer(Config{
		AllowedHosts:  []string{testHost},
		AllowedOrigin: testOrigin,
		SecureCookies: true,
		SessionTTL:    2 * time.Minute,
		Now:           clock,
		Logger: func(e AuditEntry) {
			logMu.Lock()
			logs = append(logs, e)
			logMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	alice := Principal{OperatorID: "alice", Workspace: "demo", Store: &fakeReviewer{db: db, login: "rev-a", expiry: now.Add(5 * time.Minute)}}
	tok, err := srv.IssueEnrollment(alice, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// Concurrent redemption: exactly one wins.
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	var winner *http.Cookie
	var csrf string
	var winMu sync.Mutex
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, newReq(http.MethodPost, "/api/v1/session", `{"token":"`+tok+`"}`))
			codes <- rec.Code
			if rec.Code == http.StatusCreated {
				var sr SessionResponse
				_ = json.Unmarshal(rec.Body.Bytes(), &sr)
				winMu.Lock()
				winner = rec.Result().Cookies()[0]
				csrf = sr.CSRFToken
				winMu.Unlock()
			}
		}()
	}
	wg.Wait()
	close(codes)
	c201, c401 := 0, 0
	for c := range codes {
		if c == http.StatusCreated {
			c201++
		} else if c == http.StatusUnauthorized {
			c401++
		}
	}
	if c201 != 1 || c401 != 1 || !winner.Secure {
		t.Fatalf("enrollment race 201=%d 401=%d secure=%v", c201, c401, winner != nil && winner.Secure)
	}

	// Token in URL query string, invalid Host, missing/foreign Origin, cross-site fetch, wrong Content-Type, duplicate/oversized JSON.
	badChecks := []struct {
		name string
		req  *http.Request
		want int
	}{
		{"query-token", newReq(http.MethodPost, "/api/v1/session?token="+tok, `{"token":"`+tok+`"}`), http.StatusBadRequest},
		{"bad-host", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/runs/ww13/snapshot", ""); r.Host = "evil.example"; r.AddCookie(winner); return r }(), http.StatusBadRequest},
		{"missing-origin-post", func() *http.Request { r := newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"approve"}`); r.Header.Del("Origin"); r.AddCookie(winner); return r }(), http.StatusForbidden},
		{"foreign-origin-get", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/operations/"+demoHandle, ""); r.Header.Set("Origin", "https://evil.example"); r.AddCookie(winner); return r }(), http.StatusForbidden},
		{"cross-site-fetch", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/operations/"+demoHandle, ""); r.Header.Set("Sec-Fetch-Site", "cross-site"); r.AddCookie(winner); return r }(), http.StatusForbidden},
		{"missing-cookie", newReq(http.MethodGet, "/api/v1/operations/"+demoHandle, ""), http.StatusUnauthorized},
		{"missing-csrf", func() *http.Request { r := newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"approve"}`); r.Header.Set("If-Match", `"1"`); r.AddCookie(winner); return r }(), http.StatusForbidden},
		{"wrong-csrf", func() *http.Request { r := newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"approve"}`); r.Header.Set("If-Match", `"1"`); r.Header.Set(csrfHeaderName, "wrong"); r.AddCookie(winner); return r }(), http.StatusForbidden},
		{"missing-if-match", func() *http.Request { r := newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"approve"}`); r.Header.Set(csrfHeaderName, csrf); r.AddCookie(winner); return r }(), http.StatusPreconditionRequired},
		{"bad-if-match", func() *http.Request { r := newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"approve"}`); r.Header.Set(csrfHeaderName, csrf); r.Header.Set("If-Match", `W/"1"`); r.AddCookie(winner); return r }(), http.StatusBadRequest},
		{"wrong-content-type", func() *http.Request { r := newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"approve"}`); r.Header.Set(csrfHeaderName, csrf); r.Header.Set("If-Match", `"1"`); r.Header.Set("Content-Type", "text/plain"); r.AddCookie(winner); return r }(), http.StatusUnsupportedMediaType},
		{"dup-json-key", func() *http.Request { r := newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"reject","action":"approve"}`); r.Header.Set(csrfHeaderName, csrf); r.Header.Set("If-Match", `"1"`); r.AddCookie(winner); return r }(), http.StatusBadRequest},
		{"oversized-body", func() *http.Request { r := newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"`+strings.Repeat("a", MaxRequestBytes)+`"}`); r.Header.Set(csrfHeaderName, csrf); r.Header.Set("If-Match", `"1"`); r.AddCookie(winner); return r }(), http.StatusRequestEntityTooLarge},
		{"client-workspace-query", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/runs/ww13/snapshot?workspace=foreign", ""); r.AddCookie(winner); return r }(), http.StatusBadRequest},
		{"events-bad-cursor", func() *http.Request { r := newReq(http.MethodGet, "/api/v1/runs/ww13/events", ""); r.Header.Set("Last-Event-ID", "bad"); r.AddCookie(winner); return r }(), http.StatusBadRequest},
	}
	for _, tc := range badChecks {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, tc.req)
		if rec.Code != tc.want {
			t.Fatalf("%s: got %d (%s), want %d", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}

	// Verify audit logs omit tokens, cookies, CSRF tokens and raw note bodies.
	logJSON, _ := json.Marshal(logs)
	for _, secret := range []string{tok, winner.Value, csrf, bodySecret, "FOREIGN-BODY"} {
		if bytes.Contains(logJSON, []byte(secret)) {
			t.Fatalf("audit log leaked secret %q", secret)
		}
	}

	// Expired enrollment token rejected.
	expTok, _ := srv.IssueEnrollment(alice, time.Second)
	now = now.Add(2 * time.Second)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, newReq(http.MethodPost, "/api/v1/session", `{"token":"`+expTok+`"}`))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired enrollment accepted: %d", rec.Code)
	}

	// Expired session rejected.
	now = now.Add(5 * time.Minute)
	rec = httptest.NewRecorder()
	r := newReq(http.MethodGet, "/api/v1/operations/"+demoHandle, "")
	r.AddCookie(winner)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired session accepted: %d", rec.Code)
	}
}

func TestForeignWorkspaceDoubleSubmitLostReplyAckAndRevocation(t *testing.T) {
	now := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	db := newFakeDB(now)
	srv, err := NewServer(Config{
		AllowedHosts:  []string{testHost},
		AllowedOrigin: testOrigin,
		SessionTTL:    5 * time.Minute,
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	alice := Principal{OperatorID: "alice", Workspace: "demo", Store: &fakeReviewer{db: db, login: "rev-a", expiry: now.Add(5 * time.Minute)}}
	bob := Principal{OperatorID: "bob", Workspace: "demo", Store: &fakeReviewer{db: db, login: "rev-b", expiry: now.Add(5 * time.Minute)}}
	cookieA, csrfA, _ := enroll(t, srv, alice)
	cookieB, csrfB, _ := enroll(t, srv, bob)

	// Foreign, nonexistent and malformed handles return byte-identical 404s.
	var bodies []string
	for _, h := range []string{forHandle, "99999999-9999-4999-8999-999999999999", "not-a-uuid"} {
		rec := httptest.NewRecorder()
		r := newReq(http.MethodGet, "/api/v1/operations/"+h, "")
		r.AddCookie(cookieA)
		srv.Handler().ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("handle %s status=%d", h, rec.Code)
		}
		bodies = append(bodies, rec.Body.String())
	}
	if bodies[0] != bodies[1] || bodies[1] != bodies[2] {
		t.Fatalf("404 bodies diverged: %q", bodies)
	}
	// Stale ETag on foreign handle still returns 404 (no existence leak).
	rec := httptest.NewRecorder()
	r := newReq(http.MethodPost, "/api/v1/operations/"+forHandle+"/decision", `{"action":"approve"}`)
	r.AddCookie(cookieA)
	r.Header.Set(csrfHeaderName, csrfA)
	r.Header.Set("If-Match", `"9"`)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusNotFound || rec.Body.String() != bodies[0] {
		t.Fatalf("foreign decision leaked existence: %d %s", rec.Code, rec.Body.String())
	}

	// Snapshot omits raw note body and foreign operations.
	rec = httptest.NewRecorder()
	r = newReq(http.MethodGet, "/api/v1/runs/ww13/snapshot", "")
	r.AddCookie(cookieA)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), bodySecret) || strings.Contains(rec.Body.String(), forHandle) {
		t.Fatalf("snapshot leaked body or foreign op: %d %s", rec.Code, rec.Body.String())
	}

	// Detail card exposes exact quoted body and no-store header.
	rec = httptest.NewRecorder()
	r = newReq(http.MethodGet, "/api/v1/operations/"+demoHandle, "")
	r.AddCookie(cookieA)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("ETag") != `"1"` {
		t.Fatalf("detail headers unexpected: %d %v", rec.Code, rec.Header())
	}
	var detail OperationDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || detail.Body != bodySecret || detail.BodyBytes != len(bodySecret) {
		t.Fatalf("detail mismatch: %+v %v", detail, err)
	}

	// Simulated lost reply after DB commit: caller sees 503, GET confirms APPROVED v2, retry yields 412.
	db.dropDec = true
	rec = httptest.NewRecorder()
	r = newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"approve"}`)
	r.AddCookie(cookieA)
	r.Header.Set(csrfHeaderName, csrfA)
	r.Header.Set("If-Match", `"1"`)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on dropped reply, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	r = newReq(http.MethodGet, "/api/v1/operations/"+demoHandle, "")
	r.AddCookie(cookieA)
	srv.Handler().ServeHTTP(rec, r)
	var after OperationDetailResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &after)
	if after.Version != 2 || after.State != "APPROVED" {
		t.Fatalf("expected persisted APPROVED v2, got %+v", after)
	}
	rec = httptest.NewRecorder()
	r = newReq(http.MethodPost, "/api/v1/operations/"+demoHandle+"/decision", `{"action":"reject"}`)
	r.AddCookie(cookieB)
	r.Header.Set(csrfHeaderName, csrfB)
	r.Header.Set("If-Match", `"1"`)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale replay status=%d", rec.Code)
	}

	// Cross-operator CSRF token rejected.
	rec = httptest.NewRecorder()
	r = newReq(http.MethodPost, "/api/v1/operations/"+ackHandle+"/acknowledgement", `{}`)
	r.AddCookie(cookieA)
	r.Header.Set(csrfHeaderName, csrfB)
	r.Header.Set("If-Match", `"5"`)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign CSRF accepted: %d", rec.Code)
	}

	// Acknowledgement updates disposition once while keeping UNKNOWN.
	rec = httptest.NewRecorder()
	r = newReq(http.MethodPost, "/api/v1/operations/"+ackHandle+"/acknowledgement", `{}`)
	r.AddCookie(cookieA)
	r.Header.Set(csrfHeaderName, csrfA)
	r.Header.Set("If-Match", `"5"`)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"6"` || !strings.Contains(rec.Body.String(), `"disposition":"acknowledged"`) {
		t.Fatalf("ack failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	r = newReq(http.MethodPost, "/api/v1/operations/"+ackHandle+"/acknowledgement", `{}`)
	r.AddCookie(cookieA)
	r.Header.Set(csrfHeaderName, csrfA)
	r.Header.Set("If-Match", `"5"`)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("repeat ack status=%d", rec.Code)
	}

	// Concurrent double submit on a fresh pending op yields strictly 1x200 and 1x412.
	const raceHandle = "55555555-5555-4555-8555-555555555555"
	db.mu.Lock()
	db.cards[raceHandle] = proposal.ReviewCard{
		Version: 1, State: "PENDING", Epoch: 7,
		Enrollment: proposal.Enrollment{Workspace: "demo", Run: "ww13", Task: "t4", Slot: "s1", PolicyEpoch: 7, TargetVersion: 7},
		Note:       proposal.Note{Ticket: "T-42", Visibility: "internal", Body: "Reviewed"},
		Expires:    now.Add(5 * time.Minute), Session: now.Add(4 * time.Minute),
	}
	db.mu.Unlock()
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for _, pair := range []struct {
		c      *http.Cookie
		csrf   string
		action string
	}{{cookieA, csrfA, "approve"}, {cookieB, csrfB, "reject"}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			r := newReq(http.MethodPost, "/api/v1/operations/"+raceHandle+"/decision", `{"action":"`+pair.action+`"}`)
			r.AddCookie(pair.c)
			r.Header.Set(csrfHeaderName, pair.csrf)
			r.Header.Set("If-Match", `"1"`)
			srv.Handler().ServeHTTP(rec, r)
			results <- rec.Code
		}()
	}
	wg.Wait()
	close(results)
	c200, c412 := 0, 0
	for c := range results {
		if c == http.StatusOK {
			c200++
		} else if c == http.StatusPreconditionFailed {
			c412++
		}
	}
	if c200 != 1 || c412 != 1 {
		t.Fatalf("double submit race 200=%d 412=%d", c200, c412)
	}

	// DB-side revocation kills active session on next request.
	db.mu.Lock()
	db.revoked["rev-b"] = true
	db.mu.Unlock()
	rec = httptest.NewRecorder()
	r = newReq(http.MethodGet, "/api/v1/operations/"+demoHandle, "")
	r.AddCookie(cookieB)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked DB reviewer accepted: %d", rec.Code)
	}

	// Sign out clears cookie and invalidates session.
	rec = httptest.NewRecorder()
	r = newReq(http.MethodDelete, "/api/v1/session", "")
	r.AddCookie(cookieA)
	r.Header.Set(csrfHeaderName, csrfA)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	r = newReq(http.MethodGet, "/api/v1/operations/"+demoHandle, "")
	r.AddCookie(cookieA)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("logged-out session accepted: %d", rec.Code)
	}
}

type boundaryStore struct {
	fakeReviewer
	count int64
}

func (b *boundaryStore) Snapshot(_ context.Context, _, _ string, limit int) (proposal.RunSnapshot, error) {
	if b.count > int64(limit) {
		return proposal.RunSnapshot{TotalCount: b.count, Limit: limit, Complete: false, Truncated: true, SessionExpires: b.expiry, Items: []proposal.SnapshotItem{}}, nil
	}
	items := make([]proposal.SnapshotItem, 0, b.count)
	for range b.count {
		items = append(items, proposal.SnapshotItem{Operation: demoHandle, Version: 1, State: "PENDING", Task: "t", Slot: "s", ExpiresAt: b.expiry, ActivePolicy: 7})
	}
	return proposal.RunSnapshot{
		Stream: "44444444-4444-4444-8444-444444444444", Watermark: b.count * 2,
		TotalCount: b.count, Limit: limit, Complete: true, SessionExpires: b.expiry, Items: items,
	}, nil
}

func TestSnapshotBoundary64And65(t *testing.T) {
	now := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
	db := newFakeDB(now)
	st := &boundaryStore{fakeReviewer: fakeReviewer{db: db, login: "rev-a", expiry: now.Add(5 * time.Minute)}}
	srv, err := NewServer(Config{AllowedHosts: []string{testHost}, AllowedOrigin: testOrigin, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	ck, _, _ := enroll(t, srv, Principal{OperatorID: "alice", Workspace: "demo", Store: st})
	for _, n := range []int64{0, 64} {
		st.count = n
		rec := httptest.NewRecorder()
		r := newReq(http.MethodGet, "/api/v1/runs/ww14-bound/snapshot", "")
		r.AddCookie(ck)
		srv.Handler().ServeHTTP(rec, r)
		var resp RunSnapshotResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil ||
			!resp.Complete || resp.TotalCount != n || int64(len(resp.Items)) != n || resp.Limit != maxSnapshotItems || resp.Watermark != n*2 {
			t.Fatalf("count=%d unexpected: code=%d body=%s", n, rec.Code, rec.Body.String())
		}
	}
	st.count = 65
	rec := httptest.NewRecorder()
	r := newReq(http.MethodGet, "/api/v1/runs/ww14-bound/snapshot", "")
	r.AddCookie(ck)
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"snapshot_truncated"`) ||
		!strings.Contains(rec.Body.String(), `"totalCount":65`) || strings.Contains(rec.Body.String(), `"watermark"`) {
		t.Fatalf("count=65 unexpected: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
