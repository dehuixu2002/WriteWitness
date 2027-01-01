package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/proposal"
	"github.com/jackc/pgx/v5"
)

var errReview = errors.New("review unavailable")
var localHost = regexp.MustCompile(`^/tmp/ww-pg[.][a-zA-Z0-9]{8}$`)
var operationID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)

// The operator authenticates as a distinct PostgreSQL user. Agent requests
// have no access to this code path or to the reviewer's environment.
func operator(args []string, out io.Writer) error {
	inspect := len(args) == 2 && args[0] == "review"
	decide := len(args) == 4 && args[0] == "decide" && (args[3] == "approve" || args[3] == "reject")
	ack := len(args) == 3 && args[0] == "acknowledge"
	if (!inspect && !decide && !ack) || !operationID.MatchString(args[1]) {
		return errReview
	}
	var version int
	if decide || ack {
		n, err := strconv.ParseInt(args[2], 10, 32)
		if err != nil || n <= 0 {
			return errReview
		}
		version = int(n)
	}
	if !localHost.MatchString(os.Getenv("PGHOST")) || os.Getenv("PGUSER") == "" || os.Getenv("PGPASSWORD") == "" {
		return errReview
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig("host=/tmp dbname=ww_journal port=5432 sslmode=disable")
	if err != nil {
		return errReview
	}
	cfg.Host = os.Getenv("PGHOST")
	cfg.User = os.Getenv("PGUSER")
	cfg.Password = os.Getenv("PGPASSWORD")
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return errReview
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = conn.Close(cleanup)
	}()
	if ack {
		var disposition string
		if err := conn.QueryRow(ctx, "SELECT journal.acknowledge($1::text::uuid,$2)", args[1], version).Scan(&disposition); err != nil {
			return errReview
		}
		if disposition != "ACKNOWLEDGED" {
			return errors.New(disposition)
		}
		return json.NewEncoder(out).Encode(map[string]string{"state": "UNKNOWN", "operation": args[1], "disposition": "acknowledged"})
	}
	if decide {
		result, err := proposal.Decide(ctx, conn, args[1], version, args[3])
		if err != nil {
			return errReview
		}
		if result != "APPROVED" && result != "DENIED" {
			return errors.New(result)
		}
		return json.NewEncoder(out).Encode(map[string]string{"state": result, "operation": args[1]})
	}
	card, err := proposal.Review(ctx, conn, args[1])
	if err != nil {
		return errReview
	}
	note := card.Note
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{
		"operation": args[1], "version": card.Version, "state": card.State, "sessionExpires": card.Session.UTC(),
		"taskExpires": card.Expires.UTC(), "activePolicy": card.Epoch, "enrollment": card.Enrollment,
		"ticket": note.Ticket, "visibility": note.Visibility, "bodyQuoted": strconv.QuoteToASCII(note.Body),
		"bodyBytes": len(note.Body), "disposition": card.Disposition,
	})
}
