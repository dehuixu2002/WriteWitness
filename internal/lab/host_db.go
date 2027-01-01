package lab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// HostDB is only a disposable SDK driver. Reviewer and grader never enter the tool surface.
func HostDB(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	var p peers
	defer p.close()
	if err := p.open(ctx, os.Getenv("PGHOST"), false); err != nil {
		return err
	}
	for _, reject := range []bool{true, false} {
		if err := p.hostScenario(ctx, reject); err != nil {
			return err
		}
	}
	return nil
}

func (p *peers) hostScenario(ctx context.Context, reject bool) error {
	e := demoIdentity()
	a := verify.LabApproval()
	n := proposal.Note{Ticket: a.Ticket, Visibility: a.Visibility, Body: a.Body}
	t := &walkTarget{expected: n, mode: "exact"}
	connect := func() (*proposal.Service, *mcp.ClientSession, error) {
		svc, err := proposal.EnrollExecutor(e, p.gateway, t)
		if err != nil {
			return nil, nil, errWalk
		}
		server := proposalServer(svc, fmt.Sprintf(noteSchemaFormat, n.Ticket), "Execute a reviewed operation once.")
		c, s := mcp.NewInMemoryTransports()
		ss, err := server.Connect(ctx, s, nil)
		if err != nil {
			return nil, nil, errWalk
		}
		cs, err := mcp.NewClient(implementation("ww-persistent-driver"), nil).Connect(ctx, c, nil)
		if err != nil {
			ss.Close()
			return nil, nil, errWalk
		}
		return svc, cs, nil
	}
	svc, cs, err := connect()
	if err != nil {
		return err
	}
	defer func() {
		if cs != nil {
			cs.Close()
		}
	}()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 3 {
		return errWalk
	}
	call := func(name string, arg any) proposal.Status {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arg})
		if err != nil || res == nil || res.IsError {
			return proposal.Status{}
		}
		raw, _ := json.Marshal(res.StructuredContent)
		st, _ := strictjson.Decode[proposal.Status](bytes.NewReader(raw))
		return st
	}
	pending := call("propose_note", n)
	t.handle = pending.Operation
	ref := proposal.Reference{Operation: t.handle}
	if pending.State != "PENDING" || t.handle == "" || call("execute_note", ref) != pending || t.calls.Load() != 0 {
		return errWalk
	}
	if err = reviewCard(ctx, p.reviewer, t.handle, e, n, reject); err != nil {
		return err
	}
	if err = p.controller.QueryRow(ctx, "SELECT lab_api.start_window($1,false,7)::text", t.handle).Scan(&t.run); err != nil {
		return errWalk
	}
	t.window, err = readback.Capture(ctx, p.observer, t.run, t.handle)
	if err != nil {
		return errWalk
	}
	st := call("execute_note", ref)
	if st.Operation != t.handle {
		return errWalk
	}
	want := counts{}
	if reject {
		if st.State != "DENIED" || st.Claimed {
			return errWalk
		}
	} else {
		if !st.Claimed || st.State != "DISPATCHING" {
			return errWalk
		}
		result, err := svc.Inspect(ctx, t.handle, t.window, p.observer)
		if err != nil || result.Verdict != verify.Confirmed {
			return errWalk
		}
		want = counts{1, 1}
		if err = cs.Close(); err != nil {
			return errWalk
		}
		_, cs, err = connect()
		if err != nil {
			return err
		}
		fresh := call("note_status", ref)
		if fresh.Operation != t.handle || fresh.State != verify.Confirmed || !fresh.Claimed || call("execute_note", ref) != fresh {
			return errWalk
		}
	}
	got, err := p.counts(ctx, t)
	if err != nil || got != want {
		return errWalk
	}
	return nil
}
