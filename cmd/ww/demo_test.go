package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/operatorapi"
	"github.com/dehuixu2002/WriteWitness/internal/proposal"
)

// TestHelperDemoEnvProbe runs only when invoked as a child subprocess from
// TestDemoFixtureMinimalEnv and prints only booleans (never environment dumps).
func TestHelperDemoEnvProbe(t *testing.T) {
	if os.Getenv("WW_ENV_PROBE") != "1" {
		return
	}
	childFlag := os.Getenv("WW_DEMO_CHILD") == "1"
	sentinelLeaked := os.Getenv("WW_DEMO_SENTINEL") != ""
	if !childFlag || sentinelLeaked {
		t.Fatalf("childFlag=%v sentinelLeaked=%v", childFlag, sentinelLeaked)
	}
}

func TestDemoFixtureMinimalEnv(t *testing.T) {
	// Confirm serveDemoFixture rejects execution without WW_DEMO_CHILD=1.
	t.Setenv("WW_DEMO_CHILD", "")
	if err := serveDemoFixture(context.Background(), "exact"); err == nil || !strings.Contains(err.Error(), "internal role") {
		t.Fatalf("expected internal role rejection without WW_DEMO_CHILD=1, got %v", err)
	}

	// Harmless synthetic sentinel must NOT be inherited by buildDemoFixtureCmd.
	t.Setenv("WW_DEMO_SENTINEL", "synthetic-only-never-leak")
	t.Setenv("WW_DEMO_GW_PASS", "synthetic-not-a-real-secret")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_ = w.Close()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := buildDemoFixtureCmd(context.Background(), exe, "exact", r)
	// Verify explicit allowlist contains WW_DEMO_CHILD=1 and zero unrelated keys.
	hasChild := false
	for _, entry := range cmd.Env {
		if entry == "WW_DEMO_CHILD=1" {
			hasChild = true
		}
		if strings.HasPrefix(entry, "WW_DEMO_SENTINEL=") || strings.HasPrefix(entry, "WW_DEMO_GW_PASS=") {
			t.Fatalf("unexpected inherited env key in cmd.Env")
		}
	}
	if !hasChild || len(cmd.Env) != 2 {
		t.Fatalf("unexpected minimal cmd.Env shape: hasChild=%v len=%d", hasChild, len(cmd.Env))
	}

	// Execute real child subprocess with explicit env and verify booleans only.
	cmd2 := buildDemoFixtureCmd(context.Background(), exe, "exact", r)
	cmd2.Args = []string{exe, "-test.run=^TestHelperDemoEnvProbe$"}
	cmd2.Env = append(cmd2.Env, "WW_ENV_PROBE=1")
	cmd2.Stderr = nil
	out, err := cmd2.CombinedOutput()
	if err != nil {
		t.Fatalf("env probe subprocess failed: %v (output=%q)", err, string(out))
	}
}

func TestDemoInitClassificationAndUnknownCalls(t *testing.T) {
	allCases := map[string]bool{}
	for _, spec := range demoCases {
		allCases[spec.Run] = true
	}

	if m, p, miss := classifyDemoInitState(false, map[string]bool{}); m != "fresh" || len(p) != 0 || len(miss) != 6 {
		t.Fatalf("expected fresh, got mode=%s present=%v missing=%v", m, p, miss)
	}
	if m, p, miss := classifyDemoInitState(true, allCases); m != "resumed" || len(p) != 6 || len(miss) != 0 {
		t.Fatalf("expected resumed, got mode=%s present=%v missing=%v", m, p, miss)
	}

	partialCases := map[string]bool{demoCases[0].Run: true, demoCases[1].Run: true}
	if m, p, miss := classifyDemoInitState(false, partialCases); m != "partial" || len(p) != 2 || len(miss) != 4 {
		t.Fatalf("expected partial (cases without live), got mode=%s present=%v missing=%v", m, p, miss)
	}
	if m, p, miss := classifyDemoInitState(true, map[string]bool{}); m != "partial" || len(p) != 1 || len(miss) != 5 {
		t.Fatalf("expected partial (live without cases), got mode=%s present=%v missing=%v", m, p, miss)
	}

	// Claimed on resumed volume without manifest => unknown calls & unknown effects (never 0!).
	calls, src, cDisp, eff, eDisp, note := resolveLiveCounts(true, true, false, "", "op-1", 0, 0, "")
	if calls != -1 || src != "unknown" || cDisp != "unknown" || eff != -1 || eDisp != "unknown" || !strings.Contains(note, "unknown") {
		t.Fatalf("expected unknown counts without manifest, got calls=%d src=%s cDisp=%s eff=%d eDisp=%s note=%q", calls, src, cDisp, eff, eDisp, note)
	}
	// Claimed on resumed volume with mismatched manifest op => unknown (never trust wrong op!).
	calls, src, cDisp, eff, eDisp, _ = resolveLiveCounts(true, true, true, "op-other", "op-1", 1, 1, "run-1")
	if calls != -1 || src != "unknown" || cDisp != "unknown" || eff != 1 || eDisp != "1" {
		t.Fatalf("expected unknown calls on mismatched manifest, got calls=%d src=%s cDisp=%s eff=%d eDisp=%s", calls, src, cDisp, eff, eDisp)
	}
	// Claimed on resumed volume with matching manifest => clearly marked cached (not independent RPC count!).
	calls, src, cDisp, eff, eDisp, note = resolveLiveCounts(true, true, true, "op-1", "op-1", 1, 1, "run-1")
	if calls != 1 || src != "manifest_cached" || cDisp != "1 (cached)" || eff != 1 || eDisp != "1" || !strings.Contains(note, "not an independent") {
		t.Fatalf("expected cached qualifier on resume, got calls=%d src=%s cDisp=%s eff=%d eDisp=%s note=%q", calls, src, cDisp, eff, eDisp, note)
	}
}

type fakeDemoStore struct {
	mu      *sync.Mutex
	state   *string
	version *int
	handle  string
	ws      string
}

func (f *fakeDemoStore) Active(context.Context, string) (time.Time, error) {
	return time.Now().Add(10 * time.Minute), nil
}

func (f *fakeDemoStore) Snapshot(context.Context, string, string, int) (proposal.RunSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return proposal.RunSnapshot{
		Stream: "9f71af46-8037-4c67-80eb-e906cd44cc89", Watermark: int64(*f.version + 1),
		TotalCount: 1, Limit: 64, Complete: true, SessionExpires: time.Now().Add(10 * time.Minute),
		Items: []proposal.SnapshotItem{{
			Operation: f.handle, Version: *f.version, State: *f.state,
			Task: "note-42", Slot: "only", ExpiresAt: time.Now().Add(10 * time.Minute), ActivePolicy: 7,
		}},
	}, nil
}

func (f *fakeDemoStore) Review(context.Context, string, string) (proposal.ReviewCard, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return proposal.ReviewCard{
		Version: *f.version, State: *f.state,
		Enrollment: proposal.Enrollment{
			Workspace: f.ws, Subject: "alice", Role: "assistant", Run: demoLiveRun, Task: "note-42", Slot: "only",
			Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: "verifier.v1", TargetVersion: 7, PolicyEpoch: 7,
			ExpiresAt: time.Now().Add(10 * time.Minute).Unix(),
		},
		Note:    proposal.Note{Ticket: "T-42", Visibility: "internal", Body: "Reviewed"},
		Expires: time.Now().Add(10 * time.Minute), Session: time.Now().Add(10 * time.Minute), Epoch: 7,
	}, nil
}

func (f *fakeDemoStore) Decide(_ context.Context, _, handle string, version int, choice string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if handle != f.handle || version != *f.version {
		return "STALE", nil
	}
	if choice == "approve" {
		*f.state = "APPROVED"
	} else {
		*f.state = "DENIED"
	}
	*f.version++
	return *f.state, nil
}

func (f *fakeDemoStore) Acknowledge(context.Context, string, string, int) (string, error) {
	return "STALE", nil
}

func (f *fakeDemoStore) Events(context.Context, string, string, int64, int) (proposal.ReviewEventBatch, error) {
	return proposal.ReviewEventBatch{}, operatorapi.ErrUnavailable
}

func TestDemoSharedCookieCSRF403VsSeparateSessions412(t *testing.T) {
	handle := "61b507f7-4caf-434d-b7c1-5522c798e18e"
	var mu sync.Mutex
	state := "PENDING"
	version := 1
	storeA := &fakeDemoStore{mu: &mu, state: &state, version: &version, handle: handle, ws: "demo"}
	storeB := &fakeDemoStore{mu: &mu, state: &state, version: &version, handle: handle, ws: "demo"}

	var ts *httptest.Server
	srv, err := operatorapi.NewServer(operatorapi.Config{
		AllowedHosts:  []string{"127.0.0.1"},
		AllowedOrigin: "http://127.0.0.1",
		SessionTTL:    5 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "127.0.0.1"
		srv.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()

	enrollWithClient := func(c *http.Client, op string, st operatorapi.ReviewerStore) string {
		tok, err := srv.IssueEnrollment(operatorapi.Principal{OperatorID: op, Workspace: "demo", Store: st}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/session", bytes.NewReader([]byte(`{"token":"`+tok+`"}`)))
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil || res.StatusCode != http.StatusCreated {
			t.Fatalf("enroll %s failed: %v %+v", op, err, res)
		}
		defer res.Body.Close()
		var out operatorapi.SessionResponse
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.CSRFToken
	}

	postDecision := func(c *http.Client, csrf, action, ifMatch string) int {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/operations/"+handle+"/decision", bytes.NewReader([]byte(`{"action":"`+action+`"}`)))
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("If-Match", ifMatch)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}

	// Control 1: Shared CookieJar (two ordinary tabs in one browser profile).
	sharedJar, _ := cookiejar.New(nil)
	shared := &http.Client{Jar: sharedJar}
	csrfA := enrollWithClient(shared, "review_a", storeA)
	_ = enrollWithClient(shared, "review_b", storeB)
	if st := postDecision(shared, csrfA, "approve", `"1"`); st != http.StatusForbidden {
		t.Fatalf("shared-cookie stale CSRF expected 403, got %d", st)
	}

	// Control 2: Separate CookieJars (two independent browser contexts).
	jarA, _ := cookiejar.New(nil)
	jarB, _ := cookiejar.New(nil)
	clientA := &http.Client{Jar: jarA}
	clientB := &http.Client{Jar: jarB}
	csrfSepA := enrollWithClient(clientA, "review_a", storeA)
	csrfSepB := enrollWithClient(clientB, "review_b", storeB)

	if st := postDecision(clientA, csrfSepA, "approve", `"1"`); st != http.StatusOK {
		t.Fatalf("separate context A approve expected 200, got %d", st)
	}
	if st := postDecision(clientB, csrfSepB, "reject", `"1"`); st != http.StatusPreconditionFailed {
		t.Fatalf("separate context B stale v1 reject expected 412, got %d", st)
	}
	if state != "APPROVED" || version != 2 {
		t.Fatalf("unexpected final state=%s version=%d", state, version)
	}
}
