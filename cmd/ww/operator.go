package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"writewitness.local/ww/internal/proposal"
	"writewitness.local/ww/internal/strictjson"
)

var errReview = errors.New("review unavailable")
var localHost = regexp.MustCompile(`^/tmp/ww-pg[.][a-zA-Z0-9]{8}$`)
var operationID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)

// The operator authenticates as a distinct PostgreSQL user. Agent requests
// have no access to this code path or to the reviewer's environment.
func operator(args []string, out io.Writer) error {
	inspect := len(args) == 2 && args[0] == "review"
	decide := len(args) == 4 && args[0] == "decide" && (args[3] == "approve" || args[3] == "reject")
	if (!inspect && !decide) || !operationID.MatchString(args[1]) {
		return errReview
	}
	var version int
	if decide {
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
	defer conn.Close(ctx)
	if decide {
		var result string
		err = conn.QueryRow(ctx, "SELECT journal.decide($1::text::uuid,$2,$3)", args[1], version, args[3]).Scan(&result)
		if err != nil {
			return errReview
		}
		if result != "APPROVED" && result != "DENIED" {
			return errors.New(result)
		}
		return json.NewEncoder(out).Encode(map[string]string{"state": result, "operation": args[1]})
	}
	var state string
	var scope, payload []byte
	var expires, session time.Time
	var epoch int64
	err = conn.QueryRow(ctx, `SELECT version,state,binding,payload,expires_at,session_expires,active_epoch
        FROM journal.review_cards WHERE handle=$1::text::uuid`, args[1]).Scan(&version, &state, &scope, &payload, &expires, &session, &epoch)
	if err != nil {
		return errReview
	}
	enrollment, err := strictjson.Decode[proposal.Enrollment](bytes.NewReader(scope))
	if err != nil {
		return errReview
	}
	note, err := strictjson.Decode[proposal.Note](bytes.NewReader(payload))
	if err != nil {
		return errReview
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{
		"operation": args[1], "version": version, "state": state, "sessionExpires": session.UTC(),
		"taskExpires": expires.UTC(), "activePolicy": epoch, "enrollment": enrollment,
		"ticket": note.Ticket, "visibility": note.Visibility, "bodyQuoted": strconv.QuoteToASCII(note.Body),
		"bodyBytes": len(note.Body),
	})
}
