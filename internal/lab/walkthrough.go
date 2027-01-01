package lab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errWalk = errors.New("walkthrough requires the disposable lab launcher")

// These credentials are issued inside one disposable cluster. The supervisor
// passes only role-specific credentials to each child, over a private pipe.
type peers struct {
	gateway, reviewer, controller, writer, observer, grader *pgx.Conn
}

// Recover starts with only a journal login and an independent observer.
func Recover(ctx context.Context, workspace, run string) (int, error) {
	var p peers
	defer p.close()
	if err := p.open(ctx, os.Getenv("PGHOST"), true); err != nil {
		return 0, err
	}
	return proposal.Recover(ctx, p.gateway, p.observer, workspace, run, 8)
}

func (p *peers) open(ctx context.Context, host string, recoveryOnly bool) error {
	if os.Getenv("WW_DISPOSABLE") != "yes" || !labHost(host) {
		return errWalk
	}
	for _, r := range []struct {
		dst           **pgx.Conn
		user, db, key string
	}{
		{&p.gateway, "service_gateway", "ww_journal", "PGPASSWORD"},
		{&p.reviewer, "review_a", "ww_journal", "WW_TEST_REVIEW"},
		{&p.controller, "service_controller", "ww_ticket", "WW_TEST_CONTROL"},
		{&p.writer, "service_fixture", "ww_ticket", "WW_TEST_WRITER"},
		{&p.observer, "service_observer", "ww_ticket", "WW_TEST_OBSERVER"},
		{&p.grader, "service_grader", "ww_ticket", "WW_TEST_GRADER"},
	} {
		if recoveryOnly && r.dst != &p.gateway && r.dst != &p.observer {
			continue
		}
		pass := os.Getenv(r.key)
		if pass == "" || len(pass) > 128 {
			return errWalk
		}
		cfg, err := pgx.ParseConfig("host=/tmp port=5432 sslmode=disable connect_timeout=5")
		if err != nil {
			return errWalk
		}
		cfg.Host, cfg.User, cfg.Database, cfg.Password = host, r.user, r.db, pass
		*r.dst, err = pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			return fmt.Errorf("walkthrough: %s unavailable", r.user)
		}
	}
	return nil
}

func (p *peers) close() {
	for _, c := range []*pgx.Conn{p.gateway, p.reviewer, p.controller, p.writer, p.observer, p.grader} {
		if c != nil {
			_ = c.Close(context.Background())
		}
	}
}

// Scripted review verifies the immutable card before invoking the same
// versioned decision function as ww decide. No provider or human is involved.
func reviewCard(ctx context.Context, db *pgx.Conn, handle string, e proposal.Enrollment, expected proposal.Note, reject bool) error {
	card, err := proposal.Review(ctx, db, handle)
	if err != nil || card.Version != 1 || card.State != "PENDING" || card.Epoch != e.PolicyEpoch {
		return errors.New("missing review card")
	}
	if card.Enrollment != e || card.Note != expected {
		return errors.New("review snapshot mismatch")
	}
	choice, want := "approve", "APPROVED"
	if reject {
		choice, want = "reject", "DENIED"
	}
	state, err := proposal.Decide(ctx, db, handle, card.Version, choice)
	if err != nil || state != want {
		return errors.New("review failed")
	}
	return nil
}

func gatewayCall(ctx context.Context, in launch, name string, args any) (proposal.Status, error) {
	client, err := connectProposals(ctx, in)
	if err != nil {
		return proposal.Status{}, errors.New("MCP connection failed")
	}
	defer client.Close()
	res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || res == nil || res.IsError {
		return proposal.Status{}, errors.New("MCP request failed")
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return proposal.Status{}, errWalk
	}
	return strictjson.Decode[proposal.Status](bytes.NewReader(raw))
}

// Walkthrough runs only in the disposable database harness. Freeze each
// observation before asking the independent grader for the physical row count.
func Walkthrough(parent context.Context) ([]WalkRow, []proposal.History, error) {
	ctx, cancel := context.WithTimeout(parent, 150*time.Second)
	defer cancel()
	var p peers
	defer p.close()
	if err := p.open(ctx, os.Getenv("PGHOST"), false); err != nil {
		return nil, nil, err
	}
	var report []WalkRow
	var histories []proposal.History
	for _, spec := range walkCases {
		e := demoIdentity()
		row, err := p.runCase(ctx, spec.name, e)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", spec.name, err)
		}
		if err := spec.check(row); err != nil {
			return nil, nil, err
		}
		h, err := p.checkReplay(ctx, e, row)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", spec.name, err)
		}
		report = append(report, row)
		histories = append(histories, h)
	}
	return report, histories, nil
}

func (p *peers) checkReplay(ctx context.Context, e proposal.Enrollment, row WalkRow) (proposal.History, error) {
	h, err := proposal.ReadHistory(ctx, p.gateway, e.Workspace, e.Run)
	if err != nil {
		return proposal.History{}, err
	}
	ops, err := proposal.Replay(h)
	if err != nil || len(ops) != 1 || ops[0].Operation != row.Operation {
		return proposal.History{}, proposal.ErrHistory
	}
	op := ops[0]
	var version int
	var state string
	err = p.gateway.QueryRow(ctx, "SELECT version,state FROM journal.proposal_status WHERE handle=$1::text::uuid",
		row.Operation).Scan(&version, &state)
	if err != nil || op.State != state || op.Version != version || (op.Claimed && op.Reason != row.Reason) {
		return proposal.History{}, errors.New("replay differs from journal status")
	}
	return h, nil
}

func (p *peers) runCase(ctx context.Context, name string, e proposal.Enrollment) (WalkRow, error) {
	contract := verify.LabContract()
	if name == "alternate" {
		e.Verifier, e.Task = "verifier.alt", "note-17"
		contract.Approval.Ticket, contract.Approval.Body = "T-17", "Checked"
		contract.Version = 12
	}
	e.TargetVersion = int64(contract.Version)
	a := contract.Approval
	note := proposal.Note{Ticket: a.Ticket, Visibility: a.Visibility, Body: a.Body}
	if name == "expired" {
		e.ExpiresAt = time.Now().Add(4 * time.Second).Unix()
	}
	in := launch{Contract: contract, Enrollment: e, Socket: os.Getenv("PGHOST"), Password: os.Getenv("PGPASSWORD")}
	t := &walkTarget{expected: note, mode: name, reply: "blocked"}
	svc, err := proposal.EnrollExecutorWithContract(e, p.gateway, t, contract)
	if err != nil {
		return WalkRow{}, errWalk
	}
	body, _ := json.Marshal(note)
	var pending proposal.Status
	if name == "exact" || name == "restart" || name == "denied" || name == "alternate" {
		pending, err = gatewayCall(ctx, in, "propose_note", note)
	} else {
		pending, err = svc.Call(ctx, "propose_note", body)
	}
	if err != nil || pending.State != "PENDING" || pending.Claimed {
		return WalkRow{}, errors.New("proposal failed")
	}
	handle := pending.Operation
	ref := proposal.Reference{Operation: handle}
	raw, _ := json.Marshal(ref)
	if pre, err := svc.Call(ctx, "execute_note", raw); err != nil || pre != pending {
		return WalkRow{}, errors.New("pending gate failed")
	}
	if err := reviewCard(ctx, p.reviewer, handle, e, note, name == "denied"); err != nil {
		return WalkRow{}, err
	}
	approved, err := svc.Call(ctx, "note_status", raw)
	want := "APPROVED"
	if name == "denied" {
		want = "DENIED"
	}
	if err != nil || approved.State != want || approved.Claimed {
		return WalkRow{}, errors.New("unexpected approval status")
	}
	t.handle = handle
	mask := name == "masked-internal" || name == "masked-public"
	if err = p.controller.QueryRow(ctx, "SELECT lab_api.start_window($1,$2,$3)::text", handle, mask, contract.Version).Scan(&t.run); err != nil {
		return WalkRow{}, errors.New("window setup failed")
	}
	t.window, err = readback.CaptureWithContract(ctx, p.observer, t.run, handle, contract)
	if err != nil {
		return WalkRow{}, err
	}
	row := WalkRow{Scenario: name, Operation: handle, Attempts: 2}
	var before *counts
	switch name {
	case "denied":
		for range 2 {
			st, err := svc.Call(ctx, "execute_note", raw)
			if err != nil || st != approved {
				return WalkRow{}, errors.New("rejected operation changed")
			}
		}
		// Rejection is not evidence of an empty target. Only a separate
		// final read can establish that. The journal remains DENIED.
		if open := t.window.Inspect(ctx, p.observer); open.Verdict != verify.Unknown {
			return WalkRow{}, errors.New("premature absence verdict")
		}
		if err := sealWindow(ctx, p.writer, t.run, handle); err != nil {
			return WalkRow{}, err
		}
		result := t.window.Inspect(ctx, p.observer)
		row.State, row.Reason = result.Verdict, result.Reason
		t.reply = "denied"
	case "changed", "wrong":
		// Nobody can replace approved arguments when presenting a handle.
		inject := map[string]string{"operation": handle}
		if name == "changed" {
			inject["visibility"] = "public"
		} else {
			inject["ticket"] = "T-99"
		}
		invalid, _ := json.Marshal(inject)
		for range 2 {
			if _, err = svc.Call(ctx, "execute_note", invalid); err != proposal.ErrInvalid {
				return WalkRow{}, errors.New("substitution accepted")
			}
		}
		st, err := svc.Call(ctx, "note_status", raw)
		if err != nil || st != approved {
			return WalkRow{}, errors.New("approval consumed")
		}
		row.State, row.Reason = st.State, "invalid_arguments"
	case "expired":
		timer := time.NewTimer(time.Until(time.Unix(e.ExpiresAt, 0)) + 100*time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return WalkRow{}, errors.New("deadline exceeded")
		case <-timer.C:
		}
		for range 2 {
			if _, err = svc.Call(ctx, "execute_note", raw); err != proposal.ErrExpired {
				return WalkRow{}, errors.New("expired task accepted")
			}
		}
		if err = p.gateway.QueryRow(ctx, "SELECT state FROM journal.proposal_status WHERE handle=$1::text::uuid", handle).Scan(&row.State); err != nil {
			return WalkRow{}, errWalk
		}
		row.Reason = "task_expired"
	default:
		count := 1
		if name == "race" {
			count = 32
		}
		row.Attempts = count + 1
		if err = executeBatch(ctx, svc, raw, count); err != nil {
			return WalkRow{}, err
		}
		src := p.observer
		if name == "before" || name == "after" {
			src = nil
		}
		result, err := svc.Inspect(ctx, handle, t.window, src)
		if err != nil {
			return WalkRow{}, errors.New("inspection failed")
		}
		row.State, row.Reason = result.Verdict, result.Reason
		st, err := svc.Call(ctx, "note_status", raw)
		if err != nil || st.State != row.State || !st.Claimed {
			return WalkRow{}, errors.New("missing durable outcome")
		}
		frozen, err := p.counts(ctx, t)
		if err != nil {
			return WalkRow{}, err
		}
		before = &frozen
		if name == "restart" {
			fresh, err := gatewayCall(ctx, in, "note_status", ref)
			if err != nil || fresh != st {
				return WalkRow{}, errors.New("restart lost outcome")
			}
		}
		again, err := svc.Call(ctx, "execute_note", raw)
		if err != nil || again != st {
			return WalkRow{}, errors.New("repeat changed outcome")
		}
	}
	final, err := p.counts(ctx, t)
	if err != nil {
		return WalkRow{}, err
	}
	if before != nil && *before != final {
		return WalkRow{}, errors.New("repeat changed fixture counts")
	}
	row.Reply, row.Calls, row.Effects = t.reply, final.calls, final.effects
	return row, nil
}

type counts struct{ calls, effects int }

func (p *peers) counts(ctx context.Context, t *walkTarget) (counts, error) {
	c := counts{calls: int(t.calls.Load())}
	if err := p.grader.QueryRow(ctx, `SELECT count(*) FROM target.changes
       WHERE run_id=$1::text::uuid AND operation_id=$2`, t.run, t.handle).Scan(&c.effects); err != nil {
		return counts{}, errors.New("grader unavailable")
	}
	return c, nil
}

func executeBatch(ctx context.Context, s *proposal.Service, raw []byte, n int) error {
	start := make(chan struct{})
	results := make(chan error, n)
	for range n {
		go func() {
			<-start
			st, err := s.Call(ctx, "execute_note", raw)
			if err == proposal.ErrUncertain && n == 1 {
				err = nil
			} else if err != nil || !st.Claimed || st.State != "DISPATCHING" {
				err = errors.New("dispatch failed")
			}
			results <- err
		}()
	}
	close(start)
	var failure error
	for range n {
		if err := <-results; err != nil {
			failure = err
		}
	}
	return failure
}
