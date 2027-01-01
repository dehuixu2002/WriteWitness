package lab

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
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

func TestPendingAlternateProfile(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	c := verify.LabContract()
	c.Approval.Ticket, c.Approval.Body, c.Version = "T-17", "Checked", 12
	e := demoIdentity()
	e.TargetVersion, e.Verifier = 12, "verifier.alt"
	client, err := connectProposals(ctx, launch{Enrollment: e, Contract: c})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, tc := range []struct {
		ticket, visibility string
		reject             bool
	}{
		{"T-42", "internal", true}, {"T-17", "public", true}, {"T-17", "internal", false},
	} {
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "propose_note",
			Arguments: map[string]string{"ticket": tc.ticket, "visibility": tc.visibility, "body": c.Approval.Body}})
		if err != nil || res == nil || res.IsError != tc.reject {
			t.Fatalf("wrong MCP decision for %+v (%v)", tc, err)
		}
	}
}
