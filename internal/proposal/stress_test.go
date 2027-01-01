//go:build dbintegration

package proposal

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"testing"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
)

type recoveryLab struct {
	gw, reviewer, control, observer, writer, grader *pgx.Conn
}
type studyOp struct {
	actor  Enrollment
	svc    *Service
	id     string
	ref    []byte
	target *attrStub
}

func (l recoveryLab) prepare(t *testing.T, ctx context.Context, run string) studyOp {
	t.Helper()
	target := &attrStub{sealAfter: true}
	e, s, id, ref := prepareAttrOp(t, ctx, l.gw, l.reviewer, l.control, l.observer, l.writer, run, "verifier.v1", verify.LabContract(), false, false, target)
	return studyOp{e, s, id, ref, target}
}

func (l recoveryLab) crash(t *testing.T, ctx context.Context, o studyOp) {
	t.Helper()
	if killWinner(t, ctx, crashInput{o.actor, o.id, o.target.run}, l.writer) != 1 {
		t.Fatal("expected one original send")
	}
}

// Check an actual retry, independent physical rows and replay after each cut.
func (l recoveryLab) check(t *testing.T, ctx context.Context, o studyOp, state string, version, rows int, calls int32) {
	t.Helper()
	st, err := o.svc.Call(ctx, "execute_note", o.ref)
	if err != nil || st.State != state || !st.Claimed || o.target.calls.Load() != calls {
		t.Fatalf("%s: retry=%v err=%v target calls=%d", o.actor.Run, st, err, o.target.calls.Load())
	}
	var count int
	if err = l.grader.QueryRow(ctx, "SELECT count(*) FROM target.changes WHERE operation_id=$1", o.id).Scan(&count); err != nil || count != rows {
		t.Fatalf("effects=%d want=%d err=%v", count, rows, err)
	}
	h, err := ReadHistory(ctx, l.gw, o.actor.Workspace, o.actor.Run)
	if err != nil {
		t.Fatal(err)
	}
	ops, err := Replay(h)
	if err != nil || len(ops) != 1 || ops[0].State != state || ops[0].Version != version || !ops[0].Claimed {
		t.Fatalf("replay %s: %v %v", o.actor.Run, ops, err)
	}
}

type readerPair struct{ gw, obs *pgx.Conn }

func TestRecoveryStudy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	gateway := func() *pgx.Conn { return testLogin(t, ctx, "service_gateway", "ww_journal", "PGPASSWORD") }
	observer := func() *pgx.Conn { return testLogin(t, ctx, "service_observer", "ww_ticket", "WW_TEST_OBSERVER") }
	writer := func() *pgx.Conn { return testLogin(t, ctx, "service_fixture", "ww_ticket", "WW_TEST_WRITER") }
	l := recoveryLab{gateway(), testLogin(t, ctx, "review_a", "ww_journal", "WW_TEST_REVIEW"), testLogin(t, ctx, "service_controller", "ww_ticket", "WW_TEST_CONTROL"), observer(), writer(), testLogin(t, ctx, "service_grader", "ww_ticket", "WW_TEST_GRADER")}

	// Leave both the target insert and the seal in the parent's transaction.
	// The sender exits by SIGKILL before that transaction becomes visible.
	late := l.prepare(t, ctx, "s3-late")
	tx, err := l.writer.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	l.crash(t, ctx, late)
	waitRecoverOne(t, ctx, l.gw, l.observer, "demo", late.actor.Run)
	l.check(t, ctx, late, verify.Unknown, 4, 0, 0)
	old := late.target.window.Observe(ctx, l.observer)
	if old.Result.Verdict != verify.Unknown {
		t.Fatal("expected open window")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	waitRecoverOne(t, ctx, l.gw, l.observer, "demo", late.actor.Run)
	l.check(t, ctx, late, verify.Confirmed, 5, 1, 0)
	stale := gateway()
	_, err = recordEvidence(ctx, stale, late.id, []byte(late.svc.scope.identity), late.target.run, 1, old)
	if !errors.Is(err, ErrNoClaim) {
		t.Fatalf("stale generation accepted: %v", err)
	}
	l.check(t, ctx, late, verify.Confirmed, 5, 1, 0)
	t.Log("late SIGKILL UNKNOWN -> CONFIRMED, stale generation rejected, effects=1 redispatches=0")

	var readers []readerPair
	for _, n := range []int{1, 8, 32, 64} {
		for len(readers) < n {
			readers = append(readers, readerPair{gateway(), observer()})
		}
		o := l.prepare(t, ctx, fmt.Sprintf("s3-race-%d", n))
		l.crash(t, ctx, o)
		// Real queue delay is one second. Do not rewrite any lease timestamps.
		time.Sleep(1100 * time.Millisecond)
		var ready, done sync.WaitGroup
		ready.Add(n)
		done.Add(n)
		start := make(chan struct{})
		results := make([]int, n)
		for i, r := range readers {
			go func() {
				defer done.Done()
				ready.Done()
				<-start
				count, e := Recover(ctx, r.gw, r.obs, "demo", o.actor.Run, 1)
				if e != nil {
					t.Errorf("reader %d: %v", i, e)
				}
				results[i] = count
			}()
		}
		ready.Wait()
		close(start)
		done.Wait()
		total := 0
		for i, count := range results {
			total += count
			var state string
			if err := readers[i].gw.QueryRow(ctx, "SELECT state FROM journal.proposal_status WHERE handle=$1::text::uuid", o.id).Scan(&state); err != nil || state != verify.Confirmed {
				t.Fatalf("reader %d: %s %v", i, state, err)
			}
		}
		if total != 1 {
			t.Fatalf("readers=%d observations=%d", n, total)
		}
		l.check(t, ctx, o, verify.Confirmed, 4, 1, 0)
		t.Logf("readers=%d observers=%d recorded=%d confirmed=%d effects=1 redispatches=0", n, n, total, n)
	}
	for _, r := range readers[2:] {
		r.obs.Close(ctx)
		r.gw.Close(ctx)
	}
	lanes := []recoveryLab{l}
	for i := 1; i <= 3; i++ {
		db := fmt.Sprintf("ww_mix%d", i)
		lanes = append(lanes, recoveryLab{
			l.gw, l.reviewer, testLogin(t, ctx, "service_controller", db, "WW_TEST_CONTROL"),
			testLogin(t, ctx, "service_observer", db, "WW_TEST_OBSERVER"),
			testLogin(t, ctx, "service_fixture", db, "WW_TEST_WRITER"),
			testLogin(t, ctx, "service_grader", db, "WW_TEST_GRADER")})
	}
	mixedStudy(t, ctx, lanes, []*pgx.Conn{readers[0].gw, readers[1].gw})
}

type mixedJob struct {
	op            studyOp
	lane          recoveryLab
	recovery      bool
	wait, service time.Duration
	err           error
}

func (j *mixedJob) run(ctx context.Context, gw *pgx.Conn) error {
	o := j.op
	if j.recovery {
		n, err := Recover(ctx, gw, j.lane.observer, "demo", o.actor.Run, 1)
		if err != nil || n != 1 {
			return fmt.Errorf("recorded=%d err=%v", n, err)
		}
		return nil
	}
	svc, err := EnrollExecutorWithContract(o.actor, gw, o.target, verify.LabContract())
	if err != nil {
		return err
	}
	if _, err = svc.Call(ctx, "execute_note", o.ref); err != nil {
		return err
	}
	result, err := svc.Inspect(ctx, o.id, o.target.window, j.lane.observer)
	if err != nil || result.Verdict != verify.Confirmed {
		return fmt.Errorf("verdict=%s err=%v", result.Verdict, err)
	}
	return nil
}

// In each wave three ordinary bursts share the same two gateway sessions.
// One burst also includes a due recovery after a real sender crash.
func mixedStudy(t *testing.T, ctx context.Context, lanes []recoveryLab, gateways []*pgx.Conn) {
	pool := make(chan *pgx.Conn, len(gateways))
	var pids []int32
	for _, g := range gateways {
		pool <- g
		pids = append(pids, int32(g.PgConn().PID()))
	}
	for _, l := range lanes {
		pids = append(pids, int32(l.observer.PgConn().PID()), int32(l.writer.PgConn().PID()))
	}
	var wait, recovery, endToEnd []time.Duration
	samples, waiting, maxWaiting, contended := 0, 0, 0, 0
	for wave := range 20 {
		fault := lanes[0].prepare(t, ctx, fmt.Sprintf("s3-fault-%d", wave))
		lanes[0].crash(t, ctx, fault)
		time.Sleep(1100 * time.Millisecond)
		for burst := range 3 {
			jobs := make([]mixedJob, 0, 4)
			for i, l := range lanes[1:] {
				o := l.prepare(t, ctx, fmt.Sprintf("s3-normal-%d-%d-%d", wave, burst, i))
				jobs = append(jobs, mixedJob{op: o, lane: l})
			}
			if burst == wave%3 {
				jobs = append(jobs, mixedJob{op: fault, lane: lanes[0], recovery: true})
			}
			var ready, workers sync.WaitGroup
			ready.Add(len(jobs))
			workers.Add(len(jobs))
			start := make(chan struct{})
			var begin time.Time
			blocked := make(chan struct{}, len(jobs))
			for i := range jobs {
				j := &jobs[i]
				go func() {
					defer workers.Done()
					ready.Done()
					<-start
					var g *pgx.Conn
					select {
					case g = <-pool:
					default:
						blocked <- struct{}{}
						g = <-pool
					}
					at := time.Now()
					j.wait = at.Sub(begin)
					j.err = j.run(ctx, g)
					j.service = time.Since(at)
					pool <- g
				}()
			}
			done := make(chan struct{})
			go func() { workers.Wait(); close(done) }()
			ready.Wait()
			ticker := time.NewTicker(time.Millisecond)
			begin = time.Now()
			close(start)
		monitor:
			for {
				select {
				case <-done:
					break monitor
				case <-ticker.C:
					var pending int
					if err := lanes[0].gw.QueryRow(ctx, "SELECT count(*) FROM pg_locks WHERE NOT granted AND pid=ANY($1::integer[])", pids).Scan(&pending); err != nil {
						ticker.Stop()
						<-done
						t.Fatal(err)
					}
					samples++
					if pending > 0 {
						waiting++
					}
					maxWaiting = max(maxWaiting, pending)
				}
			}
			ticker.Stop()
			contended += len(blocked)
			for _, j := range jobs {
				if j.err != nil {
					t.Fatalf("job %s: %v", j.op.actor.Run, j.err)
				}
				wait = append(wait, j.wait)
				expected := int32(1)
				if j.recovery {
					expected = 0
					recovery = append(recovery, j.service)
					endToEnd = append(endToEnd, j.wait+j.service)
				}
				j.lane.check(t, ctx, j.op, verify.Confirmed, 4, 1, expected)
			}
		}
	}
	if samples == 0 || len(recovery) != 20 || len(wait) != 200 {
		t.Fatal("missing measurements")
	}
	p95 := func(d []time.Duration) time.Duration {
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		return d[(95*len(d)+99)/100-1].Round(time.Microsecond)
	}
	t.Logf("mixed normal=180/180 recovery=20/20 redispatches=0 effects=200 recoveryServiceP95=%v recoveryBurstP95=%v gatewayWaitP95=%v contended=%d/200 lockWaitSamples=%d/%d peakWaitingLocks=%d", p95(recovery), p95(endToEnd), p95(wait), contended, waiting, samples, maxWaiting)
}
