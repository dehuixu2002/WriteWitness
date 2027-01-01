package lab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Run struct {
	Scenario  string   `json:"scenario"`
	Operation string   `json:"operation"`
	Requests  int      `json:"requests"`
	Protocol  string   `json:"outerProtocol"`
	Decision  decision `json:"decision"`
	Calls     int      `json:"targetCalls"`
	Effects   int      `json:"targetRows"`
	Truth     string   `json:"truthVisibility"`
	InnerRPC  string   `json:"innerRPC"`
}

type Report struct {
	Schema string `json:"schema"`
	SDK    string `json:"sdk"`
	Runs   []Run  `json:"runs"`
}

func Demo(ctx context.Context) (Report, error) {
	report := Report{Schema: "ww.lab-report.v1"}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, m := range info.Deps {
			if m.Path == "github.com/modelcontextprotocol/go-sdk" {
				report.SDK = m.Version
			}
		}
	}
	for _, mode := range []string{"internal", "public", "masked-internal", "masked-public", "lost-reply", "exit-before", "exit-after", "refused", "race"} {
		run, err := exercise(ctx, mode)
		if err != nil {
			return Report{}, fmt.Errorf("%s: %w", mode, err)
		}
		report.Runs = append(report.Runs, run)
	}
	return report, nil
}

func exercise(parent context.Context, mode string) (Run, error) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	r, w, err := os.Pipe()
	if err != nil {
		return Run{}, err
	}
	defer r.Close()
	cs, err := connect(ctx, "_gateway", mode, "execute_note", w)
	w.Close()
	if err != nil {
		return Run{}, err
	}
	defer func() {
		if cs != nil {
			cs.Close()
		}
	}()
	run := Run{Scenario: mode, Operation: verify.LabApproval().Operation, Requests: 1, Protocol: cs.InitializeResult().ProtocolVersion}
	if mode == "race" {
		run.Requests = 32
	}
	// Three negative probes are excluded from the valid-submission count.
	for _, bad := range []any{handle{"foreign"}, map[string]any{"operation": 7}, map[string]any{"operation": run.Operation, "visibility": "public"}} {
		res, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "execute_note", Arguments: bad})
		if e != nil || !res.IsError {
			return Run{}, errors.New("expected a structured rejection")
		}
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	answers := make([]decision, run.Requests)
	errs := make([]error, run.Requests)
	for i := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			res, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "execute_note", Arguments: handle{run.Operation}})
			if e != nil {
				errs[i] = e
				return
			}
			if res.IsError {
				errs[i] = errors.New("gateway rejected lab handle")
				return
			}
			b, e := json.Marshal(res.StructuredContent)
			if e == nil {
				e = json.Unmarshal(b, &answers[i])
			}
			errs[i] = e
		}()
	}
	close(start)
	wg.Wait()
	for i, a := range answers {
		if errs[i] != nil {
			return Run{}, errs[i]
		}
		if a != answers[0] || a.Request == "" || a.Result.Verdict == "" {
			return Run{}, errors.New("inconsistent or empty decisions")
		}
	}
	// The test supervisor can only join the count after the decision is frozen.
	run.Decision = answers[0]
	cs.Close()
	cs = nil
	if err = r.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return Run{}, err
	}
	stream := json.NewDecoder(io.LimitReader(r, verify.MaxBytes))
	for {
		var f fact
		err = stream.Decode(&f)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Run{}, err
		}
		run.Calls++
		run.Effects += f.Rows
		run.Truth = f.Visibility
		run.InnerRPC = f.RPC
	}
	if run.Calls != 1 {
		return Run{}, fmt.Errorf("unexpected number of fixture invocations: %d", run.Calls)
	}
	return run, nil
}
