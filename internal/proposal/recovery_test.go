//go:build dbintegration

package proposal

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/jackc/pgx/v5"
)

type crashInput struct {
	Actor          Enrollment
	Handle, Window string
}
type pipeTarget struct{ window readback.Window }
type pipeRequest struct {
	Handle  string
	Version int64
	Note    Note
}

func (p pipeTarget) Baseline() readback.Window                      { return p.window }
func (p pipeTarget) Version(context.Context, string) (int64, error) { return p.window.Version(), nil }

// The parent is the fixture. Only a complete JSON line crosses its boundary.
// It never returns a receipt, keeping the sender at a deterministic barrier.
func (p pipeTarget) Send(_ context.Context, id string, v int64, n Note) error {
	if err := json.NewEncoder(os.Stdout).Encode(pipeRequest{id, v, n}); err != nil {
		return err
	}
	return waitForKill()
}
func waitForKill() error {
	var b [1]byte
	_, _ = os.Stdin.Read(b[:])
	return ErrUncertain
}

func TestRecoveryProcess(t *testing.T) {
	if os.Getenv("WW_CRASH_CHILD") != "yes" {
		t.Skip("started only by TestCrashRecovery")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var in crashInput
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		t.Fatal(err)
	}
	gateway := testLogin(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD")
	observer := testLogin(t, ctx, "service_observer", "ww_ticket", "WW_TEST_OBSERVER")
	w, err := readback.Capture(ctx, observer, in.Window, in.Handle)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := EnrollExecutor(in.Actor, gateway, pipeTarget{w})
	if err != nil {
		t.Fatal(err)
	}
	if in.Actor.Task == "preclaim" {
		svc.store.(*postgres).commit = func(context.Context, pgx.Tx) error { fmt.Println("uncommitted"); return waitForKill() }
	}
	if in.Actor.Task == "before" {
		svc.store.(*postgres).commit = func(ctx context.Context, tx pgx.Tx) error {
			if err := tx.Commit(ctx); err != nil {
				return err
			}
			fmt.Println("claimed")
			return waitForKill()
		}
	}
	ref, _ := json.Marshal(Reference{in.Handle})
	_, err = svc.Call(ctx, "execute_note", ref)
	if in.Actor.Task == "preverdict" || in.Actor.Task == "postverdict" {
		evidence := w.Observe(ctx, observer)
		tx, e := gateway.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = recordEvidence(ctx, tx, in.Handle, []byte(svc.scope.identity), in.Window, 0, evidence); e != nil {
			t.Fatal(e)
		}
		if in.Actor.Task == "postverdict" {
			if e = tx.Commit(ctx); e != nil {
				t.Fatal(e)
			}
		}
		fmt.Println(in.Actor.Task)
		_ = waitForKill()
	}
	t.Fatalf("gateway left barrier: %v", err)
}

func recoveryEnv() []string {
	return []string{"WW_DISPOSABLE=yes", "PGHOST=" + os.Getenv("PGHOST"), "PGPORT=" + os.Getenv("PGPORT"),
		"PGPASSWORD=" + os.Getenv("PGPASSWORD"), "WW_TEST_OBSERVER=" + os.Getenv("WW_TEST_OBSERVER")}
}

func killWinner(t *testing.T, ctx context.Context, in crashInput, writer *pgx.Conn) int {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRecoveryProcess$")
	cmd.Env = append(recoveryEnv(), "WW_CRASH_CHILD=yes")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	if err = json.NewEncoder(stdin).Encode(in); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("gateway barrier: %v", err)
	}
	calls := 0
	switch in.Actor.Task {
	case "preclaim":
		if line != "uncommitted\n" {
			t.Fatal("wrong preclaim barrier")
		}
	case "before":
		if line != "claimed\n" {
			t.Fatal("wrong claim barrier")
		}
	default:
		var req pipeRequest
		if err = json.Unmarshal([]byte(line), &req); err != nil || req != (pipeRequest{in.Handle, 7, Note{"T-42", "internal", "Reviewed"}}) {
			t.Fatal("invalid fixture request or missing claim")
		}
		calls++
		if in.Actor.Task != "ambiguous" {
			if _, err = writer.Exec(ctx, `INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created',$3,$4,$5)`,
				in.Window, req.Handle, req.Note.Ticket, req.Note.Visibility, req.Note.Body); err != nil {
				t.Fatal(err)
			}
			seal(t, ctx, writer, in.Window, in.Handle)
		}
		if in.Actor.Task == "preverdict" || in.Actor.Task == "postverdict" {
			if _, err = stdin.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			got, e := reader.ReadString('\n')
			if e != nil || got != in.Actor.Task+"\n" {
				t.Fatalf("verdict barrier %q %v", got, e)
			}
		}
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if more, _ := reader.ReadString('\n'); more != "" {
		t.Fatal("unexpected second fixture request")
	}
	if err = cmd.Wait(); err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("gateway was not killed")
	}
	return calls
}

// Every sweep starts a fresh CLI with no fixture, reviewer, controller or grader
// credential. It must discover the handle, baseline and generation from SQL.
func restartReader(t *testing.T, ctx context.Context, e Enrollment) {
	t.Helper()
	for {
		cmd := exec.CommandContext(ctx, os.Getenv("WW_CLI"), "recover", e.Workspace, e.Run)
		cmd.Env = recoveryEnv()
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("recovery CLI: %v", err)
		}
		switch strings.TrimSpace(string(out)) {
		case `{"recorded":1}`:
			return
		case `{"recorded":0}`:
			time.Sleep(200 * time.Millisecond)
		default:
			t.Fatal("unexpected recovery count")
		}
	}
}

func TestCrashRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	gateway := testLogin(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD")
	reviewer := testLogin(t, ctx, "review_a", "ww_journal", "WW_TEST_REVIEW")
	writer := testLogin(t, ctx, "service_fixture", "ww_ticket", "WW_TEST_WRITER")
	controller := testLogin(t, ctx, "service_controller", "ww_ticket", "WW_TEST_CONTROL")
	observer := testLogin(t, ctx, "service_observer", "ww_ticket", "WW_TEST_OBSERVER")
	grader := testLogin(t, ctx, "service_grader", "ww_ticket", "WW_TEST_GRADER")
	for _, tc := range []struct {
		cut, state   string
		count, reads int
	}{{"before", "UNKNOWN", 0, 3}, {"after", "CONFIRMED", 1, 1}, {"preclaim", "APPROVED", 0, 0}, {"ambiguous", "UNKNOWN", 0, 3}, {"preverdict", "CONFIRMED", 1, 1}, {"postverdict", "CONFIRMED", 1, 0}} {
		e := Enrollment{Workspace: "demo", Subject: "alice", Role: "assistant", Run: "ww11-" + tc.cut, Task: tc.cut, Slot: "one",
			Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: "verifier.v1", TargetVersion: 7, PolicyEpoch: 7, ExpiresAt: time.Now().Unix() + 180}
		spy := &ticketStub{writer: writer, version: 7}
		svc, err := EnrollExecutor(e, gateway, spy)
		if err != nil {
			t.Fatal(err)
		}
		note, _ := json.Marshal(Note{"T-42", "internal", "Reviewed"})
		v, err := svc.Call(ctx, "propose_note", note)
		if err != nil || v.State != "PENDING" {
			t.Fatal("proposal", err)
		}
		op := v.Operation
		if decision, err := Decide(ctx, reviewer, op, 1, "approve"); err != nil || decision != "APPROVED" {
			t.Fatal("decision", decision, err)
		}
		spy.run, spy.window = freshWindow(t, ctx, controller, observer, op, false)
		calls := killWinner(t, ctx, crashInput{e, op, spy.run}, writer)
		ref, _ := json.Marshal(Reference{op})
		wantCalls := tc.count
		if tc.cut == "ambiguous" {
			wantCalls = 1
		}
		if tc.reads == 0 {
			cmd := exec.CommandContext(ctx, os.Getenv("WW_CLI"), "recover", e.Workspace, e.Run)
			cmd.Env = recoveryEnv()
			out, e := cmd.Output()
			if e != nil || strings.TrimSpace(string(out)) != `{"recorded":0}` {
				t.Fatal("unexpected recovery", e)
			}
		}
		check := func(state string) {
			t.Helper()
			tool := "execute_note"
			if tc.cut == "preclaim" {
				tool = "note_status"
			}
			got, err := svc.Call(ctx, tool, ref)
			if err != nil || got.Claimed != (tc.cut != "preclaim") || got.State != state {
				t.Fatalf("retry got %v %v, want %s", got, err, state)
			}
			var rows int
			if err = grader.QueryRow(ctx, "SELECT count(*) FROM target.changes WHERE operation_id=$1", op).Scan(&rows); err != nil ||
				rows != tc.count || calls != wantCalls || spy.calls.Load() != 0 {
				t.Fatalf("calls=%d retries=%d rows=%d err=%v", calls, spy.calls.Load(), rows, err)
			}
		}
		if tc.reads == 0 {
			check(tc.state)
		} else {
			check("DISPATCHING")
		}
		for range tc.reads {
			restartReader(t, ctx, e)
			check(tc.state)
		}
		card, err := Review(ctx, reviewer, op)
		wantVersion := 3 + tc.reads
		if tc.cut == "preclaim" {
			wantVersion = 2
		}
		if tc.cut == "postverdict" {
			wantVersion = 4
		}
		if err != nil || card.Version != wantVersion || card.State != tc.state {
			t.Fatal("review state mismatch", err)
		}
		if tc.cut == "before" {
			var ack string
			if card.Disposition != "required" || reviewer.QueryRow(ctx, "SELECT journal.acknowledge($1::text::uuid,$2)", op, card.Version).Scan(&ack) != nil || ack != "ACKNOWLEDGED" {
				t.Fatal("missing escalation")
			}
			card, err = Review(ctx, reviewer, op)
			if err != nil || card.Disposition != "acknowledged" {
				t.Fatal("missing acknowledgement")
			}
			check("UNKNOWN")
		}
		h, err := ReadHistory(ctx, gateway, e.Workspace, e.Run)
		if err != nil {
			t.Fatal(err)
		}
		ops, err := Replay(h)
		if err != nil || len(ops) != 1 || ops[0].Version != card.Version || ops[0].Disposition != card.Disposition || ops[0].State != tc.state || ops[0].Claimed != (tc.cut != "preclaim") {
			t.Fatal("recovery replay mismatch", err)
		}
		t.Logf("SIGKILL %s: sends=%d effects=%d redispatches=%d reads=%d state=%s", tc.cut, calls, tc.count, spy.calls.Load(), tc.reads, card.State)
	}
}
