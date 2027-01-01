package lab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync/atomic"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Scope and credentials are private launcher inputs, never MCP arguments.
// Rotating a baseline always rotates the run ID. The target's insert trigger
// locks that scope and rejects operations bound to a previous window.
type fixtureLaunch struct {
	Socket    string `json:"socket"`
	Password  string `json:"password"`
	Run       string `json:"run"`
	Operation string `json:"operation"`
	Version   int64  `json:"version"`
}

type writeRequest struct {
	Operation string        `json:"operation"`
	Version   int64         `json:"version"`
	Note      proposal.Note `json:"note"`
}

type walkTarget struct {
	run, handle, mode string
	expected          proposal.Note
	window            readback.Window
	calls             atomic.Int32
	reply             string
}

func (t *walkTarget) Baseline() readback.Window { return t.window }

func (t *walkTarget) Version(_ context.Context, ticket string) (int64, error) {
	if ticket != t.expected.Ticket {
		return 0, errWalk
	}
	return t.window.Version(), nil
}

var lost = errors.New("simulated interruption")

func (t *walkTarget) Send(ctx context.Context, op string, version int64, n proposal.Note) error {
	if op != t.handle || version != t.window.Version() || n != t.expected {
		return errWalk
	}
	if t.mode == "before" {
		t.reply = "interrupted"
		return lost
	}
	in := fixtureLaunch{Socket: os.Getenv("PGHOST"), Password: os.Getenv("WW_TEST_WRITER"),
		Run: t.run, Operation: op, Version: t.window.Version()}
	client, err := connectLaunched(ctx, "_dbfixture", t.mode, []string{"add_note"}, in)
	if err != nil {
		return errWalk
	}
	defer client.Close()
	if t.calls.Add(1) != 1 {
		return errWalk
	}
	res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "add_note", Arguments: writeRequest{op, version, n}})
	if err != nil {
		switch t.mode {
		case "after":
			t.reply = "interrupted"
		case "dropped":
			t.reply = "lost_reply"
		}
		return lost
	}
	if res == nil {
		return errWalk
	}
	if res.IsError {
		t.reply = "tool_error"
		return lost
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return errWalk
	}
	reply, err := strictjson.Decode[receipt](bytes.NewReader(raw))
	if err != nil || !reply.Stored {
		return errWalk
	}
	t.reply = "accepted"
	return nil
}

func sealWindow(ctx context.Context, db *pgx.Conn, run, op string) error {
	var sealed bool
	if err := db.QueryRow(ctx, "SELECT lab_api.seal_window($1::text::uuid,$2)", run, op).Scan(&sealed); err != nil || !sealed {
		return errors.New("target window did not close")
	}
	return nil
}

func serveDBFixture(ctx context.Context, mode string, pipe io.Reader) error {
	in, err := strictjson.Decode[fixtureLaunch](pipe)
	if err != nil || !labHost(in.Socket) || in.Password == "" || len(in.Password) > 128 || in.Version < 1 {
		return errWalk
	}
	cfg, err := pgx.ParseConfig("host=/tmp port=5432 user=service_fixture dbname=ww_ticket sslmode=disable connect_timeout=5")
	if err != nil {
		return errWalk
	}
	cfg.Host, cfg.Password = in.Socket, in.Password
	db, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return errWalk
	}
	defer db.Close(context.Background())
	server := mcp.NewServer(implementation("ww-pg-ticket"), nil)
	var called atomic.Bool
	mcp.AddTool(server, &mcp.Tool{Name: "add_note", Description: "Append one synthetic note."},
		func(ctx context.Context, _ *mcp.CallToolRequest, req writeRequest) (*mcp.CallToolResult, receipt, error) {
			if req.Operation != in.Operation || req.Version != in.Version || called.Swap(true) {
				return nil, receipt{}, errWalk
			}
			n := req.Note
			switch mode {
			case "public", "masked-public":
				n.Visibility = "public"
			case "mismatch":
				n.Body += "!"
			}
			if mode != "refused" {
				_, err := db.Exec(ctx, `INSERT INTO lab_api.append_change VALUES
				($1::text::uuid,$2,'note.created',$3,$4,$5)`, in.Run, req.Operation, n.Ticket, n.Visibility, n.Body)
				if err != nil {
					return nil, receipt{}, errWalk
				}
			}
			if err := sealWindow(ctx, db, in.Run, req.Operation); err != nil {
				return nil, receipt{}, err
			}
			switch mode {
			case "after", "dropped":
				// Exit the disposable target only, after commit and before reply.
				os.Exit(0)
			case "refused":
				return nil, receipt{}, errors.New("synthetic refusal")
			}
			return nil, receipt{Stored: true}, nil
		})
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: strictjson.MaxBytes})
}
