package lab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type note struct {
	Operation  string `json:"operation"`
	Ticket     string `json:"ticket"`
	Visibility string `json:"visibility"`
	Body       string `json:"body"`
}

type receipt struct {
	Stored bool `json:"stored"`
}

// Each invocation emits an independent count to the grader. The target
// intentionally has no idempotency table.
type fact struct {
	RPC        string `json:"rpc"`
	Rows       int    `json:"rows"`
	Visibility string `json:"visibility"`
}

func fixture(ctx context.Context, mode string, truth, view *os.File) error {
	server := mcp.NewServer(implementation("ww-ticket"), nil)
	var mu sync.Mutex
	var notes []verify.Change
	mcp.AddTool(server, &mcp.Tool{Name: "add_note", Description: "Append a synthetic note."},
		func(_ context.Context, req *mcp.CallToolRequest, input note) (*mcp.CallToolResult, receipt, error) {
			mu.Lock()
			defer mu.Unlock()
			a := verify.LabApproval()
			if input != (note{a.Operation, a.Ticket, a.Visibility, a.Body}) {
				return nil, receipt{}, errors.New("unapproved arguments")
			}
			f := fact{RPC: fmt.Sprint(req.GetID().Raw()), Visibility: "none"}
			if mode != "refused" && mode != "exit-before" {
				f.Rows = 1
				f.Visibility = input.Visibility
				if mode == "public" || mode == "masked-public" {
					f.Visibility = "public"
				}
				id := fmt.Sprintf("%d", len(notes)+1)
				notes = append(notes, verify.Change{ID: "c" + id, Operation: input.Operation, Kind: "note.created", Ticket: input.Ticket,
					NoteID: "n" + id, Visibility: f.Visibility, Body: input.Body})
			}
			if err := json.NewEncoder(truth).Encode(f); err != nil {
				return nil, receipt{}, err
			}
			// These exits intentionally omit the MCP reply, on different sides of the write.
			if mode == "exit-before" || mode == "exit-after" {
				os.Exit(0)
			}
			rows := append([]verify.Change{}, notes...)
			o := verify.Observation{Source: "target.restricted_view", Scope: []string{"notes", "ticket.status"},
				Closed: true, Complete: true, Attribution: "target_stamped_operation", RecordCount: len(rows), Changes: rows, Missing: []string{}}
			if mode == "masked-internal" || mode == "masked-public" {
				o.Missing = []string{"visibility"}
				for i := range rows {
					rows[i].Visibility = ""
				}
			}
			if err := json.NewEncoder(view).Encode(o); err != nil {
				return nil, receipt{}, err
			}
			if mode == "lost-reply" {
				os.Exit(0)
			}
			if mode == "refused" {
				return nil, receipt{}, errors.New("synthetic refusal")
			}
			return nil, receipt{true}, nil
		})
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: verify.MaxBytes})
}
