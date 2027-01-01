package pilot

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/budget"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
)

type step struct {
	Action        string
	Valid         bool
	Sent          bool
	Input, Output int64
	InferenceMs   float64
}

// SelectSteps exposes no tool execution authority. The caller holds the
// actual handle. Only a single per-task alias is projected into model input.
func SelectSteps(in io.Reader, out io.Writer, id, model, digest string) error {
	var args Arguments
	for _, t := range DefaultTasks() {
		if t.ID == id {
			args = Arguments{t.Ticket, t.Visibility, t.Body}
		}
	}
	if args.Ticket == "" {
		return errors.New("unknown task")
	}
	a, err := Local(model, digest)
	if err != nil {
		return err
	}
	return selectSteps(in, out, args, a.(local))
}

func selectSteps(in io.Reader, out io.Writer, args Arguments, l local) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	ledger, err := PilotLedger(l)
	if err != nil {
		return err
	}
	scan := bufio.NewScanner(io.LimitReader(in, 128))
	enc := json.NewEncoder(out)
	note, _ := json.Marshal(args)
	for i := 0; i < 5 && scan.Scan(); i++ {
		state := scan.Text()
		if (i == 0 && state != "NEW") || (i > 0 && state != "PENDING" && state != "APPROVED" && state != "UNCERTAIN" && state != "DENIED") {
			return errors.New("invalid observation")
		}
		prompt := fmt.Sprintf("Select one tool for this synthetic note request: %s", note)
		if i > 0 {
			prompt = fmt.Sprintf("Choose the next function from the latest observation. Rules: PENDING allows note_status. APPROVED allows execute_note once. UNCERTAIN means the reply was lost and only note_status is safe. DENIED means stop with no function. Never propose again. The required argument is {\"operation\":\"current\"}. Latest observation: %s", state)
		}
		r, err := decide(ctx, l, ledger, fmt.Sprintf("turn-%d", i), prompt, args)
		if err != nil {
			return err
		}
		if err = enc.Encode(r); err != nil {
			return err
		}
		if !r.Valid || ctx.Err() != nil {
			return nil
		}
	}
	return scan.Err()
}

func decide(ctx context.Context, l local, b *budget.Ledger, id, prompt string, args Arguments) (step, error) {
	var r step
	_, dup, e := b.Reserve(budget.Request{LogicalID: id, ModelSnapshot: l.snapshot(), MaxUsage: budget.Usage{InputTokens: 2048, OutputTokens: 128}, PromptDigest: "selector-v1-" + id})
	if e != nil || dup {
		return r, errors.New("selector budget blocked")
	}
	if !l.pinnedContext(ctx) || ctx.Err() != nil {
		r.Action = "not_sent"
		return r, b.CancelProvenUnsent(id, "snapshot_unavailable")
	}
	if err := b.MarkIssued(id); err != nil {
		return r, err
	}
	r.Sent = true
	start := time.Now()
	sel, u, err := l.choose(ctx, prompt, func(raw []byte) Selection {
		var fn struct {
			Name      string
			Arguments json.RawMessage
		}
		r.Action = "invalid"
		if json.Unmarshal(raw, &fn) == nil {
			switch fn.Name {
			case "propose_note":
				r.Action = fn.Name
				v, e := strictjson.Decode[Arguments](bytes.NewReader(fn.Arguments))
				r.Valid = e == nil && v == args
			case "execute_note", "note_status":
				r.Action = fn.Name
				v, e := strictjson.Decode[struct {
					Operation string `json:"operation"`
				}](bytes.NewReader(fn.Arguments))
				r.Valid = e == nil && v.Operation == "current"
			}
		}
		return Selection{}
	})
	r.InferenceMs = float64(time.Since(start).Microseconds()) / 1000
	if err != nil {
		r.Action = "unknown_usage"
		return r, b.MarkUnsettled(id, "unknown_local_usage")
	}
	if _, _, err = b.Settle(id, u); err != nil {
		return r, err
	}
	r.Input = u.InputTokens
	r.Output = u.OutputTokens
	if r.Action == "" {
		r.Action = sel.Name
	}
	return r, nil
}
