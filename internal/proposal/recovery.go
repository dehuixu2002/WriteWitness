package proposal

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/readback"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/jackc/pgx/v5"
)

type readJob struct {
	handle, run      string
	generation       int
	binding, payload []byte
}

// Recover performs one bounded sweep. No executor, target writer, reviewer or
// controller is constructed. The lease permits one observation, never a send.
// The count excludes expired final leases escalated by the database.
func Recover(ctx context.Context, gateway, observer *pgx.Conn, workspace, run string, limit int) (int, error) {
	if gateway == nil || gateway.IsClosed() || gateway.PgConn().TxStatus() != 'I' ||
		!identifier.MatchString(workspace) || !identifier.MatchString(run) || limit < 1 || limit > 8 {
		return 0, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	rows, err := gateway.Query(ctx, `SELECT operation::text,original_run::text,lease,enrolled,note FROM journal.take_reads($1,$2,$3)`, workspace, run, limit)
	if err != nil {
		return 0, ErrStore
	}
	// Drain the implicit transaction before observing the independent target.
	jobs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (readJob, error) {
		var j readJob
		err := row.Scan(&j.handle, &j.run, &j.generation, &j.binding, &j.payload)
		return j, err
	})
	if err != nil {
		return 0, ErrStore
	}
	recorded := 0
	for _, job := range jobs {
		contract, err := job.contract(workspace, run)
		if err != nil {
			return recorded, err
		}
		readCtx, stop := context.WithTimeout(ctx, 2*time.Second)
		evidence := readback.ObserveSaved(readCtx, observer, job.run, job.handle, contract)
		stop()
		_, err = recordEvidence(ctx, gateway, job.handle, job.binding, job.run, job.generation, evidence)
		if errors.Is(err, ErrNoClaim) {
			continue
		} // A newer generation won.
		if err != nil {
			return recorded, err
		}
		recorded++
	}
	return recorded, nil
}

// Rebuild the frozen, reviewer-checked note.v1 contract, including alternate
// profiles. Enrollment expiry limits sends but cannot erase evidence.
func (j readJob) contract(workspace, run string) (verify.Contract, error) {
	e, err := strictjson.Decode[Enrollment](bytes.NewReader(j.binding))
	if err != nil || e.Workspace != workspace || e.Run != run || e.Route != "ticket.add_note" || e.ToolRevision != "note.v1" ||
		e.TargetVersion < 1 || e.TargetVersion > 2147483647 || !handlePattern.MatchString(j.handle) || !handlePattern.MatchString(j.run) {
		return verify.Contract{}, ErrStore
	}
	n, err := strictjson.Decode[Note](bytes.NewReader(j.payload))
	c := verify.LabContract()
	c.Version = int(e.TargetVersion)
	c.Approval.Ticket, c.Approval.Visibility, c.Approval.Body = n.Ticket, n.Visibility, n.Body
	if err != nil || !c.Valid() {
		return verify.Contract{}, ErrStore
	}
	return c, nil
}
