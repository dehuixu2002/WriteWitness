// Command ww runs a local verifier or the synthetic MCP fixture lab.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/faultmatrix"
	"github.com/dehuixu2002/WriteWitness/internal/lab"
	"github.com/dehuixu2002/WriteWitness/internal/mutation"
	"github.com/dehuixu2002/WriteWitness/internal/pilot"
	"github.com/dehuixu2002/WriteWitness/internal/policy"
	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 2 && args[0] == "pilot-selector" {
		return pilot.SelectSteps(in, out, args[1], os.Getenv("WW_LOCAL_MODEL"), os.Getenv("WW_LOCAL_DIGEST"))
	}
	if len(args) == 1 && args[0] == "host-bridge" {
		return hostBridge(in, out)
	}
	if len(args) == 3 && args[0] == "recover" {
		n, err := lab.Recover(context.Background(), args[1], args[2])
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(map[string]int{"recorded": n})
	}
	if len(args) > 0 && (args[0] == "review" || args[0] == "decide" || args[0] == "acknowledge") {
		return operator(args, out)
	}
	if len(args) == 4 && args[0] == "_fault_barrier" {
		conc := 1
		fmt.Sscanf(args[3], "%d", &conc)
		return faultmatrix.RunBarrierChild(args[1], args[2], conc)
	}
	if len(args) == 4 && args[0] == "_fault_recover" {
		return faultmatrix.RunBarrierRecover(args[1], args[2], args[3])
	}
	if len(args) >= 1 && args[0] == "pilot" {
		return runPilot(args[1:], out)
	}
	if len(args) >= 1 && args[0] == "perf" {
		return runPerf(args[1:], out)
	}
	if len(args) >= 1 && args[0] == "fault-matrix" {
		return runFaultMatrix(args[1:], out)
	}
	if len(args) == 1 && args[0] == "host-db-lab" {
		return lab.HostDB(context.Background())
	}
	if len(args) == 1 && args[0] == "host-stdio" {
		return serveHostStdio(context.Background())
	}
	if len(args) >= 1 && args[0] == "policy-replay" {
		return runPolicyReplay(args[1:], in, out)
	}
	if len(args) >= 1 && args[0] == "verify-report" {
		return runVerifyReport(args[1:], out)
	}
	if len(args) == 2 && args[0] == "_demo_fixture" {
		return serveDemoFixture(context.Background(), args[1])
	}
	if len(args) == 1 && args[0] == "demo-serve" {
		return serveDemo()
	}
	if len(args) == 1 && args[0] == "demo-health" {
		return demoHealth()
	}
	if len(args) == 2 && (args[0] == "_gateway" || args[0] == "_fixture" || args[0] == "_proposals" || args[0] == "_dbfixture") {
		return lab.Child(context.Background(), args[0], args[1])
	}
	if (len(args) == 1 || (len(args) == 2 && args[1] == "--journal")) && args[0] == "walkthrough" {
		rows, histories, err := lab.Walkthrough(context.Background())
		if err != nil {
			return err
		}
		enc := json.NewEncoder(out)
		if len(args) == 2 {
			for _, h := range histories {
				if _, err := fmt.Fprint(out, "WW_HISTORY "); err != nil {
					return err
				}
				if err := enc.Encode(h); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprint(out, "WW_WALK "); err != nil {
				return err
			}
		}
		return enc.Encode(rows)
	}
	if len(args) == 1 {
		switch args[0] {
		case "replay":
			h, err := strictjson.Decode[proposal.History](in)
			if err != nil {
				return proposal.ErrHistory
			}
			ops, err := proposal.Replay(h)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return enc.Encode(struct {
				Mode       string                `json:"mode"`
				Timeline   proposal.History      `json:"timeline"`
				Operations []proposal.Projection `json:"operations"`
			}{"replay", h, ops})
		case "check":
			v, err := verify.Decode(in)
			if err != nil {
				return err
			}
			result, err := verify.Evaluate(v)
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(result)
		case "policy-check":
			p, err := policy.Compile(in)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return enc.Encode(p.Simulate())
		case "proposal-demo", "proposal-demo-db":
			demo := lab.ProposalDemo
			if args[0] == "proposal-demo-db" {
				demo = lab.ProposalDatabaseDemo
			}
			result, err := demo(context.Background())
			if err != nil {
				return err
			}
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return enc.Encode(result)
		case "mutate":
			rep := mutation.Run(mutation.DefaultSuite(), mutation.DefaultCandidates())
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			if err := enc.Encode(rep); err != nil {
				return err
			}
			switch rep.Status {
			case mutation.StatusPass:
				return nil
			case mutation.StatusFail:
				return exitError{code: 1, msg: "mutation suite regression detected"}
			default:
				return exitError{code: 2, msg: "mutation suite invalid or incomplete"}
			}
		case "demo":
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			result, err := lab.Demo(ctx)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return enc.Encode(result)
		}
	}
	return fmt.Errorf("usage: ww check < input.json | ww replay < history.json | ww mutate | ww verify-report [--out-dir DIR] [--source SRC] [--revision REV] | ww policy-replay --candidate PATH [--facts PATH] [--baseline PATH] [--format json|table] | ww host-stdio | ww fault-matrix [--mode smoke|full] [--seed N] [--out-dir DIR] | ww perf [--mode smoke|plan|full] [--confirm-long] [--out-dir DIR] | ww pilot [--source scripted|local-model|paid|replay] [--out-dir DIR] | ww demo | ww demo-serve | ww demo-health | ww proposal-demo | ww proposal-demo-db | ww policy-check < policy.json | ww recover WORKSPACE RUN | ww review HANDLE | ww acknowledge HANDLE VERSION | ww decide HANDLE VERSION approve|reject | ww walkthrough (via make walkthrough)")
}

type exitError struct {
	code int
	msg  string
}

func (e exitError) Error() string { return e.msg }

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ww:", err)
		if ee, ok := err.(exitError); ok {
			os.Exit(ee.code)
		}
		os.Exit(2)
	}
}
