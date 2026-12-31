// Package perf implements WW-23: an offline, fixed-arrival latency,
// throughput, and saturation harness comparing direct_fixture, pass_through,
// policy_only, claim_audit, and full_verification on the same logical task,
// plus standalone micro-benchmarks and a no-op load-driver control.
package perf

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"writewitness.local/ww/internal/policy"
	"writewitness.local/ww/internal/verify"
)

const (
	ReportSchema         = "ww.perf-bench.v1"
	DescriptiveThreshold = 10000
	FullWarmupSec        = 15
	FullMeasureSec       = 60
	FullRepeats          = 3
)

var (
	Modes        = []string{"direct_fixture", "pass_through", "policy_only", "claim_audit", "full_verification"}
	FullPayloads = []int{256, 512}
	FullClients  = []int{1, 8, 32}
	FullRates    = []int{5, 10, 25}
)

type FrozenTargets struct {
	LocalClaimP95Ms             float64 `json:"localClaimP95Ms"`
	UnplannedTransportErrorRate float64 `json:"unplannedTransportErrorRate"`
	TargetOnly                  bool    `json:"targetOnly"`
	Note                        string  `json:"note"`
}

type EnvLock struct {
	GoVersion      string `json:"goVersion"`
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	NumCPU         int    `json:"numCpu"`
	SourceSHA      string `json:"sourceSha"`
	DirtyTree      bool   `json:"dirtyTree"`
	PowerAndLoad   string `json:"powerAndBackgroundLoad"`
	PostgresConfig string `json:"postgresConfig"`
	DBContainerRSS string `json:"dbContainerRss"`
	EventToUI      string `json:"eventToUi"`
}

type LatencySummary struct {
	Samples    int     `json:"samples"`
	MinUs      float64 `json:"minUs"`
	P50Us      float64 `json:"p50Us"`
	P95Us      float64 `json:"p95Us"`
	P99Us      float64 `json:"p99Us"`
	MaxUs      float64 `json:"maxUs"`
	Confidence string  `json:"confidence"` // "descriptive" (<10000) | "stable_candidate" (>=10000)
}

type LayerProfile struct {
	Enabled []string `json:"enabled"`
	Omitted []string `json:"omitted"`
}

type CellSpec struct {
	Mode       string        `json:"mode"`
	PayloadB   int           `json:"payloadBytes"`
	Clients    int           `json:"clients"`
	RateOpsSec int           `json:"rateOpsSec"`
	Repeat     int           `json:"repeat"`
	Warmup     time.Duration `json:"-"`
	Measure    time.Duration `json:"-"`
	QueueCap   int           `json:"queueCap"`
	Cold       bool          `json:"cold"`
	Anchor     bool          `json:"anchor"`
}

type CellResult struct {
	Achieved                 float64        `json:"startedPerSec"`
	ConnectionWait           string         `json:"connectionWait"`
	QueuePressure            bool           `json:"queuePressure"`
	Mode                     string         `json:"mode"`
	Status                   string         `json:"status"` // "pass" | "invalid" | "fail"
	ErrorReason              string         `json:"errorReason,omitempty"`
	DurabilityTier           string         `json:"durabilityTier"` // "none" | "fsync_append" (local file, NOT PG WAL)
	PayloadB                 int            `json:"payloadBytes"`
	Clients                  int            `json:"clients"`
	RateOpsSec               int            `json:"rateOpsSec"`
	Repeat                   int            `json:"repeat"`
	Cold                     bool           `json:"cold"`
	Anchor                   bool           `json:"anchor"`
	WarmupMs                 int64          `json:"warmupMs"`
	MeasureMs                int64          `json:"measureMs"`
	QueueCap                 int            `json:"queueCap"`
	Offered                  int64          `json:"offered"`
	Started                  int64          `json:"started"`
	Completed                int64          `json:"completed"`
	TargetEffects            int64          `json:"targetEffects"`
	JournalErrors            int64          `json:"journalErrors"`
	DistinctSuccessOpsPerSec float64        `json:"distinctSuccessOpsPerSec"`
	DurableEventsPerSec      float64        `json:"durableEventsPerSec"`
	MissedArrivals           int64          `json:"missedArrivals"`
	DroppedOrRejected        int64          `json:"droppedOrRejected"`
	Timeouts                 int64          `json:"timeouts"`
	BusinessRejects          int64          `json:"businessRejects"`
	UnplannedTransportErrors int64          `json:"unplannedTransportErrors"`
	QueueDepthP95            float64        `json:"queueDepthP95"`
	TotalLatency             LatencySummary `json:"totalLatencyUs"`
	QueueLatency             LatencySummary `json:"queueLatencyUs"`
	PolicyLatency            LatencySummary `json:"policyLatencyUs"`
	LockWaitLatency          LatencySummary `json:"lockWaitLatencyUs"`
	CommitLatency            LatencySummary `json:"commitLatencyUs"`
	JSONRoundtripLatency     LatencySummary `json:"jsonRoundtripLatencyUs"`
	ReadbackLatency          LatencySummary `json:"readbackLatencyUs"`
	CPUSec                   float64        `json:"cpuSec"`
	WallSec                  float64        `json:"wallSec"`
	CPUCores                 float64        `json:"cpuCores"`
	MaxRSSBytes              int64          `json:"maxRssBytes"`
	Layers                   LayerProfile   `json:"layers"`
	ReproCommand             string         `json:"reproCommand"`
}

type MicroResult struct {
	Failures   int             `json:"failures"`
	Status     string          `json:"status"`
	Name       string          `json:"name"`
	Iterations int             `json:"iterations"`
	WallMs     float64         `json:"wallMs"`
	OpsPerSec  *float64        `json:"opsPerSec"`
	Latency    *LatencySummary `json:"latencyUs"`
	Note       string          `json:"note"`
}

type FullPlanSummary struct {
	Primary               int     `json:"primary"`
	Anchors               int     `json:"anchors"`
	Cells                 int     `json:"cells"`
	SecondsPerCell        int     `json:"secondsPerCell"`
	TotalEstimatedSeconds int     `json:"totalEstimatedSeconds"`
	TotalEstimatedHours   float64 `json:"totalEstimatedHours"`
	Formula               string  `json:"formula"`
}

type Report struct {
	Schema      string          `json:"schema"`
	Mode        string          `json:"mode"`   // "smoke" | "plan" | "full"
	Status      string          `json:"status"` // "pass" | "invalid" | "fail"
	ExitCode    int             `json:"exitCode"`
	HarnessKind string          `json:"harnessKind"`
	Env         EnvLock         `json:"env"`
	Targets     FrozenTargets   `json:"frozenTargets"`
	FullPlan    FullPlanSummary `json:"fullMatrixPlan"`
	Cells       []CellResult    `json:"cells"`
	Micro       []MicroResult   `json:"microBenchmarks"`
	Warnings    []string        `json:"warnings"`
	Disclaimer  string          `json:"disclaimer"`
}

type Options struct {
	Mode      string // "smoke" | "plan" | "full"
	SourceSHA string
	DirtyTree bool
	// Allow overrides in unit tests.
	Warmup  time.Duration
	Measure time.Duration
	Rate    int
	Clients int
}

func ModeLayers(mode string) LayerProfile {
	switch mode {
	case "noop_driver":
		return LayerProfile{Enabled: []string{"load_driver"}, Omitted: []string{"json_wire", "policy", "claim_lock", "durable_journal", "readback_verify"}}
	case "direct_fixture":
		return LayerProfile{Enabled: []string{"target_fixture_write"}, Omitted: []string{"json_wire", "policy", "claim_lock", "durable_journal", "readback_verify"}}
	case "pass_through":
		return LayerProfile{Enabled: []string{"json_wire_roundtrip", "target_fixture_write"}, Omitted: []string{"policy", "claim_lock", "durable_journal", "readback_verify"}}
	case "policy_only":
		return LayerProfile{Enabled: []string{"json_wire_roundtrip", "policy_eval", "target_fixture_write"}, Omitted: []string{"claim_lock", "durable_journal", "readback_verify"}}
	case "claim_audit":
		return LayerProfile{Enabled: []string{"json_wire_roundtrip", "policy_eval", "claim_lock", "durable_journal_append", "target_fixture_write"}, Omitted: []string{"readback_verify"}}
	default:
		return LayerProfile{Enabled: []string{"json_wire_roundtrip", "policy_eval", "claim_lock", "durable_journal_append", "target_fixture_write", "readback_verify"}, Omitted: []string{}}
	}
}

func fullSchedule() []CellSpec {
	var specs []CellSpec
	for _, payload := range FullPayloads {
		for _, clients := range FullClients {
			for _, rate := range FullRates {
				for r := 1; r <= FullRepeats; r++ {
					order := Modes
					if r%2 == 0 {
						order = slices.Clone(Modes)
						slices.Reverse(order)
					}
					for _, m := range order {
						specs = append(specs, CellSpec{
							Mode: m, PayloadB: payload, Clients: clients, RateOpsSec: rate, Repeat: r,
							Warmup: FullWarmupSec * time.Second, Measure: FullMeasureSec * time.Second,
						})
					}
				}
				specs = append(specs, CellSpec{
					Mode: "direct_fixture", PayloadB: payload, Clients: clients, RateOpsSec: rate, Repeat: FullRepeats, Anchor: true,
					Warmup: FullWarmupSec * time.Second, Measure: FullMeasureSec * time.Second,
				})
			}
		}
	}
	return specs
}

func PlanFullMatrix() FullPlanSummary {
	plan := fullSchedule()
	cells := len(plan)
	anchors := 0
	for _, sp := range plan {
		if sp.Anchor {
			anchors++
		}
	}
	secPer := FullWarmupSec + FullMeasureSec
	total := cells * secPer
	return FullPlanSummary{
		Primary: cells - anchors, Anchors: anchors, Cells: cells,
		SecondsPerCell:        secPer,
		TotalEstimatedSeconds: total,
		TotalEstimatedHours:   math.Round((float64(total)/3600.0)*100) / 100,
		Formula:               fmt.Sprintf("%d modes x %d payloads x %d clients x %d rates x %d repeats + 18 anchors, each (%ds warmup + %ds measure)", len(Modes), len(FullPayloads), len(FullClients), len(FullRates), FullRepeats, FullWarmupSec, FullMeasureSec),
	}
}

func summarizeUs(samples []float64) LatencySummary {
	n := len(samples)
	if n == 0 {
		return LatencySummary{Samples: 0, Confidence: "descriptive"}
	}
	cp := slices.Clone(samples)
	slices.Sort(cp)
	pct := func(q float64) float64 {
		idx := int(math.Ceil(q*float64(n))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= n {
			idx = n - 1
		}
		return math.Round(cp[idx]*100) / 100
	}
	conf := "descriptive"
	if n >= DescriptiveThreshold {
		conf = "stable_candidate"
	}
	return LatencySummary{
		Samples:    n,
		MinUs:      math.Round(cp[0]*100) / 100,
		P50Us:      pct(0.50),
		P95Us:      pct(0.95),
		P99Us:      pct(0.99),
		MaxUs:      math.Round(cp[n-1]*100) / 100,
		Confidence: conf,
	}
}

func readRusage() (cpuSec float64, maxRSSBytes int64) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, 0
	}
	cpuSec = float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 + float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
	rss := int64(ru.Maxrss)
	if runtime.GOOS == "linux" {
		rss *= 1024 // Linux reports KiB; Darwin reports bytes.
	}
	return cpuSec, rss
}

type taskJob struct {
	id         int64
	enqueuedAt time.Time
}

type timingSample struct {
	queueUs    float64
	policyUs   float64
	lockWaitUs float64
	commitUs   float64
	sdkUs      float64
	readbackUs float64
	totalUs    float64
	verdictUs  float64
	durableEv  int64
}

func RunCell(spec CellSpec, pol *policy.Policy, journalPath string) CellResult {
	return runCell(spec, pol, journalPath, nil)
}

// cellProbe exposes additional timing only to the focused performance study.
type cellProbe struct {
	SyncCount        int
	SyncNs           int64
	Service, Verdict LatencySummary
	DrainUs          float64
	Allocs, Bytes    uint64
}

func runCell(spec CellSpec, pol *policy.Policy, journalPath string, probe *cellProbe) CellResult {
	if pol == nil || spec.Measure <= 0 || spec.Warmup < 0 || spec.RateOpsSec > 1e9 || spec.PayloadB <= 0 || (!slices.Contains(Modes, spec.Mode) && spec.Mode != "noop_driver") {
		return CellResult{Status: "invalid", ErrorReason: "invalid_spec"}
	}
	if spec.QueueCap <= 0 {
		spec.QueueCap = max(spec.Clients*4, 64)
	}
	if spec.RateOpsSec <= 0 {
		spec.RateOpsSec = 25
	}
	if spec.Clients <= 0 {
		spec.Clients = 1
	}
	body := strings.Repeat("a", spec.PayloadB)
	contract := verify.Contract{
		Version: 7,
		Approval: verify.Approval{
			Operation: "demo-op", Ticket: "T-42", Visibility: "internal", Body: body, Count: 1, ForbidOtherChanges: true,
		},
	}
	var (
		claimMu       sync.Mutex
		claimed       = make(map[int64]bool)
		targetMu      sync.Mutex
		targetNotes   = make(map[int64]string)
		jMu           sync.Mutex
		jf            *os.File
		journalOpenEr error
	)
	needsJournal := spec.Mode == "claim_audit" || spec.Mode == "full_verification"
	durTier := "none"
	if needsJournal {
		durTier = "fsync_append"
		f, err := os.OpenFile(journalPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			journalOpenEr = err
		} else {
			jf = f
		}
	}

	polRev := pol.Simulate().Revision
	const reqTimeout = 2 * time.Second
	execOne := func(id int64, enqueueAt time.Time) (timingSample, bool, bool, bool, bool) {
		// Returns: (sample, ok, transportErr, timedOut, journalErr)
		start := time.Now()
		ts := timingSample{queueUs: float64(start.Sub(enqueueAt).Nanoseconds()) / 1e3}
		if spec.Mode == "noop_driver" {
			ts.totalUs = float64(time.Since(enqueueAt).Nanoseconds()) / 1e3
			return ts, true, false, false, false
		}
		if needsJournal && journalOpenEr != nil {
			return ts, false, true, false, true
		}
		if time.Since(enqueueAt) > reqTimeout {
			return ts, false, false, true, false
		}
		// In-process JSON marshal/unmarshal (NOT real MCP stdio SDK roundtrip).
		if spec.Mode != "direct_fixture" {
			t0 := time.Now()
			req := map[string]any{"opId": id, "ticket": "T-42", "visibility": "internal", "body": body}
			b, err := json.Marshal(req)
			if err != nil {
				return ts, false, true, false, false
			}
			var decoded map[string]any
			if err := json.Unmarshal(b, &decoded); err != nil {
				return ts, false, true, false, false
			}
			ts.sdkUs = float64(time.Since(t0).Nanoseconds()) / 1e3
		}
		// Policy evaluation.
		if spec.Mode == "policy_only" || needsJournal {
			t0 := time.Now()
			d := pol.Evaluate(polRev, policy.Input{Action: policy.Write, Role: "assistant", Target: "T-42", Visibility: "internal"})
			ts.policyUs = float64(time.Since(t0).Nanoseconds()) / 1e3
			if d.Effect == policy.Deny {
				return ts, false, false, false, false
			}
		}
		// Single-claim lock + fsync-backed local JSONL append.
		if needsJournal {
			t0 := time.Now()
			claimMu.Lock()
			dup := claimed[id]
			if !dup {
				claimed[id] = true
			}
			claimMu.Unlock()
			ts.lockWaitUs = float64(time.Since(t0).Nanoseconds()) / 1e3
			if dup {
				return ts, false, false, false, false
			}
			t1 := time.Now()
			line := fmt.Sprintf("{\"op\":%d,\"ev\":\"claim.committed\",\"bytes\":%d}\n", id, spec.PayloadB)
			jMu.Lock()
			_, werr := jf.WriteString(line)
			var serr error
			if werr == nil {
				serr = syncJournal(jf, probe)
			}
			jMu.Unlock()
			if werr != nil || serr != nil {
				return ts, false, true, false, true
			}
			ts.durableEv = 1
			ts.commitUs = float64(time.Since(t1).Nanoseconds()) / 1e3
		}
		// Same verifiable target write executed across direct_fixture and all non-noop modes.
		targetMu.Lock()
		targetNotes[id] = body
		targetMu.Unlock()
		// Read-only closed verification pass.
		if spec.Mode == "full_verification" {
			t0 := time.Now()
			targetMu.Lock()
			observed, found := targetNotes[id]
			targetMu.Unlock()
			if !found {
				return ts, false, true, false, false
			}
			in := verify.Input{
				Schema:        verify.Schema,
				Authorization: contract.Approval,
				Baseline:      verify.Baseline{Version: 7},
				Observation: verify.Observation{
					Source: "target.restricted_view", Scope: []string{"notes", "ticket.status"},
					Closed: true, Complete: true, Attribution: "target_stamped_operation",
					RecordCount: 1, Missing: []string{},
					Changes: []verify.Change{{
						ID: "c1", Operation: "demo-op", Kind: "note.created",
						NoteID: fmt.Sprintf("n%d", id), Ticket: "T-42", Body: observed, Visibility: "internal",
					}},
				},
			}
			raw, err := json.Marshal(in)
			if err != nil {
				return ts, false, true, false, false
			}
			decIn, err := verify.Decode(bytes.NewReader(raw))
			if err != nil {
				return ts, false, true, false, false
			}
			res, err := contract.Evaluate(decIn)
			ts.readbackUs = float64(time.Since(t0).Nanoseconds()) / 1e3
			if err != nil || res.Verdict != verify.Confirmed {
				return ts, false, true, false, false
			}
			vstart := time.Now()
			jMu.Lock()
			_, werr := jf.WriteString(fmt.Sprintf("{\"op\":%d,\"ev\":\"verdict.CONFIRMED\"}\n", id))
			var serr error
			if werr == nil {
				serr = syncJournal(jf, probe)
			}
			jMu.Unlock()
			if werr != nil || serr != nil {
				return ts, false, true, false, true
			}
			ts.verdictUs = float64(time.Since(vstart).Nanoseconds()) / 1e3
			ts.durableEv++
		}
		ts.totalUs = float64(time.Since(enqueueAt).Nanoseconds()) / 1e3
		return ts, true, false, false, false
	}

	// Warmup phase (unmeasured unless spec.Cold; skip if journal failed to open).
	if !spec.Cold && spec.Warmup > 0 && journalOpenEr == nil {
		wEnd := time.Now().Add(spec.Warmup)
		var wid int64
		for time.Now().Before(wEnd) {
			wid--
			if _, ok, _, _, _ := execOne(wid, time.Now()); !ok {
				if jf != nil {
					_ = jf.Close()
				}
				return CellResult{Status: "invalid", ErrorReason: "warmup"}
			}
		}
	}

	// Discard warmup state before starting workers.
	if probe != nil {
		*probe = cellProbe{}
	}
	clear(targetNotes)
	clear(claimed)
	// Measured fixed-arrival phase (open-loop, bounded queue).
	var (
		offered, started, completed, dropped, missed, bizReject, transErr, timeouts, jErrs, durableEv atomic.Int64
		mu                                                                                            sync.Mutex
		samples                                                                                       []timingSample
		qDepths                                                                                       []float64
	)
	jobs := make(chan taskJob, spec.QueueCap)
	var wg sync.WaitGroup
	for range spec.Clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				started.Add(1)
				ts, ok, tErr, timedOut, jErr := execOne(j.id, j.enqueuedAt)
				if jErr {
					jErrs.Add(1)
				}
				if timedOut {
					timeouts.Add(1)
				} else if tErr {
					transErr.Add(1)
				} else if !ok {
					bizReject.Add(1)
				} else {
					completed.Add(1)
					durableEv.Add(ts.durableEv)
					mu.Lock()
					samples = append(samples, ts)
					mu.Unlock()
				}
			}
		}()
	}

	var mem0 *runtime.MemStats
	if probe != nil {
		mem0 = new(runtime.MemStats)
		runtime.ReadMemStats(mem0)
	}
	cpu0, _ := readRusage()
	wallStart := time.Now()
	interval := time.Second / time.Duration(spec.RateOpsSec)
	deadline := wallStart.Add(spec.Measure)
	nextAt := wallStart
	var seq int64
	for nextAt.Before(deadline) {
		now := time.Now()
		if sleep := nextAt.Sub(now); sleep > 0 {
			time.Sleep(sleep)
		} else if -sleep > interval*2 {
			// Load generator fell behind schedule; record explicitly as missed arrival.
			offered.Add(1)
			missed.Add(1)
			nextAt = nextAt.Add(interval)
			continue
		}
		seq++
		offered.Add(1)
		qDepths = append(qDepths, float64(len(jobs)))
		select {
		case jobs <- taskJob{id: seq, enqueuedAt: time.Now()}:
		default:
			dropped.Add(1)
		}
		nextAt = nextAt.Add(interval)
	}
	if wait := time.Until(deadline); wait > 0 {
		time.Sleep(wait)
	}
	drainStart := time.Now()
	close(jobs)
	wg.Wait()
	wallSec := time.Since(wallStart).Seconds()
	drain := time.Since(drainStart)
	var closeErr error
	if jf != nil {
		closeErr = jf.Close()
	}
	cpu1, rss1 := readRusage()
	if probe != nil {
		end := new(runtime.MemStats)
		runtime.ReadMemStats(end)
		probe.Allocs = end.Mallocs - mem0.Mallocs
		probe.Bytes = end.TotalAlloc - mem0.TotalAlloc
		probe.DrainUs = float64(drain.Nanoseconds()) / 1e3
		var service, verdict []float64
		for _, s := range samples {
			service = append(service, s.totalUs-s.queueUs)
			verdict = append(verdict, s.verdictUs)
		}
		probe.Service = summarizeUs(service)
		probe.Verdict = summarizeUs(verdict)
	}
	if wallSec <= 0 {
		wallSec = 1e-9
	}

	targetMu.Lock()
	effects := int64(len(targetNotes))
	targetMu.Unlock()

	status := "pass"
	errReason := ""
	switch {
	case offered.Load() != started.Load()+dropped.Load()+missed.Load() || started.Load() != completed.Load()+timeouts.Load()+bizReject.Load()+transErr.Load() || len(samples) == 0 || int64(len(samples)) != completed.Load():
		status = "invalid"
		errReason = "missing_samples_or_accounting"
	case journalOpenEr != nil:
		status = "invalid"
		errReason = "journal_open_failed"
	case closeErr != nil:
		status = "invalid"
		errReason = "journal_close_failed"
	case jErrs.Load() > 0:
		status = "fail"
		errReason = "journal_write_or_sync_failed"
	case spec.Mode != "noop_driver" && effects != completed.Load():
		status = "fail"
		errReason = "target_effect_count_mismatch"
	case needsJournal && completed.Load() > 0 && durableEv.Load() == 0:
		status = "invalid"
		errReason = "zero_durable_events_recorded"
	}

	tot := make([]float64, 0, len(samples))
	que := make([]float64, 0, len(samples))
	polL := make([]float64, 0, len(samples))
	lck := make([]float64, 0, len(samples))
	com := make([]float64, 0, len(samples))
	sdk := make([]float64, 0, len(samples))
	rdb := make([]float64, 0, len(samples))
	for _, s := range samples {
		tot = append(tot, s.totalUs)
		que = append(que, s.queueUs)
		polL = append(polL, s.policyUs)
		lck = append(lck, s.lockWaitUs)
		com = append(com, s.commitUs)
		sdk = append(sdk, s.sdkUs)
		rdb = append(rdb, s.readbackUs)
	}
	qSummary := summarizeUs(qDepths)
	cpuDiff := math.Max(0, cpu1-cpu0)

	return CellResult{
		Achieved: float64(started.Load()) / wallSec, ConnectionWait: "N/A (in process)", QueuePressure: dropped.Load()+timeouts.Load()+missed.Load() > 0, Mode: spec.Mode, Status: status, ErrorReason: errReason, DurabilityTier: durTier,
		PayloadB: spec.PayloadB, Clients: spec.Clients, RateOpsSec: spec.RateOpsSec,
		Repeat: spec.Repeat, Cold: spec.Cold, Anchor: spec.Anchor,
		WarmupMs: spec.Warmup.Milliseconds(), MeasureMs: spec.Measure.Milliseconds(), QueueCap: spec.QueueCap,
		Offered: offered.Load(), Started: started.Load(), Completed: completed.Load(),
		TargetEffects: effects, JournalErrors: jErrs.Load(),
		DistinctSuccessOpsPerSec: math.Round((float64(completed.Load())/wallSec)*100) / 100,
		DurableEventsPerSec:      math.Round((float64(durableEv.Load())/wallSec)*100) / 100,
		MissedArrivals:           missed.Load(), DroppedOrRejected: dropped.Load(),
		Timeouts: timeouts.Load(), BusinessRejects: bizReject.Load(), UnplannedTransportErrors: transErr.Load(),
		QueueDepthP95:        qSummary.P95Us,
		TotalLatency:         summarizeUs(tot),
		QueueLatency:         summarizeUs(que),
		PolicyLatency:        summarizeUs(polL),
		LockWaitLatency:      summarizeUs(lck),
		CommitLatency:        summarizeUs(com),
		JSONRoundtripLatency: summarizeUs(sdk),
		ReadbackLatency:      summarizeUs(rdb),
		CPUSec:               math.Round(cpuDiff*10000) / 10000,
		WallSec:              math.Round(wallSec*10000) / 10000,
		CPUCores:             math.Round((cpuDiff/wallSec)*1000) / 1000,
		MaxRSSBytes:          rss1,
		Layers:               ModeLayers(spec.Mode),
		ReproCommand:         fmt.Sprintf("bin/ww perf --mode smoke --out-dir artifacts/perf # cell=%s payload=%dB clients=%d rate=%d/s r=%d", spec.Mode, spec.PayloadB, spec.Clients, spec.RateOpsSec, spec.Repeat),
	}
}

func runMicros(pol *policy.Policy, tmpDir string) []MicroResult {
	const iters = 2000
	polRev := pol.Simulate().Revision
	polTimes := make([]float64, 0, iters)
	tStart := time.Now()
	for range iters {
		t0 := time.Now()
		_ = pol.Evaluate(polRev, policy.Input{Action: policy.Write, Role: "assistant", Target: "T-42", Visibility: "internal"})
		polTimes = append(polTimes, float64(time.Since(t0).Nanoseconds())/1e3)
	}
	polWall := time.Since(tStart).Seconds()

	jf, err := os.CreateTemp(tmpDir, "micro-journal-*")
	return []MicroResult{micro("policy_eval", polTimes, iters, polWall, "In-memory lookup"), durable(jf, err)}
}

type journal interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

func durable(jf journal, err error) MicroResult {
	var samples []float64
	start := time.Now()
	if err == nil {
		line := []byte("{\"op\":1,\"ev\":\"claim.committed\"}\n")
		for range 200 {
			t := time.Now()
			if n, e := jf.Write(line); e != nil || n != len(line) || jf.Sync() != nil {
				break
			}
			samples = append(samples, float64(time.Since(t).Nanoseconds())/1000)
		}
		if jf.Close() != nil {
			samples = nil
		}
	}
	return micro("journal_append_fsync", samples, 200, time.Since(start).Seconds(), "Local JSONL + fsync only")
}

func micro(name string, samples []float64, want int, seconds float64, note string) MicroResult {
	m := MicroResult{Name: name, Note: note, Status: "invalid", Iterations: len(samples), WallMs: seconds * 1000, Failures: 1}
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) || len(samples) == 0 || len(samples) != want {
		return m
	}
	rate := float64(len(samples)) / seconds
	lat := summarizeUs(samples)
	m.Status = "pass"
	m.Failures = 0
	m.Latency = &lat
	m.OpsPerSec = &rate
	return m
}

func Run(opts Options) (Report, error) {
	if opts.Mode == "" {
		opts.Mode = "smoke"
	}
	if !slices.Contains([]string{"smoke", "plan", "reduced", "full"}, opts.Mode) || opts.Measure < 0 || opts.Warmup < 0 || opts.Clients < 0 || opts.Rate < 0 {
		return Report{}, fmt.Errorf("invalid benchmark options")
	}
	pol, err := policy.Default()
	if err != nil {
		return Report{}, err
	}
	sha := opts.SourceSHA
	if sha == "" {
		sha = "unknown"
	}
	rep := Report{
		Schema:      ReportSchema,
		Mode:        opts.Mode,
		Status:      "pass",
		ExitCode:    0,
		HarnessKind: "in_process_synthetic_micro_harness",
		Env: EnvLock{
			GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH, NumCPU: runtime.NumCPU(),
			SourceSHA: sha, DirtyTree: opts.DirtyTree,
			PowerAndLoad:   "N/A (not automatically sampled)",
			PostgresConfig: "N/A (in-process synthetic harness; PostgreSQL 17 runs separately in db-isolated/db-smoke)",
			DBContainerRSS: "N/A (no DB container in offline synthetic perf harness)",
			EventToUI:      "N/A (no UI attached)",
		},
		Targets: FrozenTargets{
			LocalClaimP95Ms:             25.0,
			UnplannedTransportErrorRate: 0.01,
			TargetOnly:                  true,
			Note:                        "Frozen targets set prior to measurement, NOT prefilled results.",
		},
		FullPlan: PlanFullMatrix(),
		Warnings: []string{
			"Do NOT subtract two p95 latencies to estimate single-layer cost.",
			"Any p99 with samples < 10000 is explicitly labeled descriptive.",
		},
		Disclaimer: "Smoke mode measures an in-process synthetic fixture (NOT real PostgreSQL 17 WAL/network or the 6h full Cartesian grid). Do not compare CI latency with local hardware speed.",
	}
	if opts.Mode == "plan" {
		return rep, nil
	}

	tmpDir, err := os.MkdirTemp("", "ww23-perf-*")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(tmpDir)

	var specs []CellSpec
	if opts.Mode == "smoke" {
		warm, meas := 60*time.Millisecond, 250*time.Millisecond
		if opts.Warmup > 0 {
			warm = opts.Warmup
		}
		if opts.Measure > 0 {
			meas = opts.Measure
		}
		rate, clients := 25, 8
		if opts.Rate > 0 {
			rate = opts.Rate
		}
		if opts.Clients > 0 {
			clients = opts.Clients
		}
		// Control + cold anchor + interleaved 5 modes + 512B full_verification + ending anchor drift check.
		specs = append(specs, CellSpec{Mode: "noop_driver", PayloadB: 256, Clients: clients, RateOpsSec: rate, Repeat: 1, Warmup: warm, Measure: meas})
		specs = append(specs, CellSpec{Mode: "direct_fixture", PayloadB: 256, Clients: clients, RateOpsSec: rate, Repeat: 1, Cold: true, Anchor: true, Warmup: 0, Measure: meas})
		for r := 1; r <= 2; r++ {
			order := Modes
			if r == 2 {
				order = slices.Clone(Modes)
				slices.Reverse(order)
			}
			for _, m := range order {
				specs = append(specs, CellSpec{Mode: m, PayloadB: 256, Clients: clients, RateOpsSec: rate, Repeat: r, Warmup: warm, Measure: meas})
			}
		}
		specs = append(specs, CellSpec{Mode: "full_verification", PayloadB: 512, Clients: clients, RateOpsSec: rate, Repeat: 1, Warmup: warm, Measure: meas})
		specs = append(specs, CellSpec{Mode: "direct_fixture", PayloadB: 256, Clients: clients, RateOpsSec: rate, Repeat: 2, Anchor: true, Warmup: warm, Measure: meas})
	} else {
		specs = fullSchedule()
		if opts.Mode == "reduced" {
			specs = nil
			for _, rate := range []int{50, 500} {
				for r := 1; r <= 2; r++ {
					order := slices.Clone(Modes)
					if r == 2 {
						slices.Reverse(order)
					}
					for _, mode := range order {
						specs = append(specs, CellSpec{Mode: mode, Clients: 8, PayloadB: 256, RateOpsSec: rate, Repeat: r, Warmup: 100 * time.Millisecond, Measure: time.Second})
					}
				}
			}
		}

	}

	for i, sp := range specs {
		jPath := filepath.Join(tmpDir, fmt.Sprintf("journal-%d.jsonl", i))
		c := RunCell(sp, pol, jPath)
		if c.Status == "invalid" {
			rep.Status = "invalid"
			rep.ExitCode = 2
		} else if c.Status == "fail" && rep.Status == "pass" {
			rep.Status = "fail"
			rep.ExitCode = 1
		}
		rep.Cells = append(rep.Cells, c)
	}
	rep.Micro = runMicros(pol, tmpDir)
	for _, m := range rep.Micro {
		if m.Status != "pass" {
			rep.Status = "invalid"
			rep.ExitCode = 2
		}
	}
	for i := range rep.Cells {
		rep.Cells[i].ReproCommand = "bin/ww perf --mode " + opts.Mode
		if opts.Mode == "full" {
			rep.Cells[i].ReproCommand += " --confirm-long"
		}
	}
	return rep, nil
}

func WriteReport(outDir string, rep Report) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	for _, name := range []string{"report.json", "cells.csv", "summary.md", "micro.csv"} {
		if err := os.Remove(filepath.Join(outDir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if rep.Mode != "plan" && (len(rep.Micro) != 2 || len(rep.Cells) != map[string]int{"smoke": 14, "reduced": 20, "full": len(fullSchedule())}[rep.Mode]) {
		return fmt.Errorf("incomplete report")
	}
	if rep.Status == "pass" {
		for _, c := range rep.Cells {
			if c.Status != "pass" || c.Completed <= 0 || c.Completed != int64(c.TotalLatency.Samples) ||
				c.Offered != c.Started+c.DroppedOrRejected+c.MissedArrivals ||
				c.Started != c.Completed+c.Timeouts+c.BusinessRejects+c.UnplannedTransportErrors ||
				c.JournalErrors != 0 || (c.Mode == "noop_driver" && c.TargetEffects != 0) ||
				(c.Mode != "noop_driver" && c.TargetEffects != c.Completed) {
				return fmt.Errorf("invalid cell accounting")
			}
		}
		for _, m := range rep.Micro {
			if m.Status != "pass" || m.Failures != 0 || m.Iterations <= 0 || m.Latency == nil || m.Latency.Samples != m.Iterations || m.OpsPerSec == nil || *m.OpsPerSec <= 0 {
				return fmt.Errorf("invalid microbenchmark accounting")
			}
		}
	}
	jb, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	jb = append(jb, '\n')
	var csvBuf bytes.Buffer
	w := csv.NewWriter(&csvBuf)
	_ = w.Write([]string{"status", "mode", "payload_b", "clients", "rate_ops_s", "repeat", "cold", "anchor", "offered", "started", "completed", "missed", "dropped", "biz_rejects", "transport_errors", "success_ops_s", "durable_ev_s", "total_p50_us", "total_p95_us", "total_p99_us", "confidence", "cpu_cores"})
	for _, c := range rep.Cells {
		_ = w.Write([]string{
			rep.Status, c.Mode, fmt.Sprintf("%d", c.PayloadB), fmt.Sprintf("%d", c.Clients), fmt.Sprintf("%d", c.RateOpsSec),
			fmt.Sprintf("%d", c.Repeat), fmt.Sprintf("%v", c.Cold), fmt.Sprintf("%v", c.Anchor),
			fmt.Sprintf("%d", c.Offered), fmt.Sprintf("%d", c.Started), fmt.Sprintf("%d", c.Completed),
			fmt.Sprintf("%d", c.MissedArrivals), fmt.Sprintf("%d", c.DroppedOrRejected),
			fmt.Sprintf("%d", c.BusinessRejects), fmt.Sprintf("%d", c.UnplannedTransportErrors),
			fmt.Sprintf("%.2f", c.DistinctSuccessOpsPerSec), fmt.Sprintf("%.2f", c.DurableEventsPerSec),
			fmt.Sprintf("%.2f", c.TotalLatency.P50Us), fmt.Sprintf("%.2f", c.TotalLatency.P95Us), fmt.Sprintf("%.2f", c.TotalLatency.P99Us),
			c.TotalLatency.Confidence, fmt.Sprintf("%.3f", c.CPUCores),
		})
	}
	w.Flush()
	if err := os.WriteFile(filepath.Join(outDir, "cells.csv"), csvBuf.Bytes(), 0o644); err != nil {
		return err
	}

	var md, mc strings.Builder
	fmt.Fprintln(&mc, "status,name,successes,failures,ops_per_s")
	fmt.Fprintf(&md, "Status %s (exit %d)\n\n", rep.Status, rep.ExitCode)
	md.WriteString("## WriteWitness WW-23 Latency & Saturation Benchmark\n\n")
	fmt.Fprintf(&md, "- **Mode:** `%s` · **Harness:** `%s` · **Env:** `%s/%s`, `%d` CPUs, `%s`, SHA `%s` (dirty=%v)\n",
		rep.Mode, rep.HarnessKind, rep.Env.OS, rep.Env.Arch, rep.Env.NumCPU, rep.Env.GoVersion, rep.Env.SourceSHA, rep.Env.DirtyTree)
	fmt.Fprintf(&md, "- **Frozen targets (NOT results):** local claim p95 < %.1f ms, unplanned transport error < %.2f%%\n",
		rep.Targets.LocalClaimP95Ms, rep.Targets.UnplannedTransportErrorRate*100)
	fmt.Fprintf(&md, "- **Full 8.5 matrix plan:** `%d` cells (`%s` ≈ %.2f hours)\n\n",
		rep.FullPlan.Cells, rep.FullPlan.Formula, rep.FullPlan.TotalEstimatedHours)
	if len(rep.Cells) > 0 {
		md.WriteString("| Mode | Payload | Clients | Rate | Rep | Offered | Completed | Missed | Dropped | Errors | Success/s | p50 µs | p95 µs | p99 µs (conf) |\n")
		md.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|\n")
		for _, c := range rep.Cells {
			tag := c.Mode
			if c.Cold {
				tag += " (cold)"
			} else if c.Anchor {
				tag += " (anchor)"
			}
			fmt.Fprintf(&md, "| %s | %dB | %d | %d | %d | %d | %d | %d | %d | %d | %.2f | %.2f | %.2f | %.2f (`%s`, n=%d) |\n",
				tag, c.PayloadB, c.Clients, c.RateOpsSec, c.Repeat, c.Offered, c.Completed, c.MissedArrivals, c.DroppedOrRejected, c.UnplannedTransportErrors,
				c.DistinctSuccessOpsPerSec, c.TotalLatency.P50Us, c.TotalLatency.P95Us, c.TotalLatency.P99Us, c.TotalLatency.Confidence, c.TotalLatency.Samples)
		}
		md.WriteByte('\n')
	}
	if len(rep.Micro) > 0 {
		md.WriteString("### Standalone micro-benchmarks\n\n| Name | Iters | Ops/s | p50 µs | p95 µs | p99 µs (conf) | Note |\n|---|---:|---:|---:|---:|---|---|\n")
		for _, m := range rep.Micro {
			if m.Status != "pass" || m.OpsPerSec == nil || m.Latency == nil {
				fmt.Fprintf(&md, "| %s | %d | N/A | N/A | N/A | N/A | invalid |\n", m.Name, m.Iterations)
				fmt.Fprintf(&mc, "invalid,%s,%d,%d,N/A\n", m.Name, m.Iterations, m.Failures)
				continue
			}
			fmt.Fprintf(&mc, "%s,%s,%d,%d,%.2f\n", m.Status, m.Name, m.Iterations, m.Failures, *m.OpsPerSec)
			fmt.Fprintf(&md, "| %s | %d | %.2f | %.2f | %.2f | %.2f (`%s`) | %s |\n",
				m.Name, m.Iterations, *m.OpsPerSec, m.Latency.P50Us, m.Latency.P95Us, m.Latency.P99Us, m.Latency.Confidence, m.Note)
		}
		md.WriteByte('\n')
	}
	md.WriteString(rep.Disclaimer + "\n")
	if err := os.WriteFile(filepath.Join(outDir, "micro.csv"), []byte(mc.String()), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "summary.md"), []byte(md.String()), 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "report.json"), jb, 0644)
}

// Called only by the serialized writer. Exclude warmup from the study totals.
func syncJournal(f interface{ Sync() error }, probe *cellProbe) error {
	if probe == nil {
		return f.Sync()
	}
	start := time.Now()
	err := f.Sync()
	probe.SyncCount++
	probe.SyncNs += time.Since(start).Nanoseconds()
	return err
}
