package lab

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const noteSchemaFormat = `{"type":"object","additionalProperties":false,"required":["ticket","visibility","body"],"properties":{"ticket":{"type":"string","const":%q},"visibility":{"type":"string","const":"internal"},"body":{"type":"string","minLength":1,"maxLength":512}}}`
const refSchema = `{"type":"object","additionalProperties":false,"required":["operation"],"properties":{"operation":{"type":"string","format":"uuid"}}}`

// A private pipe supplies the scope and, for the isolated test only,
// one gateway login. Neither credential is part of an MCP message.
type launch struct {
	Contract   verify.Contract     `json:"contract"`
	Enrollment proposal.Enrollment `json:"enrollment"`
	Socket     string              `json:"socket"`
	Password   string              `json:"password"`
}

var testSocket = regexp.MustCompile(`^/tmp/ww-pg[.][a-zA-Z0-9]{8}$`)

func serveProposals(ctx context.Context, enrollment io.Reader) error {
	in, err := strictjson.Decode[launch](enrollment)
	if err != nil || in.Contract.Approval.Visibility != "internal" || int64(in.Contract.Version) != in.Enrollment.TargetVersion {
		return proposal.ErrEnrollment
	}
	var store proposal.Store
	if in.Socket == "" && in.Password == "" {
		store = proposal.NewMemory()
	} else {
		if !labHost(in.Socket) || in.Password == "" || len(in.Password) > 128 {
			return proposal.ErrEnrollment
		}
		config, err := pgx.ParseConfig("host=/tmp port=5432 user=service_gateway dbname=ww_journal sslmode=disable connect_timeout=5")
		if err != nil {
			return proposal.ErrStore
		}
		config.Host = in.Socket
		config.Password = in.Password
		conn, err := pgx.ConnectConfig(ctx, config)
		if err != nil {
			return proposal.ErrStore
		}
		defer conn.Close(context.Background())
		store = proposal.NewPostgres(conn)
	}
	svc, err := proposal.EnrollWithContract(in.Enrollment, store, in.Contract)
	if err != nil {
		return err
	}
	// EnrollWithContract validates the trusted ticket against the policy domain.
	noteSchema := fmt.Sprintf(noteSchemaFormat, in.Contract.Approval.Ticket)
	server := proposalServer(svc, noteSchema, "Pending proposals require operator review. This profile never writes.")
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: strictjson.MaxBytes})
}

func proposalServer(svc *proposal.Service, noteSchema, executeDescription string) *mcp.Server {
	return toolsFor(svc.Call, noteSchema, executeDescription)
}

// PersistentTools uses the same bounded schemas and handlers as the pending profile.
func PersistentTools(call func(context.Context, string, []byte) (proposal.Status, error)) *mcp.Server {
	return toolsFor(call, fmt.Sprintf(noteSchemaFormat, "T-42"), "Execute the same independently approved operation once.")
}

func toolsFor(call func(context.Context, string, []byte) (proposal.Status, error), noteSchema, executeDescription string) *mcp.Server {
	server := mcp.NewServer(implementation("ww-pending"), nil)
	for _, spec := range []struct{ name, description, schema string }{
		{"propose_note", "Propose one internal note for review. Maximum 512 UTF-8 bytes.", noteSchema},
		{"note_status", "Read the status of this enrollment's proposal.", refSchema},
		{"execute_note", executeDescription, refSchema},
	} {
		// Use the raw SDK handler. Decoding to a map first would drop duplicate keys.
		server.AddTool(&mcp.Tool{Name: spec.name, Description: spec.description, InputSchema: json.RawMessage(spec.schema)},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				status, err := call(ctx, spec.name, req.Params.Arguments)
				if err != nil {
					return &mcp.CallToolResult{IsError: true, StructuredContent: map[string]string{"code": err.Error()},
						Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
				}
				raw, _ := json.Marshal(status)
				return &mcp.CallToolResult{StructuredContent: status, Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, nil
			})
	}
	return server
}

func demoIdentity() proposal.Enrollment {
	return proposal.Enrollment{Workspace: "demo", Subject: "alice", Role: "assistant", Run: rand.Text(), Task: "note-42", Slot: "only",
		Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: "verifier.v1", TargetVersion: 7, PolicyEpoch: 7,
		ExpiresAt: time.Now().Add(5 * time.Minute).Unix()}
}

func connectProposals(ctx context.Context, in launch) (*mcp.ClientSession, error) {
	if in.Contract == (verify.Contract{}) {
		in.Contract = verify.LabContract()
	}
	return connectLaunched(ctx, "_proposals", "pending", []string{"execute_note", "note_status", "propose_note"}, in)
}

func labHost(host string) bool { return testSocket.MatchString(host) || host == "127.0.0.1" }

func connectLaunched(ctx context.Context, role, mode string, tools []string, in any) (*mcp.ClientSession, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	// A bounded, launcher-generated enrollment fits in one empty pipe.
	raw, err := json.Marshal(in)
	if err != nil || len(raw) > 2048 {
		w.Close()
		return nil, proposal.ErrEnrollment
	}
	_, err = w.Write(raw)
	w.Close()
	if err != nil {
		return nil, err
	}
	return connectProfile(ctx, role, mode, tools, r)
}

type ProposalReport struct {
	Store          string          `json:"store"`
	RestartChecked bool            `json:"restartChecked"`
	Protocol       string          `json:"protocol"`
	Status         proposal.Status `json:"status"`
	Reused         bool            `json:"reused"`
	ChangedBody    string          `json:"changedBody"`
}

func ProposalDemo(parent context.Context) (ProposalReport, error) {
	return runProposalDemo(parent, launch{Enrollment: demoIdentity()})
}

// ProposalDatabaseDemo only accepts the socket of a disposable test cluster.
func ProposalDatabaseDemo(parent context.Context) (ProposalReport, error) {
	in := launch{Enrollment: demoIdentity(), Socket: os.Getenv("PGHOST"), Password: os.Getenv("PGPASSWORD")}
	if !testSocket.MatchString(in.Socket) || in.Password == "" {
		return ProposalReport{}, proposal.ErrEnrollment
	}
	return runProposalDemo(parent, in)
}

func runProposalDemo(parent context.Context, in launch) (ProposalReport, error) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	client, err := connectProposals(ctx, in)
	if err != nil {
		return ProposalReport{}, err
	}
	defer func() {
		if client != nil {
			client.Close()
		}
	}()
	out := ProposalReport{Store: "memory"}
	out.Protocol = client.InitializeResult().ProtocolVersion
	call := func(name string, input any) (proposal.Status, error) {
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
		if err != nil || res.IsError {
			return proposal.Status{}, errors.New("unexpected proposal response")
		}
		data, err := json.Marshal(res.StructuredContent)
		if err != nil {
			return proposal.Status{}, err
		}
		return strictjson.Decode[proposal.Status](bytes.NewReader(data))
	}
	note := proposal.Note{Ticket: "T-42", Visibility: "internal", Body: "Reviewed"}
	out.Status, err = call("propose_note", note)
	if err != nil || out.Status.Operation == "" || out.Status.State != "PENDING" || out.Status.Claimed {
		return ProposalReport{}, errors.New("missing pending proposal")
	}
	same, err := call("propose_note", note)
	if err != nil || same != out.Status {
		return ProposalReport{}, errors.New("unstable proposal handle")
	}
	out.Reused = true
	note.Body += " "
	rejected, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "propose_note", Arguments: note})
	if err != nil || !rejected.IsError {
		return ProposalReport{}, errors.New("changed body was accepted")
	}
	fields, ok := rejected.StructuredContent.(map[string]any)
	if !ok || fields["code"] != "binding_mismatch" {
		return ProposalReport{}, errors.New("unexpected rejection code")
	}
	out.ChangedBody = "binding_mismatch"
	for _, name := range []string{"note_status", "execute_note", "note_status"} {
		status, err := call(name, proposal.Reference{Operation: out.Status.Operation})
		if err != nil || status != out.Status {
			return ProposalReport{}, errors.New("pending state changed")
		}
	}
	if in.Socket != "" {
		out.Store = "postgres"
		client.Close()
		client, err = connectProposals(ctx, in)
		if err != nil {
			return ProposalReport{}, err
		}
		after, err := call("note_status", proposal.Reference{Operation: out.Status.Operation})
		if err != nil || after != out.Status {
			return ProposalReport{}, errors.New("missing proposal after gateway restart")
		}
		out.RestartChecked = true
	}
	return out, nil
}
