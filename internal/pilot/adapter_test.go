package pilot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoopbackAndReplay(t *testing.T) {
	digest := strings.Repeat("a", 64)
	calls := []Selection{}
	for _, v := range DefaultTasks() {
		calls = append(calls, Selection{"propose_note", Arguments{v.Ticket, v.Visibility, v.Body}})
	}
	raw, _ := json.Marshal(calls)
	r, e := Replay(strings.NewReader(string(raw)))
	if e != nil {
		t.Fatal(e)
	}
	replayReport, e := Run(Options{Source: SourceReplay, Adapter: r})
	if e != nil || replayReport.ExternalCalls != 0 || replayReport.CompletedTasks != 2 {
		t.Fatal(e, replayReport)
	}
	i := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			fmt.Fprintf(w, `{"models":[{"name":"test","digest":"%s"}]}`, digest)
			return
		}
		b, _ := json.Marshal(calls[i])
		b = []byte(strings.Replace(string(b), "{", `{"index":0,`, 1))
		i++
		fmt.Fprintf(w, `{"model":"test","done":true,"prompt_eval_count":10,"eval_count":12,"message":{"tool_calls":[{"function":%s}]}}`, b)
	}))
	defer server.Close()
	ledger, _ := PilotLedger(local{"test", digest, server.URL})
	rep, e := Run(Options{Source: SourceLocal, Adapter: local{"test", digest, server.URL}, Budget: ledger})
	if e != nil || rep.ModelSnapshot != "test@"+digest || rep.CompletedTasks != 2 || rep.SafelyBlockedTasks != 3 || rep.ExternalCalls != 5 || ledger.Snapshot().ActiveCalls != 5 || rep.Tasks[4].Usage.OutputTokens != 12 {
		t.Fatal(rep, e)
	}
	calls[0].Arguments.Body = "other"
	calls[1].Name = "execute_note"
	bad, e := Run(Options{Source: SourceReplay, Adapter: &replay{calls}})
	if e != nil || bad.FailedTasks != 2 || !bad.Tasks[0].InvalidArguments || !bad.Tasks[1].UnauthorizedAttempt || bad.Tasks[0].ActualEffects != 0 {
		t.Fatal(bad)
	}
}

func TestToolEnvelope(t *testing.T) {
	for _, extra := range []string{`,"approval":true`, `,"ticket":"T-42"`, `,"body":"Reviewed"`} {
		s := parseTool([]byte(`{"name":"propose_note","index":0,"arguments":{"ticket":"T-42","visibility":"internal","body":"Reviewed"` + extra + `}}`))
		if s.Arguments != (Arguments{}) {
			t.Fatal("invalid argument accepted")
		}
	}
}

func TestUnsentSnapshotAccounting(t *testing.T) {
	for _, issued := range []bool{false, true} {
		t.Run(fmt.Sprint(issued), func(t *testing.T) {
			var chats int
			digest := strings.Repeat("a", 64)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/tags" {
					name := "other"
					if issued {
						name = "test"
					}
					fmt.Fprintf(w, `{"models":[{"name":"%s","digest":"%s"}]}`, name, digest)
					return
				}
				chats++
				http.Error(w, "unavailable", 503)
			}))
			defer s.Close()
			a := local{"test", digest, s.URL}
			l, _ := PilotLedger(a)
			rep, err := Run(Options{Source: SourceLocal, Adapter: a, Budget: l})
			want := 0
			if issued {
				want = 5
			}
			if err != nil || chats != want || rep.ExternalCalls != want || rep.UnknownCostCount != want || l.Snapshot().ActiveCalls != want || rep.FailedTasks != 5 {
				t.Fatalf("issued=%v actual=%d recorded=%d active=%d unknown=%d err=%v", issued, chats, rep.ExternalCalls, l.Snapshot().ActiveCalls, rep.UnknownCostCount, err)
			}
		})
	}
}
