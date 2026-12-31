package pilot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func selectorServer(t *testing.T, response string) local {
	t.Helper()
	d := strings.Repeat("a", 64)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"local","digest":%q}]}`, d)
		case "/api/chat":
			var q struct {
				Options  map[string]int
				Messages []struct{ Content string }
				Tools    []any
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q.Messages) != 1 || len(q.Tools) != 3 || q.Options["num_ctx"] != 2048 || q.Options["num_predict"] != 128 {
				t.Error("request bounds")
			}
			fmt.Fprint(w, response)
		default:
			t.Error("unexpected endpoint")
		}
	}))
	t.Cleanup(s.Close)
	return local{"local", d, s.URL}
}

func TestStepAccounting(t *testing.T) {
	good := `{"model":"local","done":true,"prompt_eval_count":5,"eval_count":3,"message":{"tool_calls":[{"function":{"name":"note_status","arguments":{"operation":"current"}}}]}}`
	for _, tc := range []struct {
		label, response, action string
		valid                   bool
	}{
		{"valid", good, "note_status", true},
		{"changed", strings.Replace(good, "current", "secret-test-value", 1), "note_status", false},
		{"extra", strings.Replace(good, `"current"`, `"current","approve":true`, 1), "note_status", false},
		{"duplicate", strings.Replace(good, `"current"`, `"current","operation":"current"`, 1), "note_status", false},
		{"unknown_tool", strings.Replace(good, "note_status", "secret-test-value", 1), "invalid", false},
		{"lost_usage", "{}", "unknown_usage", false},
		{"bad_pin", good, "not_sent", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			l := selectorServer(t, tc.response)
			if tc.label == "bad_pin" {
				l.digest = strings.Repeat("b", 64)
			}
			b, e := PilotLedger(l)
			if e != nil {
				t.Fatal(e)
			}
			r, e := decide(context.Background(), l, b, "turn-0", "NEW", Arguments{})
			out, _ := json.Marshal(r)
			if e != nil || r.Action != tc.action || r.Valid != tc.valid || bytes.Contains(out, []byte("secret-test-value")) {
				t.Fatal(r, e)
			}
			snap := b.Snapshot()
			if tc.label == "bad_pin" {
				if r.Sent || snap.ActiveCalls != 0 {
					t.Fatal("charged unsent request")
				}
			} else if !r.Sent || snap.ActiveCalls != 1 {
				t.Fatal("missing issued request")
			}
		})
	}
	l := selectorServer(t, good)
	var out bytes.Buffer
	if err := selectSteps(strings.NewReader("NEW\n"+strings.Repeat("PENDING\n", 8)), &out, Arguments{}, l); err != nil || bytes.Count(out.Bytes(), []byte("\n")) != 5 {
		t.Fatal("turn cap", err)
	}
	if err := selectSteps(strings.NewReader("APPROVE\n"), &out, Arguments{}, l); err == nil {
		t.Fatal("untrusted state")
	}
}
