package proposal

import (
	"bytes"
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"writewitness.local/ww/internal/strictjson"
)

// ReviewCard is private to the separately authenticated reviewer. None of
// these functions are part of the MCP tool list or the gateway's Service.
type ReviewCard struct {
	Version          int
	State            string
	Disposition      string
	Enrollment       Enrollment
	Note             Note
	Expires, Session time.Time
	Epoch            int64
}

func Review(ctx context.Context, reviewer *pgx.Conn, handle string) (ReviewCard, error) {
	var card ReviewCard
	var scope, payload []byte
	if !handlePattern.MatchString(handle) {
		return ReviewCard{}, ErrUnavailable
	}
	err := reviewer.QueryRow(ctx, `SELECT version,state,binding,payload,expires_at,session_expires,active_epoch,disposition
        FROM journal.review_cards WHERE handle=$1::text::uuid`, handle).Scan(
		&card.Version, &card.State, &scope, &payload, &card.Expires, &card.Session, &card.Epoch, &card.Disposition)
	if err != nil {
		return ReviewCard{}, ErrUnavailable
	}
	card.Enrollment, err = strictjson.Decode[Enrollment](bytes.NewReader(scope))
	if err != nil {
		return ReviewCard{}, ErrUnavailable
	}
	card.Note, err = strictjson.Decode[Note](bytes.NewReader(payload))
	if err != nil {
		return ReviewCard{}, ErrUnavailable
	}
	return card, nil
}

func Decide(ctx context.Context, reviewer *pgx.Conn, handle string, version int, choice string) (string, error) {
	if !handlePattern.MatchString(handle) || version <= 0 || (choice != "approve" && choice != "reject") {
		return "", ErrInvalid
	}
	var result string
	if err := reviewer.QueryRow(ctx, "SELECT journal.decide($1::text::uuid,$2,$3)", handle, version, choice).Scan(&result); err != nil {
		return "", ErrUnavailable
	}
	return result, nil
}
