package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/dehuixu2002/WriteWitness/internal/policy"
)

func runPolicyReplay(args []string, in io.Reader, out io.Writer) error {
	var factsPath, basePath, candPath string
	format := "json"
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return exitError{code: 2, msg: "missing flag value for policy-replay"}
		}
		switch args[i] {
		case "--facts":
			factsPath = args[i+1]
		case "--baseline":
			basePath = args[i+1]
		case "--candidate":
			candPath = args[i+1]
		case "--format":
			format = args[i+1]
		default:
			return exitError{code: 2, msg: fmt.Sprintf("unknown flag %q", args[i])}
		}
		i++
	}
	if candPath == "" {
		return exitError{code: 2, msg: "policy-replay requires --candidate PATH"}
	}
	if format != "json" && format != "table" {
		return exitError{code: 2, msg: "policy-replay --format must be json or table"}
	}

	var factsReader io.Reader = in
	if factsPath != "" {
		f, err := os.Open(factsPath)
		if err != nil {
			return exitError{code: 2, msg: "failed to open facts file"}
		}
		defer f.Close()
		factsReader = f
	}
	doc, err := policy.DecodeFacts(factsReader)
	if err != nil {
		return exitError{code: 2, msg: "invalid policy facts input"}
	}

	var basePol *policy.Policy
	if basePath == "" {
		basePol, err = policy.Default()
	} else {
		f, oErr := os.Open(basePath)
		if oErr != nil {
			return exitError{code: 2, msg: "failed to open baseline policy"}
		}
		defer f.Close()
		basePol, err = policy.Compile(f)
	}
	if err != nil {
		return exitError{code: 2, msg: "invalid baseline policy"}
	}

	cf, err := os.Open(candPath)
	if err != nil {
		return exitError{code: 2, msg: "failed to open candidate policy"}
	}
	defer cf.Close()
	candPol, err := policy.Compile(cf)
	if err != nil {
		return exitError{code: 2, msg: "invalid candidate policy"}
	}

	rep := policy.Replay(doc, basePol, candPol)
	if format == "table" {
		_, _ = io.WriteString(out, policy.FormatComparison(rep))
	} else {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return exitError{code: 2, msg: "failed to encode replay report"}
		}
	}
	if !rep.Valid {
		return exitError{code: 2, msg: "policy replay input or baseline contradiction invalid"}
	}
	return nil
}
