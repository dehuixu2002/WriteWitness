package lab

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPendingStdio(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess test")
	}
	report, err := ProposalDemo(t.Context())
	if err != nil || !report.Reused || report.ChangedBody != "binding_mismatch" || report.Status.Claimed ||
		report.Status.State != "PENDING" || report.Protocol != revision {
		t.Fatalf("proposal report %+v %v", report, err)
	}
	raw, _ := json.Marshal(report)
	for _, private := range []string{"Reviewed", "alice", "ticket.add_note", "policyEpoch"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("private data reached report")
		}
	}
}

func TestPendingRejectsUntrustedFields(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client, err := connectProposals(ctx, launch{Enrollment: demoIdentity()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, input := range []string{
		`{"ticket":"T-42","ticket":"T-42","visibility":"internal","body":"Reviewed"}`,
		`{"ticket":"T-42","visibility":"internal","body":"Reviewed","slot":"new"}`,
		`{"ticket":"T-42","visibility":"public","body":"Reviewed"}`,
	} {
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "propose_note", Arguments: json.RawMessage(input)})
		if err != nil || !res.IsError {
			t.Fatalf("invalid MCP input was accepted: %v", err)
		}
		raw, _ := json.Marshal(res)
		if strings.Contains(string(raw), "Reviewed") {
			t.Fatal("private body in error")
		}
	}
}
