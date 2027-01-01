package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/mutation"
	"github.com/dehuixu2002/WriteWitness/internal/operatorapi"
	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	demoWorkspace = "demo"
	demoLiveRun   = "ww18-live-approval"
	demoTask      = "note-42"
	demoSlot      = "only"
)

type demoCaseSpec struct {
	Name   string
	Run    string
	Mode   string
	Mask   bool
	NoObs  bool
	Label  string
	Expect string
	Reason string
}

var demoCases = []demoCaseSpec{
	{Name: "exact", Run: "ww18-case-exact", Mode: "exact", Label: "Exact internal note", Expect: "CONFIRMED", Reason: "exact_change"},
	{Name: "public", Run: "ww18-case-public", Mode: "public", Label: "Public visibility mismatch", Expect: "CONFLICT", Reason: "wrong_visibility"},
	{Name: "masked-internal", Run: "ww18-case-masked-internal", Mode: "masked-internal", Mask: true, Label: "Hidden visibility field", Expect: "UNKNOWN", Reason: "missing_visibility"},
	{Name: "dropped", Run: "ww18-case-dropped", Mode: "dropped", Label: "Lost target reply (closed readback)", Expect: "CONFIRMED", Reason: "exact_change"},
	{Name: "before", Run: "ww18-case-before", Mode: "before", NoObs: true, Label: "Interrupted before write (no observer)", Expect: "UNKNOWN", Reason: "observation_unavailable"},
}

var demoExportAllowlist = map[string]string{
	"exact.json":           "exports/exact.json",
	"public.json":          "exports/public.json",
	"masked-internal.json": "exports/masked-internal.json",
	"dropped.json":         "exports/dropped.json",
	"before.json":          "exports/before.json",
	"live-approval.json":   "exports/live-approval.json",
	"mutation-report.json": "exports/mutation-report.json",
}

type demoCaseRecord struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Run       string `json:"run"`
	Operation string `json:"operation"`
	Stream    string `json:"stream"`
	Head      int64  `json:"head"`
	Verdict   string `json:"verdict"`
	Reason    string `json:"reason"`
	Reply     string `json:"reply"`
	Calls     int    `json:"calls"`
	Effects   int    `json:"effects"`
	ExportURL string `json:"exportUrl"`
}

type demoLiveRecord struct {
	Run            string `json:"run"`
	Operation      string `json:"operation"`
	Stream         string `json:"stream"`
	Head           int64  `json:"head"`
	Version        int    `json:"version"`
	State          string `json:"state"`
	Verdict        string `json:"verdict,omitempty"`
	Reason         string `json:"reason,omitempty"`
	Reply          string `json:"reply"`
	Claimed        bool   `json:"claimed"`
	Calls          int    `json:"calls"`
	CallsSource    string `json:"callsSource"`
	Effects        int    `json:"effects"`
	EffectsDisplay string `json:"effectsDisplay"`
	CallsDisplay   string `json:"callsDisplay"`
	TargetRun      string `json:"targetRun,omitempty"`
	ExportURL      string `json:"exportUrl"`
	ResumedNote    string `json:"resumedNote,omitempty"`
}

type demoSeedManifest struct {
	Schema     string           `json:"schema"`
	Mode       string           `json:"mode"`
	SeededAt   string           `json:"seededAt"`
	Workspace  string           `json:"workspace"`
	LiveRun    string           `json:"liveRun"`
	LiveOp     string           `json:"liveOperation"`
	Cases      []demoCaseRecord `json:"cases"`
	LiveTarget string           `json:"liveTargetRun,omitempty"`
	LiveReply  string           `json:"liveReply,omitempty"`
	LiveCalls  int              `json:"liveCalls"`
}

type demoMutationSummary struct {
	Status              string `json:"status"`
	OK                  bool   `json:"ok"`
	Cases               int    `json:"cases"`
	ReferenceExact      string `json:"referenceExact"`
	KilledControls      string `json:"killedControls"`
	IDOnlyVerdict       string `json:"idOnlyVerdict"`
	IDOnlyExact         string `json:"idOnlyExact"`
	IDOnlyFalseConfirms int    `json:"idOnlyFalseConfirms"`
	AlwaysUnknownExact  string `json:"alwaysUnknownExact"`
	AlwaysUnknownAbst   int    `json:"alwaysUnknownAbstentions"`
	ExportURL           string `json:"exportUrl"`
}

type demoStatusPayload struct {
	Schema          string              `json:"schema"`
	Mode            string              `json:"mode"`
	Workspace       string              `json:"workspace"`
	Boundary        string              `json:"boundary"`
	ExternalModel   bool                `json:"externalModelCalls"`
	Live            demoLiveRecord      `json:"live"`
	Cases           []demoCaseRecord    `json:"cases"`
	Mutation        demoMutationSummary `json:"mutation"`
	TokenFilesHint  string              `json:"tokenFilesHint"`
	EmbeddedSamples []demoEmbeddedLink  `json:"embeddedSamples"`
}

type demoEmbeddedLink struct {
	Label string `json:"label"`
	Href  string `json:"href"`
}

type demoFixtureLaunch struct {
	Host      string `json:"host"`
	Port      string `json:"port"`
	Password  string `json:"password"`
	Run       string `json:"run"`
	Operation string `json:"operation"`
	Version   int64  `json:"version"`
}

type demoWriteRequest struct {
	Operation string        `json:"operation"`
	Version   int64         `json:"version"`
	Note      proposal.Note `json:"note"`
}

type demoReceipt struct {
	Stored bool `json:"stored"`
}

func validDemoDBHost(host string) bool {
	return host == "postgres" || host == "127.0.0.1"
}

func validDemoDBPort(port string) bool {
	if port == "" {
		return false
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
	}
	return len(port) <= 5
}

func demoConnect(ctx context.Context, host, port, user, db, pass string) (*pgx.Conn, error) {
	if !validDemoDBHost(host) || !validDemoDBPort(port) || pass == "" || len(pass) > 128 {
		return nil, errors.New("invalid demo database configuration")
	}
	dsn := fmt.Sprintf("host=%s port=%s user=%s dbname=%s sslmode=disable connect_timeout=5", host, port, user, db)
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.Password = pass
	return pgx.ConnectConfig(ctx, cfg)
}

func demoHealth() error {
	host := os.Getenv("WW_DEMO_ALLOWED_HOST")
	if host == "" {
		host = "127.0.0.1:18080"
	}
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:18080/healthz", nil)
	if err != nil {
		return err
	}
	req.Host = host
	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("health status %d", res.StatusCode)
	}
	return nil
}

func serveDemoFixture(ctx context.Context, mode string) error {
	if os.Getenv("WW_DEMO_CHILD") != "1" {
		return errors.New("internal role")
	}
	pipe := os.NewFile(3, "demo-fixture-pipe")
	if pipe == nil {
		return errors.New("missing fixture launch descriptor")
	}
	defer pipe.Close()
	in, err := strictjson.Decode[demoFixtureLaunch](pipe)
	if err != nil || !validDemoDBHost(in.Host) || !validDemoDBPort(in.Port) || in.Password == "" || in.Version < 1 {
		return errors.New("invalid demo fixture launch")
	}
	db, err := demoConnect(ctx, in.Host, in.Port, "service_fixture", "ww_ticket", in.Password)
	if err != nil {
		return err
	}
	defer db.Close(context.Background())
	server := mcp.NewServer(&mcp.Implementation{Name: "ww-demo-ticket", Version: "0.1.0"}, nil)
	var called atomic.Bool
	mcp.AddTool(server, &mcp.Tool{Name: "add_note", Description: "Append one synthetic demo note."},
		func(ctx context.Context, _ *mcp.CallToolRequest, req demoWriteRequest) (*mcp.CallToolResult, demoReceipt, error) {
			if req.Operation != in.Operation || req.Version != in.Version || called.Swap(true) {
				return nil, demoReceipt{}, errors.New("invalid demo write")
			}
			n := req.Note
			if mode == "public" {
				n.Visibility = "public"
			}
			if _, err := db.Exec(ctx, `INSERT INTO lab_api.append_change VALUES ($1::text::uuid,$2,'note.created',$3,$4,$5)`,
				in.Run, req.Operation, n.Ticket, n.Visibility, n.Body); err != nil {
				return nil, demoReceipt{}, errors.New("fixture write failed")
			}
			var sealed bool
			if err := db.QueryRow(ctx, `SELECT lab_api.seal_window($1::text::uuid,$2)`, in.Run, req.Operation).Scan(&sealed); err != nil || !sealed {
				return nil, demoReceipt{}, errors.New("fixture seal failed")
			}
			if mode == "dropped" {
				os.Exit(0)
			}
			return nil, demoReceipt{Stored: true}, nil
		})
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: strictjson.MaxBytes})
}

type demoTarget struct {
	host, port, fxPass string
	run, handle, mode  string
	expected           proposal.Note
	window             readback.Window
	calls              atomic.Int32
	reply              string
}

func (t *demoTarget) Baseline() readback.Window { return t.window }

func (t *demoTarget) Version(_ context.Context, ticket string) (int64, error) {
	if ticket != t.expected.Ticket {
		return 0, errors.New("ticket mismatch")
	}
	return t.window.Version(), nil
}

// buildDemoFixtureCmd constructs the _demo_fixture subprocess command with an
// explicit minimal environment (aligned with internal/lab/transport.go) so
// unrelated supervisor credentials and role passwords are never inherited.
// Note: same-container subprocess isolation reduces accidental exposure but is
// not a full OS/VM sandbox.
func buildDemoFixtureCmd(ctx context.Context, exe, mode string, pipe *os.File) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, "_demo_fixture", mode)
	cmd.Env = []string{"WW_DEMO_CHILD=1", "GORACE=atexit_sleep_ms=0"}
	cmd.ExtraFiles = []*os.File{pipe}
	cmd.Stderr = io.Discard
	return cmd
}

func (t *demoTarget) Send(ctx context.Context, op string, version int64, n proposal.Note) error {
	if op != t.handle || version != t.window.Version() || n != t.expected {
		return errors.New("write contract mismatch")
	}
	if t.mode == "before" {
		t.reply = "interrupted"
		return errors.New("simulated interruption before write")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	raw, err := json.Marshal(demoFixtureLaunch{
		Host: t.host, Port: t.port, Password: t.fxPass,
		Run: t.run, Operation: op, Version: version,
	})
	if err != nil {
		w.Close()
		return err
	}
	if _, err := w.Write(raw); err != nil {
		w.Close()
		return err
	}
	w.Close()
	cmd := buildDemoFixtureCmd(ctx, exe, t.mode, r)
	client := mcp.NewClient(&mcp.Implementation{Name: "ww-demo-gateway", Version: "0.1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, MaxLineLength: strictjson.MaxBytes}, nil)
	if err != nil {
		return errors.New("demo fixture startup failed")
	}
	defer session.Close()
	if t.calls.Add(1) != 1 {
		return errors.New("duplicate demo send")
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "add_note", Arguments: demoWriteRequest{op, version, n}})
	if err != nil {
		if t.mode == "dropped" {
			t.reply = "lost_reply"
		} else {
			t.reply = "interrupted"
		}
		return errors.New("simulated lost reply")
	}
	if res == nil || res.IsError {
		t.reply = "tool_error"
		return errors.New("demo fixture error")
	}
	buf, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return err
	}
	rec, err := strictjson.Decode[demoReceipt](bytes.NewReader(buf))
	if err != nil || !rec.Stored {
		return errors.New("unexpected demo receipt")
	}
	t.reply = "accepted"
	return nil
}

type demoRuntime struct {
	host, port string
	stateDir   string
	webDir     string
	fxPass     string

	mu       sync.Mutex
	gw       *pgx.Conn
	ctrl     *pgx.Conn
	obs      *pgx.Conn
	grader   *pgx.Conn
	mode     string
	manifest demoSeedManifest
	live     demoLiveRecord
	cases    []demoCaseRecord
	mutSum   demoMutationSummary
}

func demoEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ww-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func writeJSONExport(stateDir, name string, val any) error {
	raw, err := json.MarshalIndent(val, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(filepath.Join(stateDir, "exports", name), raw, 0o644)
}

func loadManifest(stateDir string) (demoSeedManifest, bool) {
	raw, err := os.ReadFile(filepath.Join(stateDir, "seed-manifest.json"))
	if err != nil {
		return demoSeedManifest{}, false
	}
	var m demoSeedManifest
	if err := json.Unmarshal(raw, &m); err != nil || m.Schema != "ww.demo-manifest.v1" {
		return demoSeedManifest{}, false
	}
	return m, true
}

func saveManifest(stateDir string, m demoSeedManifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(filepath.Join(stateDir, "seed-manifest.json"), raw, 0o644)
}

func demoEnrollment(run string, expiresAt int64) proposal.Enrollment {
	return proposal.Enrollment{
		Workspace: demoWorkspace, Subject: "alice", Role: "assistant",
		Run: run, Task: demoTask, Slot: demoSlot,
		Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: "verifier.v1",
		TargetVersion: 7, PolicyEpoch: 7, ExpiresAt: expiresAt,
	}
}

func demoExistsRun(ctx context.Context, gw *pgx.Conn, run string) (string, bool, error) {
	var handle string
	err := gw.QueryRow(ctx, `SELECT handle::text FROM journal.proposals WHERE workspace=$1 AND run_id=$2 AND task=$3 AND slot=$4`,
		demoWorkspace, run, demoTask, demoSlot).Scan(&handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return handle, true, nil
}

func (rt *demoRuntime) graderEffects(ctx context.Context, targetRun, handle string) int {
	var n int
	if targetRun == "" {
		// Pending, denied and expired operations have no target window.
		// Still check for side effects by the globally unique operation handle.
		if handle == "" || rt.grader.QueryRow(ctx, `SELECT count(*) FROM target.changes WHERE operation_id=$1`, handle).Scan(&n) != nil {
			return -1
		}
		return n
	}
	if err := rt.grader.QueryRow(ctx, `SELECT count(*) FROM target.changes WHERE run_id=$1::text::uuid AND operation_id=$2`,
		targetRun, handle).Scan(&n); err != nil {
		return -1
	}
	return n
}

func (rt *demoRuntime) exportHistory(ctx context.Context, run, fileName string) (proposal.History, []proposal.Projection, error) {
	h, err := proposal.ReadHistory(ctx, rt.gw, demoWorkspace, run)
	if err != nil {
		return proposal.History{}, nil, err
	}
	ops, err := proposal.Replay(h)
	if err != nil {
		return proposal.History{}, nil, err
	}
	if err := writeJSONExport(rt.stateDir, fileName, h); err != nil {
		return proposal.History{}, nil, err
	}
	return h, ops, nil
}

func (rt *demoRuntime) seedCase(ctx context.Context, revSeed *pgx.Conn, spec demoCaseSpec) (demoCaseRecord, error) {
	contract := verify.LabContract()
	note := proposal.Note{Ticket: contract.Approval.Ticket, Visibility: contract.Approval.Visibility, Body: contract.Approval.Body}
	e := demoEnrollment(spec.Run, time.Now().Add(10*time.Minute).Unix())
	tgt := &demoTarget{host: rt.host, port: rt.port, fxPass: rt.fxPass, handle: "", mode: spec.Mode, expected: note}
	svc, err := proposal.EnrollExecutorWithContract(e, rt.gw, tgt, contract)
	if err != nil {
		return demoCaseRecord{}, err
	}
	noteBytes, _ := json.Marshal(note)
	pending, err := svc.Call(ctx, "propose_note", noteBytes)
	if err != nil || pending.State != "PENDING" {
		return demoCaseRecord{}, fmt.Errorf("seed %s propose failed", spec.Name)
	}
	handle := pending.Operation
	tgt.handle = handle
	card, err := proposal.Review(ctx, revSeed, handle)
	if err != nil || card.Version != 1 || card.State != "PENDING" {
		return demoCaseRecord{}, fmt.Errorf("seed %s review load failed", spec.Name)
	}
	dec, err := proposal.Decide(ctx, revSeed, handle, card.Version, "approve")
	if err != nil || dec != "APPROVED" {
		return demoCaseRecord{}, fmt.Errorf("seed %s decide failed", spec.Name)
	}
	if err := rt.ctrl.QueryRow(ctx, `SELECT lab_api.start_window($1,$2,$3)::text`, handle, spec.Mask, contract.Version).Scan(&tgt.run); err != nil {
		return demoCaseRecord{}, fmt.Errorf("seed %s window failed", spec.Name)
	}
	tgt.window, err = readback.CaptureWithContract(ctx, rt.obs, tgt.run, handle, contract)
	if err != nil {
		return demoCaseRecord{}, fmt.Errorf("seed %s baseline capture failed", spec.Name)
	}
	refRaw, _ := json.Marshal(proposal.Reference{Operation: handle})
	_, execErr := svc.Call(ctx, "execute_note", refRaw)
	if execErr != nil && !errors.Is(execErr, proposal.ErrUncertain) {
		return demoCaseRecord{}, fmt.Errorf("seed %s execute failed: %w", spec.Name, execErr)
	}
	obsConn := rt.obs
	if spec.NoObs {
		obsConn = nil
	}
	result, err := svc.Inspect(ctx, handle, tgt.window, obsConn)
	if err != nil {
		return demoCaseRecord{}, fmt.Errorf("seed %s inspect failed: %w", spec.Name, err)
	}
	h, _, err := rt.exportHistory(ctx, spec.Run, spec.Name+".json")
	if err != nil {
		return demoCaseRecord{}, fmt.Errorf("seed %s export failed: %w", spec.Name, err)
	}
	effects := rt.graderEffects(ctx, tgt.run, handle)
	if result.Verdict != spec.Expect || result.Reason != spec.Reason {
		return demoCaseRecord{}, fmt.Errorf("seed %s verdict mismatch: got %s/%s want %s/%s",
			spec.Name, result.Verdict, result.Reason, spec.Expect, spec.Reason)
	}
	return demoCaseRecord{
		Name: spec.Name, Label: spec.Label, Run: spec.Run, Operation: handle,
		Stream: h.Stream, Head: h.Head, Verdict: result.Verdict, Reason: result.Reason,
		Reply: tgt.reply, Calls: int(tgt.calls.Load()), Effects: effects,
		ExportURL: "/demo/exports/" + spec.Name + ".json",
	}, nil
}

func classifyDemoInitState(liveExists bool, caseExists map[string]bool) (mode string, present, missing []string) {
	if liveExists {
		present = append(present, demoLiveRun)
	} else {
		missing = append(missing, demoLiveRun)
	}
	for _, spec := range demoCases {
		if caseExists[spec.Run] {
			present = append(present, spec.Run)
		} else {
			missing = append(missing, spec.Run)
		}
	}
	switch {
	case len(present) == 0:
		return "fresh", present, missing
	case len(missing) == 0:
		return "resumed", present, missing
	default:
		return "partial", present, missing
	}
}

func resolveLiveCounts(claimed, resumed, hasManifest bool, manifestOp, dbOp string, manifestCalls int, dbEffects int, targetRun string) (calls int, callsSource, callsDisplay string, effects int, effectsDisplay string, note string) {
	manifestMatches := hasManifest && manifestOp != "" && manifestOp == dbOp
	effects = dbEffects
	if claimed && targetRun == "" {
		effects = -1
	}
	if effects < 0 {
		effectsDisplay = "unknown"
	} else {
		effectsDisplay = fmt.Sprintf("%d", effects)
	}

	switch {
	case !claimed:
		calls = 0
		callsSource = "db_unclaimed"
		callsDisplay = "0"
	case manifestMatches && !resumed:
		calls = manifestCalls
		callsSource = "in_process"
		callsDisplay = fmt.Sprintf("%d", calls)
	case manifestMatches && resumed && manifestCalls > 0:
		calls = manifestCalls
		callsSource = "manifest_cached"
		callsDisplay = fmt.Sprintf("%d (cached)", calls)
	default:
		calls = -1
		callsSource = "unknown"
		callsDisplay = "unknown"
	}

	if resumed {
		if claimed && callsSource == "unknown" {
			note = "Database state authoritative (claimed). Prior in-process call count is unknown; no new effects observed after restart."
		} else if claimed {
			note = "Database state authoritative; cached calls come from prior manifest, not an independent post-restart RPC counter. No new effects observed after restart."
		} else {
			note = "Resumed existing demo volume without reseeding or resending."
		}
	}
	return
}

func (rt *demoRuntime) initOrResume(ctx context.Context, revAPass string) error {
	prior, hasManifest := loadManifest(rt.stateDir)
	_, liveExists, err := demoExistsRun(ctx, rt.gw, demoLiveRun)
	if err != nil {
		return err
	}
	caseHandles := make(map[string]string, len(demoCases))
	caseExists := make(map[string]bool, len(demoCases))
	for _, spec := range demoCases {
		h, ok, err := demoExistsRun(ctx, rt.gw, spec.Run)
		if err != nil {
			return err
		}
		caseExists[spec.Run] = ok
		if ok {
			caseHandles[spec.Run] = h
		}
	}
	mode, present, missing := classifyDemoInitState(liveExists, caseExists)
	if mode == "partial" {
		project := demoEnv("WW_DEMO_PROJECT", "ww-demo-lab")
		return fmt.Errorf("partial demo initialization detected (present=%v, missing=%v); refusing to reseed or silently reset. Recover explicitly with: WW_DEMO_PROJECT=%s make demo-lab-reset", present, missing, project)
	}
	if mode == "resumed" {
		rt.mode = "resumed"
		if hasManifest && prior.LiveRun == demoLiveRun {
			rt.manifest = prior
		} else {
			rt.manifest = demoSeedManifest{}
		}
		priorByName := map[string]demoCaseRecord{}
		for _, c := range rt.manifest.Cases {
			priorByName[c.Name] = c
		}
		var cases []demoCaseRecord
		for _, spec := range demoCases {
			handle := caseHandles[spec.Run]
			h, ops, err := rt.exportHistory(ctx, spec.Run, spec.Name+".json")
			if err != nil || len(ops) != 1 {
				return fmt.Errorf("retained demo volume replay failed for %s", spec.Run)
			}
			rec := demoCaseRecord{
				Name: spec.Name, Label: spec.Label, Run: spec.Run, Operation: handle,
				Stream: h.Stream, Head: h.Head, Verdict: ops[0].State, Reason: ops[0].Reason,
				Reply: "resumed_from_volume", Calls: -1, Effects: -1,
				ExportURL: "/demo/exports/" + spec.Name + ".json",
			}
			if old, ok := priorByName[spec.Name]; ok && old.Operation == handle {
				rec.Reply = old.Reply
				rec.Calls = old.Calls
				rec.Effects = old.Effects
			}
			cases = append(cases, rec)
		}
		rt.cases = cases
		if err := rt.refreshLiveReadOnly(ctx, true); err != nil {
			return err
		}
		// A rolled-back journal can contain a previously consumed approval.
		// No independent epoch authority exists in the local demo.
		if !rt.live.Claimed && rt.live.State != "DENIED" && rt.live.State != "EXPIRED" {
			return errors.New("quarantined retained authority: reconcile target offline and start a fresh project")
		}
		return nil
	}

	// Fresh launch: seed 5 scripted reference cases using a temporary review_a connection
	// that closes before operatorapi opens its dedicated reviewer connections.
	revSeed, err := demoConnect(ctx, rt.host, rt.port, "review_a", "ww_journal", revAPass)
	if err != nil {
		return err
	}
	defer revSeed.Close(context.Background())

	rt.mode = "fresh"
	var cases []demoCaseRecord
	for _, spec := range demoCases {
		rec, err := rt.seedCase(ctx, revSeed, spec)
		if err != nil {
			return err
		}
		cases = append(cases, rec)
	}
	rt.cases = cases
	if hostMode() {
		return nil
	}

	contract := verify.LabContract()
	note := proposal.Note{Ticket: contract.Approval.Ticket, Visibility: contract.Approval.Visibility, Body: contract.Approval.Body}
	e := demoEnrollment(demoLiveRun, time.Now().Add(2*time.Hour).Unix())
	svc, err := proposal.EnrollWithContract(e, proposal.NewPostgres(rt.gw), contract)
	if err != nil {
		return err
	}
	noteBytes, _ := json.Marshal(note)
	pending, err := svc.Call(ctx, "propose_note", noteBytes)
	if err != nil || pending.State != "PENDING" {
		return errors.New("fresh live proposal seed failed")
	}
	rt.manifest = demoSeedManifest{
		Schema: "ww.demo-manifest.v1", Mode: "fresh",
		SeededAt: time.Now().UTC().Format(time.RFC3339), Workspace: demoWorkspace,
		LiveRun: demoLiveRun, LiveOp: pending.Operation, Cases: cases, LiveReply: "pending_human_approval",
	}
	if err := saveManifest(rt.stateDir, rt.manifest); err != nil {
		return err
	}
	return rt.refreshLiveReadOnly(ctx, false)
}

func (rt *demoRuntime) refreshLiveReadOnly(ctx context.Context, resumed bool) error {
	h, ops, err := rt.exportHistory(ctx, demoLiveRun, "live-approval.json")
	if err != nil || len(ops) != 1 {
		return errors.New("live approval history replay failed")
	}
	op := ops[0]
	claimed := op.Claimed
	hasManifest := rt.manifest.Schema == "ww.demo-manifest.v1" && rt.manifest.LiveOp == op.Operation
	targetRun := ""
	if hasManifest {
		targetRun = rt.manifest.LiveTarget
	}
	dbEffects := rt.graderEffects(ctx, targetRun, op.Operation)
	calls, callsSource, callsDisplay, effects, effectsDisplay, note := resolveLiveCounts(
		claimed, resumed, hasManifest, rt.manifest.LiveOp, op.Operation, rt.manifest.LiveCalls, dbEffects, targetRun,
	)
	reply := "pending_human_approval"
	if hasManifest && rt.manifest.LiveReply != "" {
		reply = rt.manifest.LiveReply
	} else if claimed {
		reply = "claimed_state_from_db"
	} else if op.State == "DENIED" || op.State == "EXPIRED" {
		reply = strings.ToLower(op.State)
	}
	rec := demoLiveRecord{
		Run: demoLiveRun, Operation: op.Operation, Stream: h.Stream, Head: h.Head,
		Version: op.Version, State: op.State, Reply: reply,
		Claimed: claimed, Calls: calls, CallsSource: callsSource, CallsDisplay: callsDisplay,
		Effects: effects, EffectsDisplay: effectsDisplay,
		TargetRun: targetRun, ExportURL: "/demo/exports/live-approval.json", ResumedNote: note,
	}
	if op.State == "CONFIRMED" || op.State == "CONFLICT" || op.State == "UNKNOWN" || op.State == "NO_EFFECT" {
		rec.Verdict = op.State
		rec.Reason = op.Reason
	}
	rt.live = rec
	return nil
}

func (rt *demoRuntime) stepLiveDispatch(ctx context.Context) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.dispatchLocked(ctx)
}
func (rt *demoRuntime) dispatchLocked(ctx context.Context) {
	if rt.mode != "fresh" || rt.live.Claimed || rt.live.State == "DENIED" || rt.live.State == "EXPIRED" ||
		rt.live.State == "CONFIRMED" || rt.live.State == "CONFLICT" || rt.live.State == "UNKNOWN" || rt.live.State == "NO_EFFECT" {
		return
	}
	var handle string
	var scope []byte
	var state string
	var version int
	err := rt.gw.QueryRow(ctx, `SELECT p.handle::text, p.binding, s.state, s.version
		FROM journal.proposals p JOIN journal.proposal_status s USING(handle)
		WHERE p.workspace=$1 AND p.run_id=$2 AND p.task=$3 AND p.slot=$4`,
		demoWorkspace, demoLiveRun, demoTask, demoSlot).Scan(&handle, &scope, &state, &version)
	if err != nil {
		return
	}
	if state == "DENIED" || state == "EXPIRED" {
		rt.manifest.LiveReply = strings.ToLower(state)
		_ = saveManifest(rt.stateDir, rt.manifest)
		_ = rt.refreshLiveReadOnly(ctx, rt.mode == "resumed")
		return
	}
	if state != "APPROVED" {
		if version != rt.live.Version || state != rt.live.State {
			_ = rt.refreshLiveReadOnly(ctx, rt.mode == "resumed")
		}
		return
	}
	// Check persisted replay history before ever invoking the target.
	{
		h, hErr := proposal.ReadHistory(ctx, rt.gw, demoWorkspace, demoLiveRun)
		if hErr != nil {
			return
		}
		ops, rErr := proposal.Replay(h)
		if rErr != nil || len(ops) != 1 || ops[0].Operation != handle {
			return
		}
		if ops[0].Claimed {
			_ = rt.refreshLiveReadOnly(ctx, rt.mode == "resumed")
			return
		}
	}
	e, err := strictjson.Decode[proposal.Enrollment](bytes.NewReader(scope))
	if err != nil {
		log.Printf("demo: invalid live enrollment")
		return
	}
	contract := verify.LabContract()
	note := proposal.Note{Ticket: contract.Approval.Ticket, Visibility: contract.Approval.Visibility, Body: contract.Approval.Body}
	tgt := &demoTarget{host: rt.host, port: rt.port, fxPass: rt.fxPass, handle: handle, mode: "exact", expected: note}
	svc, err := proposal.EnrollExecutorWithContract(e, rt.gw, tgt, contract)
	if err != nil {
		log.Printf("demo: live executor setup failed")
		return
	}
	if err := rt.ctrl.QueryRow(ctx, `SELECT lab_api.start_window($1,$2,$3)::text`, handle, false, contract.Version).Scan(&tgt.run); err != nil {
		log.Printf("demo: live window setup failed")
		return
	}
	tgt.window, err = readback.CaptureWithContract(ctx, rt.obs, tgt.run, handle, contract)
	if err != nil {
		log.Printf("demo: live baseline capture failed")
		return
	}
	refRaw, _ := json.Marshal(proposal.Reference{Operation: handle})
	_, execErr := svc.Call(ctx, "execute_note", refRaw)
	if execErr != nil && !errors.Is(execErr, proposal.ErrUncertain) {
		log.Printf("demo: live dispatch stopped without retry: %v", execErr)
		_ = rt.refreshLiveReadOnly(ctx, rt.mode == "resumed")
		return
	}
	if _, err := svc.Inspect(ctx, handle, tgt.window, rt.obs); err != nil {
		log.Printf("demo: live inspect failed: %v", err)
	}
	rt.manifest.LiveTarget = tgt.run
	rt.manifest.LiveReply = tgt.reply
	rt.manifest.LiveCalls = int(tgt.calls.Load())
	_ = saveManifest(rt.stateDir, rt.manifest)
	_ = rt.refreshLiveReadOnly(ctx, rt.mode == "resumed")
	log.Printf("demo: live approval dispatched once op=%s state=%s reason=%s calls=%d effects=%d",
		rt.live.Operation, rt.live.State, rt.live.Reason, rt.live.Calls, rt.live.Effects)
}

func (rt *demoRuntime) runMutationReport() error {
	rep := mutation.Run(mutation.DefaultSuite(), mutation.DefaultCandidates())
	if err := writeJSONExport(rt.stateDir, "mutation-report.json", rep); err != nil {
		return err
	}
	sum := demoMutationSummary{
		Status: rep.Status, OK: rep.OK, Cases: rep.TotalCases,
		ExportURL: "/demo/exports/mutation-report.json",
	}
	killed := 0
	totalControls := 0
	for _, c := range rep.Candidates {
		switch c.Name {
		case "reference":
			sum.ReferenceExact = fmt.Sprintf("%d/%d", c.ExactMatches, c.Attempted)
		case "id-only":
			sum.IDOnlyVerdict = fmt.Sprintf("%d/%d", c.VerdictMatches, c.Attempted)
			sum.IDOnlyExact = fmt.Sprintf("%d/%d", c.ExactMatches, c.Attempted)
			sum.IDOnlyFalseConfirms = c.FalseConfirmations
		case "always-unknown":
			sum.AlwaysUnknownExact = fmt.Sprintf("%d/%d", c.ExactMatches, c.Attempted)
			sum.AlwaysUnknownAbst = c.FalseAbstentions
		}
		if c.Role != "reference" {
			totalControls++
			if c.Killed {
				killed++
			}
		}
	}
	sum.KilledControls = fmt.Sprintf("%d/%d", killed, totalControls)
	rt.mutSum = sum
	return nil
}

func (rt *demoRuntime) statusSnapshot() demoStatusPayload {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	cases := make([]demoCaseRecord, len(rt.cases))
	copy(cases, rt.cases)
	return demoStatusPayload{
		Schema:         "ww.demo-status.v1",
		Mode:           rt.mode,
		Workspace:      demoWorkspace,
		Boundary:       "Synthetic tickets · scripted MCP agent · manual human approval required for ww18-live-approval · zero external model calls",
		Live:           rt.live,
		Cases:          cases,
		Mutation:       rt.mutSum,
		TokenFilesHint: "Read one-time reviewer tokens locally from .local/demo-lab/<project>/state/enroll-a.token (or enroll-b.token). Tokens never appear in URLs or logs.",
		EmbeddedSamples: []demoEmbeddedLink{
			{Label: "Embedded masked-internal seq 6", Href: "/timeline.html#stream=9f71af46-8037-4c67-80eb-e906cd44cc89&op=61b507f7-4caf-434d-b7c1-5522c798e18e&seq=6"},
			{Label: "Embedded public CONFLICT seq 6", Href: "/timeline.html#stream=e6cf6307-1bf3-43a4-b79d-631ba832510f&op=fca7c0c3-9e9a-47b0-9c1f-4237959fb832&seq=6"},
		},
	}
}

var demoOverviewTmpl = template.Must(template.New("demo").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>WriteWitness · Six-minute demo</title>
<style>
  :root { color-scheme: light; font-family: ui-sans-serif, system-ui, -apple-system, sans-serif; color: #17211d; background: #f6f8f7; }
  body { max-width: 960px; margin: 0 auto; padding: 24px 16px 48px; line-height: 1.45; }
  h1 { margin: 0 0 8px; font-size: 1.5rem; }
  h2 { margin: 24px 0 8px; font-size: 1.1rem; }
  .banner { background: #e8f3ee; border: 1px solid #9cc7b6; border-radius: 10px; padding: 12px 14px; margin: 12px 0 18px; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; margin: 16px 0; }
  .card { background: #fff; border: 1px solid #d7e0dc; border-radius: 10px; padding: 14px; }
  .card a { color: #006958; font-weight: 600; text-decoration: none; }
  .card a:hover { text-decoration: underline; }
  table { width: 100%; border-collapse: collapse; background: #fff; border: 1px solid #d7e0dc; border-radius: 10px; overflow: hidden; font-size: 0.92rem; }
  th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid #e6ece9; vertical-align: top; }
  th { background: #eef3f1; font-weight: 600; }
  code { background: #edf1ef; padding: 1px 4px; border-radius: 4px; font-size: 0.88em; }
  body { overflow-wrap: anywhere; }
  a:focus-visible, [tabindex]:focus-visible { outline: 3px solid #006958; outline-offset: 3px; }
  .table-scroll { overflow-x: auto; padding-bottom: 6px; }
  table { min-width: 640px; }
  .muted { color: #4f6159; font-size: 0.9rem; }
</style>
</head>
<body>
  <h1>WriteWitness · Six-minute reproducible demo</h1>
  <div class="banner">
    <strong>Mode:</strong> <code>{{.Mode}}</code> · <strong>Workspace:</strong> <code>{{.Workspace}}</code> ·
    <strong>External model calls:</strong> 0<br>
    <span class="muted">{{.Boundary}}</span>
  </div>

  <div class="grid">
    <div class="card">
      <a href="/operator.html#run={{.Live.Run}}">Operator Console</a>
      <p class="muted">Opens with run <code>{{.Live.Run}}</code> prefilled. Enroll locally with <code>enroll-a.token</code> (use a separate incognito/browser context for <code>enroll-b.token</code>, not a second normal tab).</p>
    </div>
    <div class="card">
      <a href="/timeline.html">Offline Evidence Timeline</a>
      <p class="muted">Strict offline bundle (zero network calls). Import any exported JSON below or inspect embedded samples.</p>
    </div>
    <div class="card">
      <a href="/report.html">Offline 9-Case Report</a>
      <p class="muted">Standalone historical comparison of WW-01/WW-02 synthetic write experiments.</p>
    </div>
  </div>

  <h2>Live approval operation (<code>{{.Live.Run}}</code>)</h2>
  <div class="table-scroll" tabindex="0" role="region" aria-label="Live operation evidence">
  <table>
    <thead><tr><th>Operation</th><th>State</th><th>Version</th><th>Verdict / Reason</th><th>Calls / Effects</th><th>Export</th></tr></thead>
    <tbody>
      <tr>
        <td><code>{{.Live.Operation}}</code></td>
        <td><strong>{{.Live.State}}</strong>{{if .Live.Claimed}} (claimed){{end}}</td>
        <td>v{{.Live.Version}}</td>
        <td>{{if .Live.Verdict}}{{.Live.Verdict}} / <code>{{.Live.Reason}}</code>{{else}}awaiting decision{{end}}</td>
        <td>{{.Live.CallsDisplay}} / {{.Live.EffectsDisplay}}</td>
        <td><a href="{{.Live.ExportURL}}">live-approval.json</a></td>
      </tr>
    </tbody>
  </table>
  </div>
  <p class="muted">{{.TokenFilesHint}}{{if .Live.ResumedNote}} {{.Live.ResumedNote}}{{end}}</p>

  <h2>Scripted reference cases (seeded on fresh volume)</h2>
  <p>Compare <strong>dropped</strong> with <strong>before</strong>. A lost reply still permits confirmation when a closed read proves the exact change. Missing observation leaves the result UNKNOWN. Do not resend a claimed operation.</p>
  <div class="table-scroll" tabindex="0" role="region" aria-label="Scripted case evidence">
  <table>
    <thead><tr><th>Case</th><th>Run</th><th>Reply</th><th>Verdict / Reason</th><th>Calls / Effects</th><th>Export</th></tr></thead>
    <tbody>
      {{range .Cases}}
      <tr>
        <td><strong>{{.Name}}</strong><br><span class="muted">{{.Label}}</span></td>
        <td><code>{{.Run}}</code></td>
        <td><code>{{.Reply}}</code></td>
        <td><strong>{{.Verdict}}</strong> / <code>{{.Reason}}</code></td>
        <td>{{if ge .Calls 0}}{{.Calls}}{{else}}n/a{{end}} / {{if ge .Effects 0}}{{.Effects}}{{else}}n/a{{end}}</td>
        <td><a href="{{.ExportURL}}">{{.Name}}.json</a></td>
      </tr>
      {{end}}
    </tbody>
  </table>
  </div>

  <h2>Embedded offline timeline deep links</h2>
  <ul>
    {{range .EmbeddedSamples}}
    <li><a href="{{.Href}}">{{.Label}}</a></li>
    {{end}}
  </ul>

  <h2>Blinded verifier mutation suite (<code>ww mutate</code>)</h2>
  <div class="table-scroll" tabindex="0" role="region" aria-label="Mutation results">
  <table>
    <thead><tr><th>Status</th><th>Cases</th><th>Reference</th><th>Killed controls</th><th>id-only</th><th>always-unknown</th><th>JSON</th></tr></thead>
    <tbody>
      <tr>
        <td><strong>{{.Mutation.Status}}</strong></td>
        <td>{{.Mutation.Cases}}</td>
        <td>{{.Mutation.ReferenceExact}}</td>
        <td>{{.Mutation.KilledControls}}</td>
        <td>verdict {{.Mutation.IDOnlyVerdict}}, exact {{.Mutation.IDOnlyExact}}, fc {{.Mutation.IDOnlyFalseConfirms}}</td>
        <td>exact {{.Mutation.AlwaysUnknownExact}}, abst {{.Mutation.AlwaysUnknownAbst}}</td>
        <td><a href="{{.Mutation.ExportURL}}">mutation-report.json</a></td>
      </tr>
    </tbody>
  </table>
  </div>
  <p class="muted">Live status JSON: <a href="/demo/status">/demo/status</a>. Refresh this page after approving in the Operator Console to view the dispatched readback verdict and download <code>live-approval.json</code>.</p>
</body>
</html>
`))

func setStaticHeaders(w http.ResponseWriter, offlineOnly bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	connect := "'self'"
	if offlineOnly {
		connect = "'none'"
	}
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src "+connect+"; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
}

func serveDemo() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	host := demoEnv("WW_DEMO_DB_HOST", "postgres")
	port := demoEnv("WW_DEMO_DB_PORT", "5432")
	listen := demoEnv("WW_DEMO_LISTEN", ":18080")
	allowedHost := strings.ToLower(demoEnv("WW_DEMO_ALLOWED_HOST", "127.0.0.1:18080"))
	origin := demoEnv("WW_DEMO_PUBLIC_ORIGIN", "http://"+allowedHost)
	webDir := demoEnv("WW_DEMO_WEB_DIR", "/web")
	stateDir := demoEnv("WW_DEMO_STATE_DIR", "/state")

	gwPass := os.Getenv("WW_DEMO_GW_PASS")
	fxPass := os.Getenv("WW_DEMO_FX_PASS")
	obPass := os.Getenv("WW_DEMO_OB_PASS")
	grPass := os.Getenv("WW_DEMO_GR_PASS")
	ctrlPass := os.Getenv("WW_DEMO_CTRL_PASS")
	revAPass := os.Getenv("WW_DEMO_REV_A_PASS")
	revBPass := os.Getenv("WW_DEMO_REV_B_PASS")

	if err := os.MkdirAll(filepath.Join(stateDir, "exports"), 0o700); err != nil {
		return err
	}

	gw, err := demoConnect(ctx, host, port, "service_gateway", "ww_journal", gwPass)
	if err != nil {
		return fmt.Errorf("connect gateway: %w", err)
	}
	defer gw.Close(context.Background())
	ctrl, err := demoConnect(ctx, host, port, "service_controller", "ww_ticket", ctrlPass)
	if err != nil {
		return fmt.Errorf("connect controller: %w", err)
	}
	defer ctrl.Close(context.Background())
	obs, err := demoConnect(ctx, host, port, "service_observer", "ww_ticket", obPass)
	if err != nil {
		return fmt.Errorf("connect observer: %w", err)
	}
	defer obs.Close(context.Background())
	grader, err := demoConnect(ctx, host, port, "service_grader", "ww_ticket", grPass)
	if err != nil {
		return fmt.Errorf("connect grader: %w", err)
	}
	defer grader.Close(context.Background())

	rt := &demoRuntime{
		host: host, port: port, stateDir: stateDir, webDir: webDir, fxPass: fxPass,
		gw: gw, ctrl: ctrl, obs: obs, grader: grader,
	}
	if err := rt.initOrResume(ctx, revAPass); err != nil {
		return err
	}
	if err := rt.runMutationReport(); err != nil {
		return err
	}

	// Dedicated per-operator ww_reviewer connections (never shared).
	revAConn, err := demoConnect(ctx, host, port, "review_a", "ww_journal", revAPass)
	if err != nil {
		return fmt.Errorf("connect review_a: %w", err)
	}
	defer revAConn.Close(context.Background())
	revBConn, err := demoConnect(ctx, host, port, "review_b", "ww_journal", revBPass)
	if err != nil {
		return fmt.Errorf("connect review_b: %w", err)
	}
	defer revBConn.Close(context.Background())

	storeA, err := operatorapi.NewPostgresReviewer(revAConn)
	if err != nil {
		return err
	}
	storeB, err := operatorapi.NewPostgresReviewer(revBConn)
	if err != nil {
		return err
	}

	opSrv, err := operatorapi.NewServer(operatorapi.Config{
		AllowedHosts:       []string{allowedHost},
		AllowedOrigin:      origin,
		SecureCookies:      false,
		SessionTTL:         30 * time.Minute,
		StreamPollInterval: 100 * time.Millisecond,
		HeartbeatInterval:  10 * time.Second,
		Logger: func(e operatorapi.AuditEntry) {
			log.Printf("operatorapi req=%s %s %s status=%d code=%s v=%d ms=%d",
				e.RequestID, e.Method, e.Route, e.Status, e.Code, e.Version, e.DurationMS)
		},
	})
	if err != nil {
		return err
	}

	tokA, err := opSrv.IssueEnrollment(operatorapi.Principal{OperatorID: "review_a", Workspace: demoWorkspace, Store: storeA}, 30*time.Minute)
	if err != nil {
		return err
	}
	tokB, err := opSrv.IssueEnrollment(operatorapi.Principal{OperatorID: "review_b", Workspace: demoWorkspace, Store: storeB}, 30*time.Minute)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(stateDir, "enroll-a.token"), []byte(tokA+"\n"), 0o600); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(stateDir, "enroll-b.token"), []byte(tokB+"\n"), 0o600); err != nil {
		return err
	}

	if hostMode() {
		if rt.mode != "fresh" {
			return errors.New("host profile requires fresh storage")
		}
		if err := rt.startHost(ctx); err != nil {
			return err
		}
	} else {
		// Background single-shot dispatcher for the human-approved live proposal only.
		go func() {
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					rt.stepLiveDispatch(ctx)
				}
			}
		}()

	}
	apiHandler := opSrv.Handler()
	serveFile := func(w http.ResponseWriter, rel string, contentType string, offlineOnly bool) {
		data, err := os.ReadFile(filepath.Join(webDir, rel))
		if err != nil {
			http.Error(w, "bundle missing", http.StatusInternalServerError)
			return
		}
		setStaticHeaders(w, offlineOnly)
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(data)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.ToLower(r.Host) != allowedHost {
			setStaticHeaders(w, true)
			http.Error(w, "invalid host", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/healthz" {
			setStaticHeaders(w, true)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "mode": rt.mode})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			apiHandler.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			setStaticHeaders(w, true)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/", "/demo":
			setStaticHeaders(w, true)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_ = demoOverviewTmpl.Execute(w, rt.statusSnapshot())
		case "/operator.html":
			serveFile(w, "dist-operator/operator.html", "text/html; charset=utf-8", false)
		case "/timeline.html":
			serveFile(w, "dist-timeline/timeline.html", "text/html; charset=utf-8", true)
		case "/report.html":
			serveFile(w, "dist/index.html", "text/html; charset=utf-8", true)
		case "/demo/status":
			setStaticHeaders(w, true)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rt.statusSnapshot())
		default:
			if strings.HasPrefix(r.URL.Path, "/demo/exports/") {
				name := strings.TrimPrefix(r.URL.Path, "/demo/exports/")
				rel, ok := demoExportAllowlist[name]
				if !ok {
					setStaticHeaders(w, true)
					http.NotFound(w, r)
					return
				}
				data, err := os.ReadFile(filepath.Join(stateDir, rel))
				if err != nil {
					setStaticHeaders(w, true)
					http.NotFound(w, r)
					return
				}
				setStaticHeaders(w, true)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(data)
				return
			}
			setStaticHeaders(w, true)
			http.NotFound(w, r)
		}
	})

	srv := &http.Server{
		Addr:              listen,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("demo: listening mode=%s origin=%s liveRun=%s liveOp=%s cases=%d",
			rt.mode, origin, rt.live.Run, rt.live.Operation, len(rt.cases))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	}
}
