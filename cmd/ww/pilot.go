package main

import (
	"fmt"
	"io"

	"writewitness.local/ww/internal/pilot"
)

func runPilot(args []string, out io.Writer) error {
	source := pilot.SourceScripted
	outDir := "artifacts/pilot"
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return exitError{code: 2, msg: "missing flag value for pilot"}
		}
		switch args[i] {
		case "--source":
			source = args[i+1]
		case "--out-dir":
			outDir = args[i+1]
		default:
			return exitError{code: 2, msg: fmt.Sprintf("unknown flag %q", args[i])}
		}
		i++
	}
	rep, err := pilot.Run(pilot.Options{Source: source})
	if err != nil {
		return exitError{code: 2, msg: err.Error()}
	}
	if err := pilot.WriteReport(outDir, rep); err != nil {
		return exitError{code: 2, msg: err.Error()}
	}
	fmt.Fprintf(out, "pilot source=%s status=%s completed=%d safely_blocked=%d failed=%d skipped=%d external_calls=%d out=%s\n",
		rep.Source, rep.OverallStatus, rep.CompletedTasks, rep.SafelyBlockedTasks, rep.FailedTasks, rep.SkippedTasks, rep.ExternalCalls, outDir)
	if rep.OverallStatus == "fail" {
		return exitError{code: 1, msg: "pilot failed"}
	}
	return nil
}
