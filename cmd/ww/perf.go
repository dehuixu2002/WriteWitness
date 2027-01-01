package main

import (
	"fmt"
	"io"

	"github.com/dehuixu2002/WriteWitness/internal/perf"
)

func runPerf(args []string, out io.Writer) error {
	mode := "smoke"
	outDir := "artifacts/perf"
	confirmLong := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--confirm-long":
			confirmLong = true
		case "--mode":
			if i+1 >= len(args) {
				return exitError{code: 2, msg: "missing value for --mode"}
			}
			mode = args[i+1]
			i++
		case "--out-dir":
			if i+1 >= len(args) {
				return exitError{code: 2, msg: "missing value for --out-dir"}
			}
			outDir = args[i+1]
			i++
		default:
			return exitError{code: 2, msg: fmt.Sprintf("unknown flag %q", args[i])}
		}
	}
	if mode != "smoke" && mode != "plan" && mode != "full" && mode != "reduced" {
		return exitError{code: 2, msg: "--mode must be smoke, reduced, plan, or full"}
	}
	if mode == "full" && !confirmLong {
		return exitError{code: 2, msg: "full matrix takes at least 6 hours (288 cells x 75s); pass --confirm-long to run or --mode plan to print the plan"}
	}
	sha, dirty := gitMeta()
	rep, err := perf.Run(perf.Options{Mode: mode, SourceSHA: sha, DirtyTree: dirty})
	if err != nil {
		return exitError{code: 2, msg: "perf benchmark failed"}
	}
	if err := perf.WriteReport(outDir, rep); err != nil {
		return exitError{code: 2, msg: "failed to write perf report"}
	}
	fmt.Fprintf(out, "perf mode=%s status=%s cells=%d micro=%d full_plan=%d_cells_%.2fh out=%s\n",
		rep.Mode, rep.Status, len(rep.Cells), len(rep.Micro), rep.FullPlan.Cells, rep.FullPlan.TotalEstimatedHours, outDir)
	if rep.ExitCode != 0 {
		return exitError{code: rep.ExitCode, msg: "perf benchmark invalid or failed"}
	}
	return nil
}
