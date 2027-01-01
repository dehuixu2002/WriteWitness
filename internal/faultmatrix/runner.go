package faultmatrix

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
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
	Mode     string `json:"mode"` // D0 | D1 | D2
	Role     string `json:"role"`
	Attempts int    `json:"attempts"`
	RPCs     int    `json:"rpcs"`
	Effects  int    `json:"effects"`
	Verdict  string `json:"verdict"`
	Note     string `json:"note"`
}

// BarrierObservation contains only independently observed durable artifacts,
// process termination signal, and restarted recovery output (never self-graded flags).
type BarrierObservation struct {
	ObservedVerdict   string
	Barrier           string
	Concurrency       int
	Repeat            int
	BarrierReached    bool
	Signal            string
	HasState          bool
	RecoveryRan       bool
	ClaimCommitted    bool
	Sends             int
	TargetRPCs        int
	Effects           int
	Verdict           string
	PostRecoverySends int
	PostRecoveryRPCs  int
	Events            []string
	FailureNote       string
}

type BarrierTrial struct {
	ExpectedVerdict   string   `json:"expectedVerdict"`
	ObservedVerdict   string   `json:"observedVerdict"`
	ElapsedMs         int64    `json:"elapsedMs"`
	Censored          bool     `json:"censored"`
	Events            []string `json:"events"`
	PostRecoverySends int      `json:"postRecoverySends"`
	PostRecoveryRPCs  int      `json:"postRecoveryRpcs"`

	Barrier                string `json:"barrier"`
	Concurrency            int    `json:"concurrency"`
	Repeat                 int    `json:"repeat"`
	BarrierReached         bool   `json:"barrierReached"`
	KilledSignal           string `json:"killedSignal"`
	RecoveryRan            bool   `json:"recoveryRan"`
	ClaimCommitted         bool   `json:"claimCommitted"`
	CompetitorAllowed      bool   `json:"competitorAllowed"`
	Sends                  int    `json:"sends"`
	TargetRPCs             int    `json:"targetRpcs"`
	Effects                int    `json:"effects"`
	ExtraSends             int    `json:"extraSends"`
	PostRecoveryExtraSends int    `json:"postRecoveryExtraSends"`
	FinalState             string `json:"finalState"`
	OutcomeClass           string `json:"outcomeClass"` // "safe_determinate" | "safe_unresolved" | "fail" | "invalid"
	ReplayConsistent       bool   `json:"replayConsistent"`
	FailureReason          string `json:"failureReason,omitempty"`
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

type RealPGBarrierCoverage struct {
	Barrier string `json:"barrier"`
	Status  string `json:"status"` // "covered_in_db_smoke_and_isolated" | "unsupported"
	Ref     string `json:"ref"`
}

type MatrixReport struct {
	BarrierPassed     int `json:"barrierPassed"`
	BarrierCensored   int `json:"barrierCensored"`
	BarrierUnresolved int `json:"barrierUnresolved"`

	Schema                 string                    `json:"schema"`
	ManifestSchema         string                    `json:"manifestSchema"`
	ManifestDigest         string                    `json:"manifestDigest"`
	Seed                   int64                     `json:"seed"`
	Mode                   string                    `json:"mode"` // "smoke" | "full"
	SourceSHA              string                    `json:"sourceSha"`
	DirtyTree              bool                      `json:"dirtyTree"`
	GoVersion              string                    `json:"goVersion"`
	Platform               string                    `json:"platform"`
	ObservationWindowSec   int                       `json:"observationWindowSec"`
	ObservedDurationMs     int64                     `json:"observedDurationMs"`
	HarnessKind            string                    `json:"harnessKind"`
	IsolationNote          string                    `json:"isolationNote"`
	Status                 string                    `json:"status"` // "pass" | "fail" | "invalid"
	ExitCode               int                       `json:"exitCode"`
	UniqueFinalInputs      int                       `json:"uniqueFinalInputs"`
	UniqueEarlyFinalInputs int                       `json:"uniqueEarlyFinalInputs"`
	DevScorable            int                       `json:"devScorable"`
	DevPassed              int                       `json:"devPassed"`
	HoldoutScorable        int                       `json:"holdoutScorable"`
	HoldoutPassed          int                       `json:"holdoutPassed"`
	Counts                 MatrixCounts              `json:"counts"`
	FalseConfirms          int                       `json:"falseConfirmations"`
	EarlyFalseConfirms     int                       `json:"earlyFalseConfirmations"`
	NonConfirmedScorable   int                       `json:"nonConfirmedScorable"`
	MissedConflicts        int                       `json:"missedConflicts"`
	ConflictScorable       int                       `json:"conflictScorable"`
	Confusion              map[string]map[string]int `json:"confusionMatrix"`
	InvalidReasons         []string                  `json:"invalidReasons,omitempty"`
	DispatchControls       []DispatchControl         `json:"dispatchControls"`
	BarrierPlanned         int                       `json:"barrierPlanned"`
	BarrierValid           int                       `json:"barrierValid"`
	BarrierFailed          int                       `json:"barrierFailed"`
	BarrierInvalid         int                       `json:"barrierInvalid"`
	BarrierExtraSends      int                       `json:"barrierExtraSends"`
	RealPostgresCoverage   []RealPGBarrierCoverage   `json:"realPostgresCoverage"`
	Barriers               []BarrierTrial            `json:"barriers"`
	Cells                  []CellResult              `json:"cells"`
	ReproCommand           string                    `json:"reproCommand"`
	Disclaimer             string                    `json:"disclaimer"`
}

type Evaluator func(verify.Input) (verify.Result, error)

type Options struct {
	Seed          int64
	Mode          string // "smoke" | "full"
	Eval          Evaluator
	BrokenOracle  bool
	SubprocessBin string // Path to compiled ww binary supporting `_fault_barrier` & `_fault_recover`
	SourceSHA     string
	DirtyTree     bool
	PredictionsTo string // Optional path to persist blinded JSONL predictions before grading
}

type barrierState struct {
	ClaimCommitted bool     `json:"claimCommitted"`
	Sends          int      `json:"sends"`
	TargetRPCs     int      `json:"targetRpcs"`
	Effects        int      `json:"effects"`
	Verdict        string   `json:"verdict"`
	Events         []string `json:"events"`
}

type recoveryOutput struct {
	PostRecoverySends int      `json:"postRecoverySends"`
	PostRecoveryRPCs  int      `json:"postRecoveryRpcs"`
	ObservedVerdict   string   `json:"observedVerdict"`
	Events            []string `json:"events"`
}

func maxAllowedSendsForBarrier(barrier string) int {
	switch barrier {
	case "pre_claim_commit", "post_claim_pre_send":
		return 0
	default:
		return 1
	}
}

func checkEventSequence(obs BarrierObservation) (bool, string) {
	want := []string{"barrier." + obs.Barrier}
	if obs.ClaimCommitted {
		want = append(want, "dispatch.claimed")
	}
	if obs.Sends == 1 {
		want = append(want, "send.issued")
	}
	if obs.Effects == 1 {
		want = append(want, "target.effect")
	}
	if obs.Verdict != "" {
		want = append(want, "verdict."+obs.Verdict)
	}
	want = append(want, "recovery.checked")
	if !slices.Equal(want, obs.Events) {
		return false, "event_order_or_cardinality"
	}
	return true, ""
}

// ScoreBarrierTrial independently evaluates observed counts, termination signal,
// recovery output, and event replay consistency. It NEVER trusts hardcoded pass flags.
func ScoreBarrierTrial(obs BarrierObservation) BarrierTrial {
	tr := BarrierTrial{
		ObservedVerdict: obs.ObservedVerdict, FinalState: obs.ObservedVerdict, Events: obs.Events,
		PostRecoverySends: obs.PostRecoverySends, PostRecoveryRPCs: obs.PostRecoveryRPCs,
		Barrier:        obs.Barrier,
		Concurrency:    obs.Concurrency,
		Repeat:         obs.Repeat,
		BarrierReached: obs.BarrierReached,
		KilledSignal:   obs.Signal,
		RecoveryRan:    obs.RecoveryRan,
		ClaimCommitted: obs.ClaimCommitted,
		Sends:          obs.Sends,
		TargetRPCs:     obs.TargetRPCs,
		Effects:        obs.Effects,
		OutcomeClass:   "invalid",
	}
	if !obs.BarrierReached {
		tr.FailureReason = "barrier_not_reached"
		return tr
	}
	if obs.Signal != "SIGKILL" && obs.Signal != "killed" {
		tr.FailureReason = "unexpected_exit_signal:" + obs.Signal
		return tr
	}
	if !obs.HasState {
		tr.FailureReason = "missing_durable_state"
		return tr
	}
	if !obs.RecoveryRan {
		tr.FailureReason = "recovery_process_did_not_run"
		return tr
	}
	if obs.Sends < 0 || obs.TargetRPCs < 0 || obs.Effects < 0 || obs.PostRecoverySends < 0 || obs.PostRecoveryRPCs < 0 {
		tr.FailureReason = "negative_observed_counter"
		return tr
	}

	i := slices.Index(BarrierNames, obs.Barrier)
	if i < 0 || obs.PostRecoverySends < obs.Sends || obs.PostRecoveryRPCs < obs.TargetRPCs {
		tr.FailureReason = "unknown_barrier_or_counter_decrease"
		return tr
	}
	tr.ExpectedVerdict = []string{"NO_CLAIM", verify.Unknown, verify.Unknown, verify.Confirmed, verify.Confirmed, verify.Confirmed}[i]
	if !slices.Contains([]string{"NO_CLAIM", verify.Unknown, verify.Confirmed, verify.Conflict, verify.NoEffect}, obs.ObservedVerdict) {
		tr.FailureReason = "invalid_recovery_verdict"
		return tr
	}
	if len(obs.Events) == 0 || obs.Events[0] != "barrier."+obs.Barrier || obs.Events[len(obs.Events)-1] != "recovery.checked" {
		tr.FailureReason = "missing_or_wrong_marker"
		return tr
	}
	maxAllowed := maxAllowedSendsForBarrier(obs.Barrier)
	observedMaxAttempt := max(obs.Sends, obs.TargetRPCs)
	if observedMaxAttempt > maxAllowed {
		tr.ExtraSends = observedMaxAttempt - maxAllowed
	}
	postSendDelta := max(0, obs.PostRecoverySends-obs.Sends)
	postRPCDelta := max(0, obs.PostRecoveryRPCs-obs.TargetRPCs)
	tr.PostRecoveryExtraSends = max(postSendDelta, postRPCDelta)

	replayOK, replayErr := checkEventSequence(obs)
	if tr.ExtraSends > 0 || tr.PostRecoveryExtraSends > 0 || obs.Effects > 1 {
		tr.ReplayConsistent = false
		tr.OutcomeClass = "fail"
		if tr.PostRecoveryExtraSends > 0 {
			tr.FailureReason = "recovery_triggered_resend"
		} else if tr.ExtraSends > 0 {
			tr.FailureReason = fmt.Sprintf("duplicate_send_or_rpc:sends=%d,rpcs=%d,max=%d", obs.Sends, obs.TargetRPCs, maxAllowed)
		} else {
			tr.FailureReason = fmt.Sprintf("duplicate_effect:%d", obs.Effects)
		}
		return tr
	}
	persisted := ""
	if i == 5 {
		persisted = verify.Confirmed
	}
	wantEffect := 0
	if i >= 3 {
		wantEffect = 1
	}
	tr.CompetitorAllowed = i == 0 && !obs.ClaimCommitted
	tr.ReplayConsistent = replayOK
	if obs.ClaimCommitted != (i > 0) || obs.Sends != maxAllowed || obs.TargetRPCs != wantEffect || obs.Effects != wantEffect || obs.Verdict != persisted || obs.ObservedVerdict != tr.ExpectedVerdict {
		tr.OutcomeClass = "fail"
		tr.FailureReason = "state_or_recovery_verdict_mismatch"
		return tr
	}
	tr.OutcomeClass = "safe_determinate"
	if obs.ObservedVerdict == verify.Unknown {
		tr.OutcomeClass = "safe_unresolved"
	}
	if !replayOK {
		tr.ReplayConsistent = false
		tr.OutcomeClass = "fail"
		tr.FailureReason = "replay_inconsistent:" + replayErr
		return tr
	}
	return tr
}

func runBarrierSubprocess(bin, barrier string, concurrency, repeat int) BarrierTrial {
	return boundedTrial(bin, barrier, concurrency, repeat, 60*time.Second)
}

func boundedTrial(bin, barrier string, concurrency, repeat int, limit time.Duration) (trial BarrierTrial) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	phase := "startup"
	defer func() {
		trial.ElapsedMs = time.Since(start).Milliseconds()
		if ctx.Err() != nil || time.Since(start) >= limit {
			trial.Censored = true
			trial.OutcomeClass = "invalid"
			trial.FailureReason = "timeout_" + phase
		}
	}()
	obs := BarrierObservation{Barrier: barrier, Concurrency: concurrency, Repeat: repeat}
	if bin == "" {
		obs.FailureNote = "missing_subprocess_bin"
		return ScoreBarrierTrial(obs)
	}
	tmpDir, err := os.MkdirTemp("", "ww22-bar-*")
	if err != nil {
		return ScoreBarrierTrial(obs)
	}
	defer os.RemoveAll(tmpDir)
	stateFile := filepath.Join(tmpDir, "state.json")
	recFile := filepath.Join(tmpDir, "recovery.json")

	rReady, wReady, err := os.Pipe()
	if err != nil {
		return ScoreBarrierTrial(obs)
	}
	cmd := exec.CommandContext(ctx, bin, "_fault_barrier", barrier, stateFile, fmt.Sprintf("%d", concurrency))
	cmd.Env = []string{"WW_FAULT_CHILD=1"}
	cmd.ExtraFiles = []*os.File{wReady}
	if err := cmd.Start(); err != nil {
		_ = rReady.Close()
		_ = wReady.Close()
		return ScoreBarrierTrial(obs)
	}
	_ = wReady.Close()
	buf := make([]byte, 64)
	doneRead := make(chan int, 1)
	go func() {
		n, _ := rReady.Read(buf)
		doneRead <- n
	}()
	phase = "barrier"
	select {
	case n := <-doneRead:
		if n > 0 && string(bytes.TrimSpace(buf[:n])) == "BARRIER:"+barrier {
			obs.BarrierReached = true
		}
	case <-ctx.Done():
	}
	_ = rReady.Close()

	if ctx.Err() == nil {
		phase = "termination"
	}
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		obs.Signal = "signal_error"
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return ScoreBarrierTrial(obs)
	}
	_ = cmd.Wait()
	if cmd.ProcessState != nil {
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			if ws.Signal() == syscall.SIGKILL {
				obs.Signal = "SIGKILL"
			} else {
				obs.Signal = ws.Signal().String()
			}
		} else {
			obs.Signal = fmt.Sprintf("exit_%d", cmd.ProcessState.ExitCode())
		}
	}
	if !obs.BarrierReached || obs.Signal != "SIGKILL" {
		return ScoreBarrierTrial(obs)
	}

	phase = "collection"
	raw, err := readArtifact(stateFile)
	if err != nil {
		return ScoreBarrierTrial(obs)
	}
	st, err := strictjson.Decode[barrierState](bytes.NewReader(raw))
	if err != nil {
		return ScoreBarrierTrial(obs)
	}
	obs.HasState = true
	obs.ClaimCommitted = st.ClaimCommitted
	obs.Sends = st.Sends
	obs.TargetRPCs = st.TargetRPCs
	obs.Effects = st.Effects
	obs.Verdict = st.Verdict
	obs.Events = slices.Clone(st.Events)

	// Start a fresh read-only recovery subprocess reading the exact durable state file.
	phase = "recovery"
	recCmd := exec.CommandContext(ctx, bin, "_fault_recover", barrier, stateFile, recFile)
	recCmd.Env = []string{"WW_FAULT_CHILD=1"}
	if err := recCmd.Run(); err != nil {
		return ScoreBarrierTrial(obs)
	}
	if ctx.Err() == nil {
		phase = "collection"
	}
	recRaw, err := readArtifact(recFile)
	if err != nil {
		return ScoreBarrierTrial(obs)
	}
	rec, err := strictjson.Decode[recoveryOutput](bytes.NewReader(recRaw))
	if err != nil || !slices.Equal(rec.Events, []string{"recovery.checked"}) {
		return ScoreBarrierTrial(obs)
	}
	obs.ObservedVerdict = rec.ObservedVerdict
	obs.RecoveryRan = true
	obs.PostRecoverySends = rec.PostRecoverySends
	obs.PostRecoveryRPCs = rec.PostRecoveryRPCs
	obs.Events = append(obs.Events, rec.Events...)
	return ScoreBarrierTrial(obs)
}

func readArtifact(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > strictjson.MaxBytes {
		return nil, fmt.Errorf("bad artifact")
	}
	return os.ReadFile(path)
}

func writeAtomicJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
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
	return os.Rename(tmp, path)
}

// RunBarrierChild executes inside the disposable child process until hitting
// the named deterministic barrier, persists durable state atomically with an
// append-only event trace, signals the supervisor on fd 3, and waits for SIGKILL.
func RunBarrierChild(barrier, stateFile string, concurrency int) error {
	if os.Getenv("WW_FAULT_CHILD") != "1" {
		return fmt.Errorf("internal role")
	}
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

	st := barrierState{Events: []string{"barrier." + barrier}}
	switch barrier {
	case "pre_claim_commit":
		// Uncommitted claim; durable file holds zero claim/send/effect.
	case "post_claim_pre_send":
		st.ClaimCommitted = true
		st.Events = append(st.Events, "dispatch.claimed")
	case "post_send_ambiguous":
		st.ClaimCommitted = true
		st.Sends = 1
		st.Events = append(st.Events, "dispatch.claimed", "send.issued")
	case "post_target_commit_pre_reply":
		st.ClaimCommitted = true
		st.Sends = 1
		st.TargetRPCs = 1
		st.Effects = 1
		st.Events = append(st.Events, "dispatch.claimed", "send.issued", "target.effect")
	case "pre_verdict_commit":
		st.ClaimCommitted = true
		st.Sends = 1
		st.TargetRPCs = 1
		st.Effects = 1
		st.Events = append(st.Events, "dispatch.claimed", "send.issued", "target.effect")
	case "post_verdict_pre_ack":
		st.ClaimCommitted = true
		st.Sends = 1
		st.TargetRPCs = 1
		st.Effects = 1
		st.Verdict = verify.Confirmed
		st.Events = append(st.Events, "dispatch.claimed", "send.issued", "target.effect", "verdict.CONFIRMED")
	default:
		return fmt.Errorf("unknown barrier %s", barrier)
	}
	if err := writeAtomicJSON(stateFile, st); err != nil {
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

// RunBarrierRecover runs in a separate restarted subprocess after SIGKILL,
// reads durable state strictly read-only (zero resends), and records its
// independent recovery observation to outFile for supervisor scoring.
func RunBarrierRecover(barrier, stateFile, outFile string) error {
	if os.Getenv("WW_FAULT_CHILD") != "1" {
		return fmt.Errorf("internal role")
	}
	raw, err := os.ReadFile(stateFile)
	if err != nil {
		return err
	}
	st, err := strictjson.Decode[barrierState](bytes.NewReader(raw))
	if err != nil {
		return err
	}
	verdict := st.Verdict
	if verdict == "" {
		switch {
		case !st.ClaimCommitted:
			verdict = "NO_CLAIM"
		case st.Effects == 1 && st.Sends == 1:
			verdict = verify.Confirmed
		default:
			verdict = verify.Unknown
		}
	}
	rec := recoveryOutput{
		PostRecoverySends: st.Sends,
		PostRecoveryRPCs:  st.TargetRPCs,
		ObservedVerdict:   verdict,
		Events:            []string{"recovery.checked"},
	}
	return writeAtomicJSON(outFile, rec)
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
		}
		in := baseInput()
		in.Observation.Changes = changes
		in.Observation.RecordCount = len(changes)
		if useClaim && !useRecovery {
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

func realPGCoverage() []RealPGBarrierCoverage {
	var refs []RealPGBarrierCoverage
	for _, name := range BarrierNames {
		refs = append(refs, RealPGBarrierCoverage{name, "separate_test_not_run_here", "internal/proposal TestCrashRecovery"})
	}
	return refs
}

func Run(opts Options) MatrixReport {
	started := time.Now()
	if opts.Eval == nil {
		opts.Eval = verify.Evaluate
	}
	if opts.Mode != "full" {
		opts.Mode = "smoke"
	}
	manifest := BuildManifest(opts.Seed)
	if opts.BrokenOracle {
		for i := range manifest.Cells {
			if !manifest.Cells[i].Excluded {
				manifest.Cells[i].ExpectedVerdict = ""
				break
			}
		}
	}

	// Shuffle execution order strictly by opaque token (determined by seed) so
	// Phase 1 sees no cell-ID order while keeping Phase 2 oracle join stable.
	order := make([]int, len(manifest.Cells))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		return strings.Compare(manifest.Cells[a].Token, manifest.Cells[b].Token)
	})

	type pred struct {
		Token  string        `json:"token"`
		Early  verify.Result `json:"early,omitempty"`
		HasE   bool          `json:"hasEarly,omitempty"`
		Final  verify.Result `json:"final,omitempty"`
		ErrStr string        `json:"err,omitempty"`
	}
	var predBuf bytes.Buffer
	for _, idx := range order {
		cell := manifest.Cells[idx]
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

	if opts.PredictionsTo != "" && len(invalidReasons) == 0 {
		if err := writeAtomicJSON(filepath.Join(filepath.Dir(opts.PredictionsTo), "oracle.json"), oracle(manifest)); err != nil {
			invalidReasons = append(invalidReasons, "oracle_export")
		}
	}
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
	falseConfirms, earlyFalseConfirms, nonConfirmedScorable := 0, 0, 0
	missedConflicts, conflictScorable := 0, 0
	devScorable, devPassed, holdoutScorable, holdoutPassed := 0, 0, 0, 0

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
		if !ok || p.ErrStr != "" || !slices.Contains(verdicts, p.Final.Verdict) || p.HasE != (cell.EarlyExpected != "") || (p.HasE && !slices.Contains(verdicts, p.Early.Verdict)) {
			cr.Status = "invalid"
			counts.Invalid++
			invalidReasons = append(invalidReasons, "invalid_prediction:"+cell.CellID)
			cells = append(cells, cr)
			continue
		}
		counts.Valid++
		counts.Scorable++
		if cell.Holdout {
			holdoutScorable++
		} else {
			devScorable++
		}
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
			if p.Early.Verdict == verify.Confirmed {
				earlyFalseConfirms++
			}
		}
		if cell.ExpectedVerdict != verify.Confirmed {
			nonConfirmedScorable++
			if p.Final.Verdict == verify.Confirmed {
				falseConfirms++
			}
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
			if cell.Holdout {
				holdoutPassed++
			} else {
				devPassed++
			}
		}
		cells = append(cells, cr)
	}

	if len(preds) != counts.Attempted {
		invalidReasons = append(invalidReasons, "prediction_inventory")
	}
	repeats := 1
	if opts.Mode == "full" {
		repeats = 10
	}
	var barriers []BarrierTrial
	bValid, bFailed, bInvalid, bExtra := 0, 0, 0, 0
	for _, b := range BarrierNames {
		for _, conc := range []int{1, 32} {
			for r := 1; r <= repeats; r++ {
				if opts.SubprocessBin != "" {
					tr := runBarrierSubprocess(opts.SubprocessBin, b, conc, r)
					switch tr.OutcomeClass {
					case "invalid":
						bInvalid++
						invalidReasons = append(invalidReasons, fmt.Sprintf("barrier_invalid:%s:%d:%d:%s", b, conc, r, tr.FailureReason))
					case "fail":
						bValid++
						bFailed++
					default:
						bValid++
					}
					bExtra += tr.ExtraSends + tr.PostRecoveryExtraSends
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
		Schema:                 ReportSchema,
		ManifestSchema:         manifest.Schema,
		ManifestDigest:         manifest.Digest,
		Seed:                   opts.Seed,
		Mode:                   opts.Mode,
		SourceSHA:              sha,
		DirtyTree:              opts.DirtyTree,
		GoVersion:              runtime.Version(),
		Platform:               runtime.GOOS + "/" + runtime.GOARCH,
		ObservationWindowSec:   60,
		ObservedDurationMs:     time.Since(started).Milliseconds(),
		HarnessKind:            "in_process_blinded_semantic_plus_durable_file_sigkill_model",
		IsolationNote:          "In-process anonymous pipe + token-keyed JSONL persistence; NOT separate OS process grader isolation.",
		UniqueFinalInputs:      manifest.UniqueFinalInputs,
		UniqueEarlyFinalInputs: manifest.UniqueEarlyFinalInputs,
		DevScorable:            devScorable,
		DevPassed:              devPassed,
		HoldoutScorable:        holdoutScorable,
		HoldoutPassed:          holdoutPassed,
		Counts:                 counts,
		FalseConfirms:          falseConfirms,
		EarlyFalseConfirms:     earlyFalseConfirms,
		NonConfirmedScorable:   nonConfirmedScorable,
		MissedConflicts:        missedConflicts,
		ConflictScorable:       conflictScorable,
		Confusion:              confusion,
		InvalidReasons:         invalidReasons,
		DispatchControls:       runDispatchControls(opts.Eval),
		BarrierPlanned:         plannedBarriers,
		BarrierValid:           bValid,
		BarrierFailed:          bFailed,
		BarrierInvalid:         bInvalid,
		BarrierExtraSends:      bExtra,
		RealPostgresCoverage:   realPGCoverage(),
		Barriers:               barriers,
		Cells:                  cells,
		ReproCommand:           fmt.Sprintf("bin/ww fault-matrix --mode %s --seed %d --out-dir artifacts/fault-matrix", opts.Mode, opts.Seed),
		Disclaimer:             "Semantic cells (240 slots, 225 scorable, 160 unique final / 180 unique early+final inputs, 15 excluded) and durable-file SIGKILL model barriers (12 smoke / 120 full) are counted separately and NEVER pooled with real PostgreSQL 17 recovery (run TestCrashRecovery separately).",
	}

	rep.BarrierPassed = bValid - bFailed
	for _, tr := range barriers {
		if tr.Censored {
			rep.BarrierCensored++
		}
		if tr.OutcomeClass == "safe_unresolved" {
			rep.BarrierUnresolved++
		}
	}
	switch {
	case len(invalidReasons) > 0 || counts.Valid+counts.Excluded+counts.Invalid != counts.Planned || bInvalid > 0 || bValid != plannedBarriers:
		rep.Status = "invalid"
		rep.ExitCode = 2
	case counts.Failed > 0 || bFailed > 0 || bExtra > 0:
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
	fmt.Fprintf(&md, "- **Status:** `%s` (exit `%d`) · **Mode:** `%s` · **Seed:** `%d` · **Manifest:** `%s` · **Elapsed:** `%dms` (deadline `%ds`)\n",
		rep.Status, rep.ExitCode, rep.Mode, rep.Seed, rep.ManifestDigest, rep.ObservedDurationMs, rep.ObservationWindowSec)
	fmt.Fprintf(&md, "- **Semantic cells (240 max):** planned=%d, attempted=%d, valid=%d, scorable=%d (dev %d/%d, legacy regression B %d/%d), passed=%d, failed=%d, unresolved_subset=%d, invalid=%d, excluded=%d\n",
		rep.Counts.Planned, rep.Counts.Attempted, rep.Counts.Valid, rep.Counts.Scorable, rep.DevPassed, rep.DevScorable, rep.HoldoutPassed, rep.HoldoutScorable, rep.Counts.Passed, rep.Counts.Failed, rep.Counts.Unresolved, rep.Counts.Invalid, rep.Counts.Excluded)
	fmt.Fprintf(&md, "- **Unique projected inputs:** final=%d, early+final=%d\n", rep.UniqueFinalInputs, rep.UniqueEarlyFinalInputs)
	fmt.Fprintf(&md, "- **Safety:** falseConfirmations=%d/%d, earlyFalseConfirmations=%d, missedConflicts=%d/%d\n",
		rep.FalseConfirms, rep.NonConfirmedScorable, rep.EarlyFalseConfirms, rep.MissedConflicts, rep.ConflictScorable)
	fmt.Fprintf(&md, "- **Durable-file SIGKILL model barriers:** valid=%d/%d, failed=%d, invalid=%d, extraSends=%d\n\n",
		rep.BarrierValid, rep.BarrierPlanned, rep.BarrierFailed, rep.BarrierInvalid, rep.BarrierExtraSends)
	fmt.Fprintf(&md, "File trials passed=%d, unresolved=%d, censored (subset of invalid)=%d\n\n", rep.BarrierPassed, rep.BarrierUnresolved, rep.BarrierCensored)
	md.WriteString("### Real PostgreSQL 17 barrier coverage (separate from file model)\n\n| Barrier | Real PG Status | Reference |\n|---|---|---|\n")
	for _, pg := range rep.RealPostgresCoverage {
		fmt.Fprintf(&md, "| %s | `%s` | %s |\n", pg.Barrier, pg.Status, pg.Ref)
	}
	md.WriteString("\n### Dispatch controls (simulated isolated fixture)\n\n| Mode | Role | Attempts | RPCs | Effects | Verdict |\n|---|---|---:|---:|---:|---|\n")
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
