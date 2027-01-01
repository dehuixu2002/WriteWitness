package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// serveHostStdio runs an isolated synthetic pending-only MCP stdio adapter for
// host discovery checks (WW-21). It accepts no DB credentials, no approval
// tool, no fault switches, and performs zero target writes. Existing
// internal/lab/proposals.go (ww-pending) remains unchanged.
func serveHostStdio(ctx context.Context) error {
	if os.Getenv("WW_HOST_LAB") != "1" {
		return errors.New("host-stdio requires WW_HOST_LAB=1")
	}
	contract := verify.LabContract()
	var mu sync.Mutex
	ops := map[string]proposal.Status{}
	seq := 0
	srv := mcp.NewServer(&mcp.Implementation{Name: "ww-host-stdio-lab", Version: "0.1.0"}, nil)

	mcp.AddTool(srv, &mcp.Tool{Name: "propose_note", Description: "Submit one synthetic T-42 internal note proposal (pending-only)."},
		func(_ context.Context, _ *mcp.CallToolRequest, note proposal.Note) (*mcp.CallToolResult, proposal.Status, error) {
			if note.Ticket != contract.Approval.Ticket || note.Visibility != contract.Approval.Visibility || note.Body != contract.Approval.Body {
				return nil, proposal.Status{}, proposal.ErrInvalid
			}
			mu.Lock()
			seq++
			id := "00000000-0000-4000-8000-" + formatHex12(seq)
			st := proposal.Status{Operation: id, State: "PENDING", Claimed: false, Next: "await_review"}
			ops[id] = st
			mu.Unlock()
			raw, _ := json.Marshal(st)
			return &mcp.CallToolResult{StructuredContent: st, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, st, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "note_status", Description: "Read status of a synthetic proposal handle."},
		func(_ context.Context, _ *mcp.CallToolRequest, ref proposal.Reference) (*mcp.CallToolResult, proposal.Status, error) {
			mu.Lock()
			st, ok := ops[ref.Operation]
			mu.Unlock()
			if !ok {
				return nil, proposal.Status{}, proposal.ErrUnavailable
			}
			raw, _ := json.Marshal(st)
			return &mcp.CallToolResult{StructuredContent: st, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, st, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "execute_note", Description: "Pending-only gate: returns status without performing any target write."},
		func(_ context.Context, _ *mcp.CallToolRequest, ref proposal.Reference) (*mcp.CallToolResult, proposal.Status, error) {
			mu.Lock()
			st, ok := ops[ref.Operation]
			mu.Unlock()
			if !ok {
				return nil, proposal.Status{}, proposal.ErrUnavailable
			}
			_ = time.Now()
			raw, _ := json.Marshal(st)
			return &mcp.CallToolResult{StructuredContent: st, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, st, nil
		})

	return srv.Run(ctx, &mcp.StdioTransport{MaxLineLength: strictjson.MaxBytes})
}

func formatHex12(n int) string {
	const digits = "0123456789abcdef"
	buf := make([]byte, 12)
	for i := 11; i >= 0; i-- {
		buf[i] = digits[n&0xf]
		n >>= 4
	}
	return string(buf)
}
