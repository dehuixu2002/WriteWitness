package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/dehuixu2002/WriteWitness/internal/mutation"
	"github.com/dehuixu2002/WriteWitness/internal/report"
)

func detectRevision() string {
	if rev := strings.TrimSpace(os.Getenv("WW_REPORT_REVISION")); rev != "" {
		return rev
	}
	if sha := strings.TrimSpace(os.Getenv("GITHUB_SHA")); sha != "" {
		if len(sha) > 12 {
			sha = sha[:12]
		}
		return sha
	}
	cmd := exec.Command("git", "rev-parse", "--short=12", "HEAD")
	if out, err := cmd.Output(); err == nil {
		if rev := strings.TrimSpace(string(out)); rev != "" {
			return rev
		}
	}
	return report.DefaultRevision
}

func runVerifyReport(args []string, out io.Writer) error {
	outDir := report.DefaultOutDir
	source := report.DefaultSource
	revision := detectRevision()

	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return exitError{code: report.ExitInvalid, msg: "missing flag value for verify-report"}
		}
		switch args[i] {
		case "--out-dir":
			outDir = args[i+1]
		case "--source":
			source = args[i+1]
		case "--revision":
			revision = args[i+1]
		default:
			return exitError{code: report.ExitInvalid, msg: fmt.Sprintf("unknown flag %q", args[i])}
		}
		i++
	}

	// Single official evaluation feeds JSON, JUnit XML, and Markdown together.
	suite := mutation.Run(mutation.DefaultSuite(), mutation.DefaultCandidates())
	bundle := report.Build(suite, report.Meta{Source: source, Revision: revision})
	if err := report.WriteArtifacts(outDir, bundle); err != nil {
		return exitError{code: report.ExitInvalid, msg: "failed to write verification report artifacts"}
	}
	if _, err := out.Write(bundle.JSON); err != nil {
		return exitError{code: report.ExitInvalid, msg: "failed to emit verification report"}
	}
	switch bundle.Report.ExitCode {
	case report.ExitPass:
		return nil
	case report.ExitFail:
		return exitError{code: report.ExitFail, msg: "verification regression report detected failure"}
	default:
		return exitError{code: report.ExitInvalid, msg: "verification regression report invalid or incomplete"}
	}
}
