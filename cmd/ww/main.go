// Command ww runs a local verifier or the synthetic MCP fixture lab.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"writewitness.local/ww/internal/lab"
	"writewitness.local/ww/internal/policy"
	"writewitness.local/ww/internal/verify"
)

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && (args[0] == "review" || args[0] == "decide") {
		return operator(args, out)
	}
	if len(args) == 2 && (args[0] == "_gateway" || args[0] == "_fixture" || args[0] == "_proposals" || args[0] == "_dbfixture") {
		return lab.Child(context.Background(), args[0], args[1])
	}
	if len(args) == 1 {
		switch args[0] {
		case "walkthrough":
			rows, err := lab.Walkthrough(context.Background())
			if err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(rows)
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
	return fmt.Errorf("usage: ww check < input.json | ww demo | ww proposal-demo | ww proposal-demo-db | ww policy-check < policy.json | ww review HANDLE | ww decide HANDLE VERSION approve|reject | ww walkthrough (via make walkthrough)")
}
func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ww:", err)
		os.Exit(2)
	}
}
