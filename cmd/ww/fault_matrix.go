package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dehuixu2002/WriteWitness/internal/faultmatrix"
)

func gitMeta() (string, bool) {
	sha := "unknown"
	if out, err := exec.Command("git", "rev-parse", "HEAD").Output(); err == nil {
		sha = strings.TrimSpace(string(out))
	}
	dirty := false
	if out, err := exec.Command("git", "status", "--porcelain").Output(); err == nil {
		dirty = strings.TrimSpace(string(out)) != ""
	}
	return sha, dirty
}

func runFaultMatrix(args []string, out io.Writer) error {
	mode := "smoke"
	var seed int64 = 20261228
	outDir := "artifacts/fault-matrix"
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return exitError{code: 2, msg: "missing flag value for fault-matrix"}
		}
		switch args[i] {
		case "--mode":
			mode = args[i+1]
		case "--seed":
			v, err := strconv.ParseInt(args[i+1], 10, 64)
			if err != nil {
				return exitError{code: 2, msg: "invalid --seed"}
			}
			seed = v
		case "--out-dir":
			outDir = args[i+1]
		default:
			return exitError{code: 2, msg: fmt.Sprintf("unknown flag %q", args[i])}
		}
		i++
	}
	if mode != "smoke" && mode != "full" {
		return exitError{code: 2, msg: "--mode must be smoke or full"}
	}
	exe, err := os.Executable()
	if err != nil {
		return exitError{code: 2, msg: "failed to resolve executable"}
	}
	sha, dirty := gitMeta()
	rep := faultmatrix.Run(faultmatrix.Options{
		Seed:          seed,
		Mode:          mode,
		SubprocessBin: exe,
		SourceSHA:     sha,
		DirtyTree:     dirty,
		PredictionsTo: filepath.Join(outDir, "predictions.jsonl"),
	})
	if err := faultmatrix.WriteReport(outDir, rep); err != nil {
		return exitError{code: 2, msg: "failed to write fault matrix report"}
	}
	fmt.Fprintf(out, "fault-matrix mode=%s seed=%d status=%s cells_valid=%d/%d excluded=%d barriers=%d/%d extra_sends=%d fc=%d mc=%d out=%s\n",
		rep.Mode, rep.Seed, rep.Status, rep.Counts.Valid, rep.Counts.Planned, rep.Counts.Excluded,
		rep.BarrierValid, rep.BarrierPlanned, rep.BarrierExtraSends, rep.FalseConfirms, rep.MissedConflicts, outDir)
	if rep.ExitCode != 0 {
		return exitError{code: rep.ExitCode, msg: "fault matrix failed or invalid"}
	}
	return nil
}
