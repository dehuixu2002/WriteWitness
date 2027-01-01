package main

import (
	"bytes"
	"context"
	"errors"
	"github.com/dehuixu2002/WriteWitness/internal/lab"
	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net"
	"os"
	"time"
)

const hostSocket = "/tmp/ww-host.sock"

func hostMode() bool { return os.Getenv("WW_HOST_PROFILE") == "persistent" }
func hostBridge(in io.Reader, out io.Writer) error {
	if !hostMode() {
		return proposal.ErrDenied
	}
	c, e := net.DialTimeout("unix", hostSocket, 3*time.Second)
	if e != nil {
		return e
	}
	defer c.Close()
	go func() { io.Copy(c, in); c.Close() }()
	_, e = io.Copy(out, c)
	return e
}
func (rt *demoRuntime) startHost(ctx context.Context) error {
	enrollment := demoEnrollment(demoLiveRun, time.Now().Add(30*time.Minute).Unix())
	svc, err := proposal.EnrollWithContract(enrollment, proposal.NewPostgres(rt.gw), verify.LabContract())
	if err != nil {
		return err
	}
	ln, err := net.Listen("unix", hostSocket)
	if err != nil {
		return err
	}
	if os.Chmod(hostSocket, 0600) != nil {
		ln.Close()
		return errors.New("socket permissions")
	}
	go func() { <-ctx.Done(); ln.Close() }()
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			c.SetDeadline(time.Now().Add(30 * time.Minute))
			server := lab.PersistentTools(func(parent context.Context, name string, raw []byte) (proposal.Status, error) {
				rt.mu.Lock()
				defer rt.mu.Unlock()
				ctx, cancel := context.WithTimeout(parent, 15*time.Second)
				defer cancel()
				if name == "propose_note" {
					n, err := strictjson.Decode[proposal.Note](bytes.NewReader(raw))
					a := verify.LabContract().Approval
					if err != nil || n.Body != a.Body {
						return proposal.Status{}, proposal.ErrInvalid
					}
				}
				tool := name
				if name == "execute_note" {
					tool = "note_status"
				}
				st, err := svc.Call(ctx, tool, raw)
				if err != nil {
					return proposal.Status{}, proposal.ErrDenied
				}
				if name == "propose_note" && rt.manifest.LiveOp == "" {
					rt.manifest = demoSeedManifest{Schema: "ww.demo-manifest.v1", Mode: "fresh", Workspace: demoWorkspace, LiveRun: demoLiveRun, LiveOp: st.Operation, Cases: rt.cases, LiveReply: "pending_human_approval"}
					if saveManifest(rt.stateDir, rt.manifest) != nil {
						return proposal.Status{}, proposal.ErrStore
					}
				}
				if st.Operation != rt.manifest.LiveOp || rt.refreshLiveReadOnly(ctx, false) != nil {
					return proposal.Status{}, proposal.ErrStore
				}
				if name == "execute_note" && st.State == "APPROVED" {
					rt.dispatchLocked(ctx)
					st, err = svc.Call(ctx, "note_status", raw)
					if err != nil || !st.Claimed {
						return proposal.Status{}, proposal.ErrUncertain
					}
				}
				return st, nil
			})
			server.Run(ctx, &mcp.IOTransport{Reader: c, Writer: c, MaxLineLength: strictjson.MaxBytes})
			c.Close()
		}
	}()
	return nil
}
