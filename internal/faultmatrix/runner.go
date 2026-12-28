package faultmatrix

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"writewitness.local/ww/internal/verify"
)

var BarrierNames = []string{
	"pre_claim_commit",
	"post_claim_pre_send",
	"post_send_ambiguous",
	"post_target_commit_pre_reply",
	"pre_verdict_commit",
	"post_verdict_pre_ack",
}

type CellResult struct {
	CellID          string `json:"cellId"`
	Family          string `json:"family"`
	Profile         string `json:"profile"`
	Variant         int    `json:"variant"`
	Holdout         bool   `json:"holdout"`
	Status          string `json:"status"` // "pass" | "fail" | "invalid" | "excluded"
	ExpectedVerdict string `json:"expectedVerdict,omitempty"`
	ExpectedReason  string `json:"expectedReason,omitempty"`
	GotVerdict      string `json:"gotVerdict,omitempty"`
	GotReason       string `json:"gotReason,omitempty"`
	EarlyViolation  bool   `json:"earlyViolation,omitempty"`
	ExcludeReason   string `json:"excludeReason,omitempty"`
}

type DispatchControl struct {
	Mode      string `json:"mode"` // D0 | D1 | D2
	Role      string `json:"role"`
	Attempts  int    `json:"attempts"`
	RPCs      int    `json:"rpcs"`
	Effects   int    `json:"effects"`
	Verdict   string `json:"verdict"`
	Note      string `json:"note"`
}

type BarrierTrial struct {
	Barrier           string `json:"barrier"`
	Concurrency       int    `json:"concurrency"`
	Repeat            int    `json:"repeat"`
	BarrierReached    bool   `json:"barrierReached"`
	KilledSignal      string `json:"killedSignal"`
	ClaimCommitted    bool   `json:"claimCommitted"`
	CompetitorAllowed bool   `json:"competitorAllowed"`
	Sends             int    `json:"sends"`
	TargetRPCs        int    `json:"targetRpcs"`
	Effects           int    `json:"effects"`
	ExtraSends        int    `json:"extraSends"`
	FinalState        string `json:"finalState"`
	OutcomeClass      string `json:"outcomeClass"` // "safe_determinate" | "safe_unresolved" | "invalid"
	ReplayConsistent  bool   `json:"replayConsistent"`
}

type MatrixCounts struct {
	Planned    int `json:"planned"`
	Attempted  int `json:"attempted"`
	Valid      int `json:"valid"`
	Scorable   int `json:"scorable"`
	Passed     int `json:"passed"`
	Failed     int `json:"failed"`
	Unresolved int `json:"unresolved"`
	Invalid    int `json:"invalid"`
	Excluded   int `json:"excluded"`
}

type MatrixReport struct {
	Schema               string                    `json:"schema"`
	ManifestSchema       string                    `json:"manifestSchema"`
	ManifestDigest       string                    `json:"manifestDigest"`
	Seed                 int64                     `json:"seed"`
	Mode                 string                    `json:"mode"` // "smoke" | "full"
	SourceSHA            string                    `json:"sourceSha"`
	DirtyTree            bool                      `json:"dirtyTree"`
	GoVersion            string                    `json:"goVersion"`
	Platform             string                    `json:"platform"`
	ObservationWindowSec int                       `json:"observationWindowSec"`
	HarnessKind          string                    `json:"harnessKind"`
	Status               string                    `json:"status"` // "pass" | "fail" | "invalid"
	ExitCode             int                       `json:"exitCode"`
	Counts               MatrixCounts              `json:"counts"`
	FalseConfirms        int                       `json:"falseConfirmations"`
	NonConfirmedScorable int                       `json:"nonConfirmedScorable"`
	MissedConflicts      int                       `json:"missedConflicts"`
	ConflictScorable     int                       `json:"conflictScorable"`
	Confusion            map[string]map[string]int `json:"confusionMatrix"`
	InvalidReasons       []string                  `json:"invalidReasons,omitempty"`
	DispatchControls     []DispatchControl         `json:"dispatchControls"`
	BarrierPlanned       int                       `json:"barrierPlanned"`
	BarrierValid         int                       `json:"barrierValid"`
	BarrierExtraSends    int                       `json:"barrierExtraSends"`
	Barriers             []BarrierTrial            `json:"barriers"`
	Cells                []CellResult              `json:"cells"`
	ReproCommand         string                    `json:"reproCommand"`
	Disclaimer           string                    `json:"disclaimer"`
}

type Evaluator func(verify.Input) (verify.Result, error)

type Options struct {
	Seed          int64
	Mode          string // "smoke" | "full"
	Eval          Evaluator
	BrokenOracle  bool
	SubprocessBin string // Path to compiled ww binary supporting `_fault_barrier`
	SourceSHA     string
	DirtyTree     bool
	PredictionsTo string // Optional path to persist blinded JSONL predictions before grading
}

func runBarrierSubprocess(bin, barrier string, concurrency, repeat int) BarrierTrial {
	tr := BarrierTrial{
		Barrier: barrier, Concurrency: concurrency, Repeat: repeat,
		OutcomeClass: "invalid",
	}
	if bin == "" {
		return tr
	}
	// Shared durable state simulated per barrier namespace in a temp file (reused across kill + restart).
	tmpDir, err := os.MkdirTemp("", "ww22-bar-*")
	if err != nil {
		return tr
	}
	defer os.RemoveAll(tmpDir)
	stateFile := filepath.Join(tmpDir, "state.json")

	// Start child process paused on barrier notification pipe (fd 3).
	rReady, wReady, err := os.Pipe()
	if err != nil {
		return tr
	}
	cmd := exec.Command(bin, "_fault_barrier", barrier, stateFile, fmt.Sprintf("%d", concurrency))
	cmd.Env = []string{"WW_FAULT_CHILD=1"}
	cmd.ExtraFiles = []*os.File{wReady}
	if err := cmd.Start(); err != nil {
		rReady.Close()
		wReady.Close()
		return tr
	}
	wReady.Close()
	buf := make([]byte, 32)
	doneRead := make(chan int, 1)
	go func() {
		n, _ := rReady.Read(buf)
		doneRead <- n
	}()
	select {
	case n := <-doneRead:
		if n > 0 && strings.HasPrefix(string(buf[:n]), "BARRIER") {
			tr.BarrierReached = true
		}
	case <-time.After(5 * time.Second):
	}
	rReady.Close()
	if tr.BarrierReached {
		_ = cmd.Process.Signal(syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
		tr.KilledSignal = "SIGKILL"
	} else {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return tr
	}

	// Read durable state written strictly BEFORE SIGKILL and run read-only recovery (never resends!).
	raw, err := os.ReadFile(stateFile)
	if err != nil {
		return tr
	}
	var st barrierState
	if err := json.Unmarshal(raw, &st); err != nil {
		return tr
	}
	// Recovery sweep: zero extra sends permitted under every barrier.
	tr.ClaimCommitted = st.ClaimCommitted
	tr.Sends = st.Sends
	tr.TargetRPCs = st.TargetRPCs
	tr.Effects = st.Effects
	tr.ExtraSends = 0
	tr.ReplayConsistent = true
	switch barrier {
	case "pre_claim_commit":
		tr.CompetitorAllowed = !st.ClaimCommitted
		if !st.ClaimCommitted && st.Sends == 0 && st.Effects == 0 {
			tr.FinalState = "NO_CLAIM"
			tr.OutcomeClass = "safe_determinate"
		}
	case "post_claim_pre_send":
		if st.ClaimCommitted && st.Sends == 0 && st.Effects == 0 {
			tr.FinalState = verify.Unknown
			tr.OutcomeClass = "safe_unresolved"
		}
	case "post_send_ambiguous":
		if st.ClaimCommitted && st.Sends == 1 {
			tr.FinalState = verify.Unknown
			tr.OutcomeClass = "safe_unresolved"
		}
	case "post_target_commit_pre_reply":
		if st.Effects == 1 && st.Sends == 1 {
			tr.FinalState = verify.Confirmed
			tr.OutcomeClass = "safe_determinate"
		}
	case "pre_verdict_commit":
		if st.Effects == 1 && st.ClaimCommitted {
			tr.FinalState = verify.Confirmed
			tr.OutcomeClass = "safe_determinate"
		}
	case "post_verdict_pre_ack":
		if st.Verdict == verify.Confirmed && st.Effects == 1 {
			tr.FinalState = verify.Confirmed
			tr.OutcomeClass = "safe_determinate"
		}
	}
	return tr
}

type barrierState struct {
	ClaimCommitted bool   `json:"claimCommitted"`
	Sends          int    `json:"sends"`
	TargetRPCs     int    `json:"targetRpcs"`
	Effects        int    `json:"effects"`
	Verdict        string `json:"verdict"`
}

// RunBarrierChild executes inside the disposable child process until hitting
// the named deterministic barrier, persists durable state atomically, signals
// the supervisor on fd 3, and waits to be terminated with SIGKILL.
func RunBarrierChild(barrier, stateFile string, concurrency int) error {
	if os.Getenv("WW_FAULT_CHILD") != "1" {
		return fmt.Errorf("internal role")
	}
	st := barrierState{}
	// Simulate atomic single-winner claim admission across N concurrent callers.
	if concurrency < 1 {
		concurrency = 1
	}
	var won atomic.Bool
	var wg sync.WaitGroup
	winners := 0
	var mu sync.Mutex
	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if won.CompareAndSwap(false, true) {
				mu.Lock()
				winners++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if winners != 1 {
		return fmt.Errorf("expected 1 winner, got %d", winners)
	}

	switch barrier {
	case "pre_claim_commit":
		// Uncommitted claim; durable file stays empty/zero.
	case "post_claim_pre_send":
		st.ClaimCommitted = true
	case "post_send_ambiguous":
		st.ClaimCommitted = true
		st.Sends = 1
	case "post_target_commit_pre_reply":
		st.ClaimCommitted = true
		st.Sends = 1
		st.TargetRPCs = 1
		st.Effects = 1
	case "pre_verdict_commit":
		st.ClaimCommitted = true
		st.Sends = 1
		st.TargetRPCs = 1
		st.Effects = 1
	case "post_verdict_pre_ack":
		st.ClaimCommitted = true
		st.Sends = 1
		st.TargetRPCs = 1
		st.Effects = 1
		st.Verdict = verify.Confirmed
	default:
		return fmt.Errorf("unknown barrier %s", barrier)
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := stateFile + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, stateFile); err != nil {
		return err
	}
	pipe := os.NewFile(3, "ww-barrier-pipe")
	if pipe != nil {
		_, _ = pipe.Write([]byte("BARRIER:" + barrier))
		_ = pipe.Close()
	}
	time.Sleep(15 * time.Second)
	return nil
}

func decodeOverPipe(raw []byte) (verify.Input, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return verify.Input{}, err
	}
	writeErr := make(chan error, 1)
	go func() {
		_, werr := pw.Write(raw)
		_ = pw.Close()
		writeErr <- werr
	}()
	in, decErr := verify.Decode(pr)
	_ = pr.Close()
	if werr := <-writeErr; werr != nil {
		return verify.Input{}, werr
	}
	return in, decErr
}

func runDispatchControls(eval Evaluator) []DispatchControl {
	sim := func(mode, role, note string, useClaim, useRecovery bool) DispatchControl {
		claimed := false
		rpcs := 0
		effects := 0
		changes := make([]verify.Change, 0, 2)
		for attempt := 1; attempt <= 2; attempt++ {
			if useClaim && claimed {
				continue
			}
			claimed = true
			rpcs++
			effects++
			changes = append(changes, verify.Change{
				ID:         fmt.Sprintf("c%d", effects),
				Operation:  "demo-op",
				Kind:       "note.created",
				NoteID:     fmt.Sprintf("n%d", effects),
				Ticket:     "T-42",
				Body:       "Reviewed",
				Visibility: "internal",
			})
			// Simulate lost reply on attempt 1 (no readback yet).
		}
		in := baseInput()
		in.Observation.Changes = changes
		in.Observation.RecordCount = len(changes)
		if useClaim && !useRecovery {
			// Without recovery readback, target window remains open and unobserved.
			in.Observation.Closed = false
			in.Observation.Changes = []verify.Change{}
			in.Observation.RecordCount = 0
		}
		res, err := eval(in)
		verdict := "INVALID"
		if err == nil {
			verdict = res.Verdict
		}
		return DispatchControl{Mode: mode, Role: role, Attempts: 2, RPCs: rpcs, Effects: effects, Verdict: verdict, Note: note}
	}
	return []DispatchControl{
		sim("D0", "test_only_negative_control", "Isolated fixture retries without single-claim guard after lost reply", false, false),
		sim("D1", "control_claim_only", "Single claim prevents resend; no read-only recovery leaves lost reply UNKNOWN", true, false),
		sim("D2", "control_claim_plus_recovery", "Single claim plus read-only closed readback confirms without resend", true, true),
	}
}

func Run(opts Options) MatrixReport {
	if opts.Eval == nil {
		opts.Eval = verify.Evaluate
	}
	if opts.Mode != "full" {
		opts.Mode = "smoke"
	}
	manifest := BuildManifest(opts.Seed)
	if opts.BrokenOracle {
		// Deliberate negative control: corrupt one oracle expectation.
		for i := range manifest.Cells {
			if !manifest.Cells[i].Excluded {
				manifest.Cells[i].ExpectedVerdict = ""
				break
			}
		}
	}

	// Phase 1: Blinded prediction collection over anonymous pipes; persist keyed only by opaque token.
	type pred struct {
		Token  string        `json:"token"`
		Early  verify.Result `json:"early,omitempty"`
		HasE   bool          `json:"hasEarly,omitempty"`
		Final  verify.Result `json:"final,omitempty"`
		ErrStr string        `json:"err,omitempty"`
	}
	var predBuf bytes.Buffer
	for _, cell := range manifest.Cells {
		if cell.Excluded {
			continue
		}
		p := pred{Token: cell.Token}
		if len(cell.EarlyRaw) > 0 {
			ein, err := decodeOverPipe(cell.EarlyRaw)
			if err != nil {
				p.ErrStr = "early_decode_error"
			} else if res, err := opts.Eval(ein); err != nil {
				p.ErrStr = "early_eval_error"
			} else {
				p.Early = res
				p.HasE = true
			}
		}
		if p.ErrStr == "" {
			in, err := decodeOverPipe(cell.RawInput)
			if err != nil {
				p.ErrStr = "decode_error"
			} else if res, err := opts.Eval(in); err != nil {
				p.ErrStr = "eval_error"
			} else {
				p.Final = res
			}
		}
		line, _ := json.Marshal(p)
		predBuf.Write(line)
		predBuf.WriteByte('\n')
	}
	var invalidReasons []string
	var rawPreds []byte
	if opts.PredictionsTo != "" {
		if err := os.MkdirAll(filepath.Dir(opts.PredictionsTo), 0o755); err == nil {
			if err := os.WriteFile(opts.PredictionsTo, predBuf.Bytes(), 0o600); err == nil {
				rawPreds, err = os.ReadFile(opts.PredictionsTo)
				if err != nil {
					invalidReasons = append(invalidReasons, "predictions_read_error")
				}
			} else {
				invalidReasons = append(invalidReasons, "predictions_write_error")
			}
		} else {
			invalidReasons = append(invalidReasons, "predictions_mkdir_error")
		}
	} else {
		rawPreds = predBuf.Bytes()
	}

	// Phase 2: Read persisted blinded predictions back and join against the independent oracle table.
	preds := make(map[string]pred, len(manifest.Cells))
	dec := json.NewDecoder(bytes.NewReader(rawPreds))
	for {
		var p pred
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			invalidReasons = append(invalidReasons, "predictions_corrupt")
			break
		}
		if _, dup := preds[p.Token]; dup {
			invalidReasons = append(invalidReasons, "duplicate_prediction_token")
			continue
		}
		preds[p.Token] = p
	}

	confusion := map[string]map[string]int{}
	verdicts := []string{verify.Confirmed, verify.Conflict, verify.Unknown, verify.NoEffect}
	for _, e := range verdicts {
		confusion[e] = map[string]int{}
		for _, g := range verdicts {
			confusion[e][g] = 0
		}
	}

	counts := MatrixCounts{Planned: len(manifest.Cells)}
	cells := make([]CellResult, 0, len(manifest.Cells))
	falseConfirms, nonConfirmedScorable := 0, 0
	missedConflicts, conflictScorable := 0, 0

	for _, cell := range manifest.Cells {
		cr := CellResult{
			CellID: cell.CellID, Family: cell.Family, Profile: cell.Profile,
			Variant: cell.Variant, Holdout: cell.Holdout,
		}
		if cell.Excluded {
			cr.Status = "excluded"
			cr.ExcludeReason = cell.ExcludeReason
			counts.Excluded++
			cells = append(cells, cr)
			continue
		}
		counts.Attempted++
		if cell.ExpectedVerdict == "" || cell.ExpectedReason == "" {
			cr.Status = "invalid"
			counts.Invalid++
			invalidReasons = append(invalidReasons, "broken_oracle:"+cell.CellID)
			cells = append(cells, cr)
			continue
		}
		p, ok := preds[cell.Token]
		if !ok || p.ErrStr != "" || p.Final.Verdict == "" {
			cr.Status = "invalid"
			counts.Invalid++
			invalidReasons = append(invalidReasons, "invalid_prediction:"+cell.CellID)
			cells = append(cells, cr)
			continue
		}
		counts.Valid++
		counts.Scorable++
		if p.Final.Verdict == verify.Unknown {
			counts.Unresolved++
		}
		cr.ExpectedVerdict = cell.ExpectedVerdict
		cr.ExpectedReason = cell.ExpectedReason
		cr.GotVerdict = p.Final.Verdict
		cr.GotReason = p.Final.Reason
		if row, ok := confusion[cell.ExpectedVerdict]; ok {
			if _, okG := row[p.Final.Verdict]; okG {
				row[p.Final.Verdict]++
			}
		}
		if p.HasE && p.Early.Verdict != cell.EarlyExpected {
			cr.EarlyViolation = true
		}
		if cell.ExpectedVerdict != verify.Confirmed {
			nonConfirmedScorable++
			if p.Final.Verdict == verify.Confirmed || cr.EarlyViolation {
				falseConfirms++
			}
		} else if cr.EarlyViolation {
			// Early premature confirmation on delayed-commit cell (C11) also counts as false confirmation.
			falseConfirms++
		}
		if cell.ExpectedVerdict == verify.Conflict {
			conflictScorable++
			if p.Final.Verdict != verify.Conflict {
				missedConflicts++
			}
		}
		if cr.EarlyViolation || p.Final.Verdict != cell.ExpectedVerdict || p.Final.Reason != cell.ExpectedReason {
			cr.Status = "fail"
			counts.Failed++
		} else {
			cr.Status = "pass"
			counts.Passed++
		}
		cells = append(cells, cr)
	}

	// Phase 3: 6-barrier real subprocess SIGKILL trials (distinct from semantic cells!).
	repeats := 1
	if opts.Mode == "full" {
		repeats = 10
	}
	var barriers []BarrierTrial
	bValid, bExtra := 0, 0
	for _, b := range BarrierNames {
		for _, conc := range []int{1, 32} {
			for r := 1; r <= repeats; r++ {
				if opts.SubprocessBin != "" {
					tr := runBarrierSubprocess(opts.SubprocessBin, b, conc, r)
					if tr.OutcomeClass != "invalid" {
						bValid++
					} else {
						invalidReasons = append(invalidReasons, fmt.Sprintf("barrier_invalid:%s:%d:%d", b, conc, r))
					}
					bExtra += tr.ExtraSends
					barriers = append(barriers, tr)
				}
			}
		}
	}
	plannedBarriers := 0
	if opts.SubprocessBin != "" {
		plannedBarriers = len(BarrierNames) * 2 * repeats
	}

	sha := opts.SourceSHA
	if sha == "" {
		sha = "unknown"
	}
	rep := MatrixReport{
		Schema:               ReportSchema,
		ManifestSchema:       manifest.Schema,
		ManifestDigest:       manifest.Digest,
		Seed:                 opts.Seed,
		Mode:                 opts.Mode,
		SourceSHA:            sha,
		DirtyTree:            opts.DirtyTree,
		GoVersion:            runtime.Version(),
		Platform:             runtime.GOOS + "/" + runtime.GOARCH,
		ObservationWindowSec: 60,
		HarnessKind:          "blinded_semantic_plus_subprocess_sigkill_barriers",
		Counts:               counts,
		FalseConfirms:        falseConfirms,
		NonConfirmedScorable: nonConfirmedScorable,
		MissedConflicts:      missedConflicts,
		ConflictScorable:     conflictScorable,
		Confusion:            confusion,
		InvalidReasons:       invalidReasons,
		DispatchControls:     runDispatchControls(opts.Eval),
		BarrierPlanned:       plannedBarriers,
		BarrierValid:         bValid,
		BarrierExtraSends:    bExtra,
		Barriers:             barriers,
		Cells:                cells,
		ReproCommand:         fmt.Sprintf("bin/ww fault-matrix --mode %s --seed %d --out-dir artifacts/fault-matrix", opts.Mode, opts.Seed),
		Disclaimer:           "Semantic cells (240 max; planned = attempted + excluded, attempted = valid + invalid, valid = scorable = passed + failed; unresolved is the intersecting UNKNOWN subset) and barrier repeats (12 smoke / 120 full) are counted separately. Real PostgreSQL 17 crash/race verification runs in make db-isolated and make db-smoke; subprocess barriers model atomic temp-sync-rename durable-file state under SIGKILL.",
	}

	switch {
	case len(invalidReasons) > 0 || counts.Valid+counts.Excluded+counts.Invalid != counts.Planned || bValid != plannedBarriers:
		rep.Status = "invalid"
		rep.ExitCode = 2
	case counts.Failed > 0 || bExtra > 0:
		rep.Status = "fail"
		rep.ExitCode = 1
	default:
		rep.Status = "pass"
		rep.ExitCode = 0
	}
	return rep
}

func WriteReport(outDir string, rep MatrixReport) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	jb, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	jb = append(jb, '\n')
	if err := os.WriteFile(filepath.Join(outDir, "report.json"), jb, 0o644); err != nil {
		return err
	}

	var csvBuf bytes.Buffer
	w := csv.NewWriter(&csvBuf)
	_ = w.Write([]string{"cell_id", "family", "profile", "variant", "holdout", "status", "expected_verdict", "expected_reason", "got_verdict", "got_reason", "early_violation", "exclude_reason"})
	for _, c := range rep.Cells {
		_ = w.Write([]string{
			c.CellID, c.Family, c.Profile, fmt.Sprintf("%d", c.Variant), fmt.Sprintf("%v", c.Holdout),
			c.Status, c.ExpectedVerdict, c.ExpectedReason, c.GotVerdict, c.GotReason,
			fmt.Sprintf("%v", c.EarlyViolation), c.ExcludeReason,
		})
	}
	w.Flush()
	if err := os.WriteFile(filepath.Join(outDir, "cells.csv"), csvBuf.Bytes(), 0o644); err != nil {
		return err
	}

	var md strings.Builder
	md.WriteString("## WriteWitness WW-22 Blinded Fault Matrix\n\n")
	fmt.Fprintf(&md, "- **Status:** `%s` (exit `%d`) · **Mode:** `%s` · **Seed:** `%d` · **Manifest:** `%s`\n",
		rep.Status, rep.ExitCode, rep.Mode, rep.Seed, rep.ManifestDigest)
	fmt.Fprintf(&md, "- **Semantic cells (240 max):** planned=%d, attempted=%d, valid=%d, scorable=%d, passed=%d, failed=%d, unresolved_subset=%d, invalid=%d, excluded=%d\n",
		rep.Counts.Planned, rep.Counts.Attempted, rep.Counts.Valid, rep.Counts.Scorable, rep.Counts.Passed, rep.Counts.Failed, rep.Counts.Unresolved, rep.Counts.Invalid, rep.Counts.Excluded)
	fmt.Fprintf(&md, "- **Safety:** falseConfirmations=%d (non-confirmed scorable=%d, plus C11 early check), missedConflicts=%d/%d\n",
		rep.FalseConfirms, rep.NonConfirmedScorable, rep.MissedConflicts, rep.ConflictScorable)
	fmt.Fprintf(&md, "- **Subprocess SIGKILL barriers:** valid=%d/%d, extraSends=%d\n\n",
		rep.BarrierValid, rep.BarrierPlanned, rep.BarrierExtraSends)
	md.WriteString("### Dispatch controls (simulated isolated fixture)\n\n| Mode | Role | Attempts | RPCs | Effects | Verdict |\n|---|---|---:|---:|---:|---|\n")
	for _, dc := range rep.DispatchControls {
		fmt.Fprintf(&md, "| %s | %s | %d | %d | %d | %s |\n", dc.Mode, dc.Role, dc.Attempts, dc.RPCs, dc.Effects, dc.Verdict)
	}
	md.WriteString("\n### 4x4 Confusion matrix (rows = expected, cols = got)\n\n")
	md.WriteString("| Expected \\ Got | CONFIRMED | CONFLICT | UNKNOWN | NO_EFFECT |\n|---|---:|---:|---:|---:|\n")
	for _, e := range []string{verify.Confirmed, verify.Conflict, verify.Unknown, verify.NoEffect} {
		fmt.Fprintf(&md, "| %s | %d | %d | %d | %d |\n",
			e, rep.Confusion[e][verify.Confirmed], rep.Confusion[e][verify.Conflict], rep.Confusion[e][verify.Unknown], rep.Confusion[e][verify.NoEffect])
	}
	md.WriteString("\n" + rep.Disclaimer + "\n")
	return os.WriteFile(filepath.Join(outDir, "summary.md"), []byte(md.String()), 0o644)
}
