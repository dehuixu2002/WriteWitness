package lab

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type handle struct {
	Operation string `json:"operation"`
}
type decision struct {
	Reply    string        `json:"reply"`
	Protocol string        `json:"innerProtocol"`
	Request  string        `json:"outerRPC"`
	Result   verify.Result `json:"result"`
}

// Only the observation pipe can supply business evidence. The independently
// captured receipt is retained as a separate transport fact.
func dispatch(ctx context.Context, ds *mcp.ClientSession, r *os.File, a verify.Approval) decision {
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out := decision{Protocol: ds.InitializeResult().ProtocolVersion, Result: verify.Result{Verdict: verify.Unknown, Reason: "observer_unavailable"}}
	res, err := ds.CallTool(deadline, &mcp.CallToolParams{Name: "add_note", Arguments: note{a.Operation, a.Ticket, a.Visibility, a.Body}})
	switch {
	case err != nil:
		out.Reply = "connection_lost"
	case res.IsError:
		out.Reply = "tool_error"
	default:
		out.Reply = "invalid_response"
		if fields, ok := res.StructuredContent.(map[string]any); ok && fields["stored"] == true && len(fields) == 1 {
			out.Reply = "accepted"
		}
	}
	if r.SetReadDeadline(time.Now().Add(time.Second)) != nil {
		return out
	}
	// The private channel carries a single bounded, newline-framed projection.
	line, err := bufio.NewReaderSize(r, verify.MaxBytes+1).ReadSlice('\n')
	if err != nil {
		return out
	}
	o, err := verify.DecodeObservation(bytes.NewReader(line[:len(line)-1]))
	if err != nil {
		return out
	}
	input := verify.Input{Schema: verify.Schema, Authorization: a, Baseline: verify.Baseline{Version: 7}, Observation: o}
	if result, err := verify.Evaluate(input); err == nil {
		out.Result = result
	}
	return out
}

func gateway(ctx context.Context, mode string, truth *os.File) error {
	viewR, viewW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer viewR.Close()
	ds, err := connect(ctx, "_fixture", mode, "add_note", truth, viewW)
	viewW.Close()
	truth.Close()
	if err != nil {
		return err
	}
	defer ds.Close()

	server := mcp.NewServer(implementation("ww-gateway"), nil)
	a := verify.LabApproval()
	// Volatile guard only. A durable grant and recovery are separate milestones.
	var once sync.Once
	var saved decision
	mcp.AddTool(server, &mcp.Tool{Name: "execute_note", Description: "Run the pre-approved local operation handle."},
		func(ctx context.Context, req *mcp.CallToolRequest, h handle) (*mcp.CallToolResult, decision, error) {
			if h.Operation != a.Operation {
				return nil, decision{}, errors.New("handle mismatch")
			}
			once.Do(func() {
				saved = dispatch(ctx, ds, viewR, a)
				saved.Request = fmt.Sprint(req.GetID().Raw())
			})
			return nil, saved, nil
		})
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: verify.MaxBytes})
}
