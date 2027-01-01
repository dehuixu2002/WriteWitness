package main

import (
	"fmt"
	"io"
	"os"

	"github.com/dehuixu2002/WriteWitness/internal/pilot"
)

func runPilot(args []string, out io.Writer) error {
	var replay string
	source := pilot.SourceScripted
	outDir := "artifacts/pilot"
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return exitError{code: 2, msg: "missing flag value for pilot"}
		}
		switch args[i] {
		case "--replay":
			replay = args[i+1]
		case "--source":
			source = args[i+1]
		case "--out-dir":
			outDir = args[i+1]
		default:
			return exitError{code: 2, msg: fmt.Sprintf("unknown flag %q", args[i])}
		}
		i++
	}
	opts := pilot.Options{Source: source}
	var err error
	switch source {
	case pilot.SourceLocal:
		if os.Getenv("WW_LOCAL_MODEL") != "" {
			opts.Adapter, err = pilot.Local(os.Getenv("WW_LOCAL_MODEL"), os.Getenv("WW_LOCAL_DIGEST"))
			if err == nil {
				opts.Budget, err = pilot.PilotLedger(opts.Adapter)
			}
		}
	case pilot.SourceReplay:
		f, e := os.Open(replay)
		if e != nil {
			return exitError{code: 2, msg: "missing replay file"}
		}
		defer f.Close()
		opts.Adapter, err = pilot.Replay(f)
	case pilot.SourceScripted:
		opts.Budget, err = pilot.PilotLedger(nil)
	}
	if err != nil {
		return exitError{code: 2, msg: "invalid pilot configuration"}
	}
	rep, err := pilot.Run(opts)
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
