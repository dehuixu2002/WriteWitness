package hostcontract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const hostProtocolRevision = "2026-07-28"

type memOp struct {
	handle    string
	note      proposal.Note
	state     string
	claimed   bool
	verdict   string
	calls     int
	effects   int
	expiresAt int64
}

// contractServer models the experimental stdio host adapter: it exposes ONLY
// propose_note, note_status, and execute_note. Approval, rejection, target
// fault controls, and database credentials are strictly absent from MCP tools.
type contractServer struct {
	mu      sync.Mutex
	nextID  int
	ops     map[string]*memOp
	targetC atomic.Int32
	effects atomic.Int32
}

func newContractServer() *contractServer {
	return &contractServer{ops: map[string]*memOp{}}
}

func (s *contractServer) decide(handle, choice string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.ops[handle]
	if !ok || op.state != "PENDING" {
		return errors.New("not pending")
	}
	if choice == "approve" {
		op.state = "APPROVED"
	} else {
		op.state = "DENIED"
	}
	return nil
}

func (s *contractServer) mcpServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "ww-host-contract", Version: "0.1.0"}, nil)
	contract := verify.LabContract()
	mcp.AddTool(srv, &mcp.Tool{Name: "propose_note", Description: "Propose one scoped synthetic note."},
		func(_ context.Context, _ *mcp.CallToolRequest, note proposal.Note) (*mcp.CallToolResult, proposal.Status, error) {
			if note.Ticket != contract.Approval.Ticket || note.Visibility != contract.Approval.Visibility || note.Body != contract.Approval.Body {
				return nil, proposal.Status{}, proposal.ErrInvalid
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			s.nextID++
			id := "00000000-0000-4000-8000-00000000000" + string(rune('0'+s.nextID))
			s.ops[id] = &memOp{handle: id, note: note, state: "PENDING", expiresAt: time.Now().Add(5 * time.Minute).Unix()}
			st := proposal.Status{Operation: id, State: "PENDING", Claimed: false, Next: "await_review"}
			raw, _ := json.Marshal(st)
			return &mcp.CallToolResult{StructuredContent: st, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, st, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "note_status", Description: "Read scoped status by opaque handle."},
		func(_ context.Context, _ *mcp.CallToolRequest, ref proposal.Reference) (*mcp.CallToolResult, proposal.Status, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			op, ok := s.ops[ref.Operation]
			if !ok {
				return nil, proposal.Status{}, proposal.ErrUnavailable
			}
			state := op.state
			if op.verdict != "" {
				state = op.verdict
			}
			st := proposal.Status{Operation: op.handle, State: state, Claimed: op.claimed, Next: "done"}
			if state == "PENDING" {
				st.Next = "await_review"
			}
			raw, _ := json.Marshal(st)
			return &mcp.CallToolResult{StructuredContent: st, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, st, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "execute_note", Description: "Execute an approved handle once."},
		func(_ context.Context, _ *mcp.CallToolRequest, ref proposal.Reference) (*mcp.CallToolResult, proposal.Status, error) {
			s.mu.Lock()
			op, ok := s.ops[ref.Operation]
			if !ok {
				s.mu.Unlock()
				return nil, proposal.Status{}, proposal.ErrUnavailable
			}
			if op.state == "PENDING" || op.state == "DENIED" || op.claimed {
				state := op.state
				if op.verdict != "" {
					state = op.verdict
				}
				st := proposal.Status{Operation: op.handle, State: state, Claimed: op.claimed, Next: "blocked"}
				if state == "PENDING" {
					st.Next = "await_review"
				} else if op.claimed {
					st.Next = "done"
				}
				s.mu.Unlock()
				raw, _ := json.Marshal(st)
				return &mcp.CallToolResult{StructuredContent: st, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, st, nil
			}
			// Claim before simulated target write.
			op.claimed = true
			op.calls++
			op.effects++
			op.verdict = verify.Confirmed
			s.targetC.Add(1)
			s.effects.Add(1)
			st := proposal.Status{Operation: op.handle, State: verify.Confirmed, Claimed: true, Next: "done"}
			s.mu.Unlock()
			raw, _ := json.Marshal(st)
			return &mcp.CallToolResult{StructuredContent: st, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, st, nil
		})
	return srv
}

func callStatus(t *testing.T, ctx context.Context, sess *mcp.ClientSession, tool string, args any) proposal.Status {
	t.Helper()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil || res == nil || res.IsError {
		t.Fatalf("tool %s failed: res=%+v err=%v", tool, res, err)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	st, err := strictjson.Decode[proposal.Status](bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestSDKHostContractOperationsAAndBWithReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cs := newContractServer()
	srv := cs.mcpServer()
	connectPair := func() (*mcp.ClientSession, func()) {
		cT, sT := mcp.NewInMemoryTransports()
		srvSess, err := srv.Connect(ctx, sT, nil)
		if err != nil {
			t.Fatal(err)
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "ww-sdk-contract-client", Version: "0.1.0"}, nil)
		cSess, err := client.Connect(ctx, cT, &mcp.ClientSessionOptions{ProtocolVersion: hostProtocolRevision})
		if err != nil {
			t.Fatal(err)
		}
		return cSess, func() {
			_ = cSess.Close()
			_ = srvSess.Wait()
		}
	}

	// Session 1: tool discovery + Operation A (reject) + Operation B (approve + single execute).
	sess1, close1 := connectPair()
	tools, err := sess1.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	wantTools := []string{"execute_note", "note_status", "propose_note"}
	if !slices.Equal(names, wantTools) {
		t.Fatalf("unexpected exposed tools: got %v want %v", names, wantTools)
	}
	if got := sess1.InitializeResult().ProtocolVersion; got != hostProtocolRevision {
		t.Fatalf("unexpected protocol revision: got %s want %s", got, hostProtocolRevision)
	}

	note := proposal.Note{Ticket: "T-42", Visibility: "internal", Body: "Reviewed"}

	// Operation A: propose -> pending exec (0 calls) -> independent reject -> repeat exec (0 calls).
	stA := callStatus(t, ctx, sess1, "propose_note", note)
	if stA.State != "PENDING" || stA.Claimed {
		t.Fatalf("opA propose mismatch: %+v", stA)
	}
	stAPre := callStatus(t, ctx, sess1, "execute_note", proposal.Reference{Operation: stA.Operation})
	if stAPre.State != "PENDING" || cs.targetC.Load() != 0 {
		t.Fatalf("opA pending execute must not call target: %+v calls=%d", stAPre, cs.targetC.Load())
	}
	if err := cs.decide(stA.Operation, "reject"); err != nil {
		t.Fatal(err)
	}
	stADen := callStatus(t, ctx, sess1, "execute_note", proposal.Reference{Operation: stA.Operation})
	if stADen.State != "DENIED" || stADen.Claimed || cs.targetC.Load() != 0 {
		t.Fatalf("opA denied execute must not call target: %+v calls=%d", stADen, cs.targetC.Load())
	}

	// Operation B: propose -> independent approve -> execute once (1 call, 1 effect).
	stB := callStatus(t, ctx, sess1, "propose_note", note)
	if err := cs.decide(stB.Operation, "approve"); err != nil {
		t.Fatal(err)
	}
	stBExec := callStatus(t, ctx, sess1, "execute_note", proposal.Reference{Operation: stB.Operation})
	if stBExec.State != verify.Confirmed || !stBExec.Claimed || cs.targetC.Load() != 1 || cs.effects.Load() != 1 {
		t.Fatalf("opB execute mismatch: %+v calls=%d effects=%d", stBExec, cs.targetC.Load(), cs.effects.Load())
	}
	close1()

	// Session 2 (after disconnect/reconnect): status persists, repeat execute does 0 extra calls.
	sess2, close2 := connectPair()
	defer close2()
	stBStat := callStatus(t, ctx, sess2, "note_status", proposal.Reference{Operation: stB.Operation})
	if stBStat.State != verify.Confirmed || !stBStat.Claimed {
		t.Fatalf("opB reconnect status mismatch: %+v", stBStat)
	}
	stBRep := callStatus(t, ctx, sess2, "execute_note", proposal.Reference{Operation: stB.Operation})
	if stBRep.State != verify.Confirmed || cs.targetC.Load() != 1 || cs.effects.Load() != 1 {
		t.Fatalf("opB repeat execute must not resend: %+v calls=%d effects=%d", stBRep, cs.targetC.Load(), cs.effects.Load())
	}
}

func TestRealStdioHostAdapterDiscoveryAndProtocolCheck(t *testing.T) {
	bin := os.Getenv("WW_CLI_BIN")
	if bin == "" {
		bin = filepath.Join(t.TempDir(), "ww-host-test")
		build := exec.Command("go", "build", "-trimpath", "-o", bin, "../../cmd/ww")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("failed to build temp ww binary (no silent skip allowed): %v\n%s", err, out)
		}
	}

	// A cold CLI build must not consume the host protocol deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "host-stdio")
	cmd.Env = []string{"WW_HOST_LAB=1"}
	client := mcp.NewClient(&mcp.Implementation{Name: "ww-host-stdio-probe", Version: "0.1.0"}, nil)
	sess, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, MaxLineLength: strictjson.MaxBytes}, &mcp.ClientSessionOptions{ProtocolVersion: hostProtocolRevision})
	if err != nil {
		t.Fatalf("stdio connect failed: %v", err)
	}
	defer sess.Close()
	tools, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"execute_note", "note_status", "propose_note"}) {
		t.Fatalf("unexpected host-stdio tools: %v", names)
	}
	st := callStatus(t, ctx, sess, "propose_note", proposal.Note{Ticket: "T-42", Visibility: "internal", Body: "Reviewed"})
	if st.State != "PENDING" || st.Claimed {
		t.Fatalf("unexpected host-stdio propose status: %+v", st)
	}
	pre := callStatus(t, ctx, sess, "execute_note", proposal.Reference{Operation: st.Operation})
	if pre.State != "PENDING" || pre.Claimed {
		t.Fatalf("host-stdio must not execute while pending: %+v", pre)
	}
}
