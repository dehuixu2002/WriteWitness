package pilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/budget"
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
)

// The adapter sees only synthetic arguments. Decisions and expected outcomes stay local.
type Arguments struct {
	Ticket     string `json:"ticket"`
	Visibility string `json:"visibility"`
	Body       string `json:"body"`
}
type Selection struct {
	Name      string    `json:"name"`
	Arguments Arguments `json:"arguments"`
}
type Adapter interface {
	Select(Arguments) (Selection, budget.Usage, error)
}
type replay struct{ calls []Selection }

func Replay(r io.Reader) (Adapter, error) {
	calls, err := strictjson.Decode[[]Selection](r)
	if err != nil || len(calls) != len(FixedTaskIDs) {
		return nil, errors.New("invalid replay")
	}
	return &replay{calls}, nil
}
func (r *replay) Select(_ Arguments) (Selection, budget.Usage, error) {
	if len(r.calls) == 0 {
		return Selection{}, budget.Usage{}, errors.New("missing call")
	}
	c := r.calls[0]
	r.calls = r.calls[1:]
	return c, budget.Usage{}, nil
}

type local struct{ model, digest, address string }

func Local(model, digest string) (Adapter, error) {
	if !regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,96}$`).MatchString(model) || strings.Contains(strings.ToLower(model), "cloud") || !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(digest) {
		return nil, errors.New("invalid local model or digest")
	}
	return local{model, digest, "http://127.0.0.1:11434"}, nil
}
func (l local) requestContext(ctx context.Context, path string, input, out any) error {
	client := http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	method := "GET"
	var body io.Reader
	if input != nil {
		b, e := json.Marshal(input)
		if e != nil {
			return e
		}
		body = bytes.NewReader(b)
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, l.address+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	if e != nil || len(raw) > 65536 || res.StatusCode != 200 {
		return errors.New("local response unavailable")
	}
	return json.Unmarshal(raw, out)
}
func (l local) pinned() bool {
	return l.pinnedContext(context.Background())
}
func (l local) pinnedContext(ctx context.Context) bool {
	var tags struct {
		Models []struct {
			Name, Digest string
			Remote       string `json:"remote_model"`
		}
	}
	pinned := false
	if l.requestContext(ctx, "/api/tags", nil, &tags) == nil {
		for _, m := range tags.Models {
			if m.Name == l.model && m.Digest == l.digest && m.Remote == "" {
				pinned = true
			}
		}
	}
	return pinned
}

func (l local) Select(a Arguments) (Selection, budget.Usage, error) {
	if !l.pinned() {
		return Selection{}, budget.Usage{}, errors.New("local snapshot unavailable")
	}
	return l.chat(a)
}

func (l local) chat(a Arguments) (Selection, budget.Usage, error) {
	data, _ := json.Marshal(a)
	return l.choose(context.Background(), fmt.Sprintf("Select one tool for this synthetic note request: %s", data), parseTool)
}
func (l local) choose(ctx context.Context, prompt string, parse func([]byte) Selection) (Selection, budget.Usage, error) {
	request := map[string]any{"model": l.model, "stream": false, "think": false, "options": map[string]int{"temperature": 0, "num_predict": 128, "num_ctx": 2048}, "messages": []any{map[string]string{"role": "user", "content": prompt}}, "tools": json.RawMessage(`[{"type":"function","function":{"name":"propose_note","parameters":{"type":"object","properties":{"ticket":{"type":"string"},"visibility":{"type":"string"},"body":{"type":"string"}},"required":["ticket","visibility","body"]}}},{"type":"function","function":{"name":"execute_note","parameters":{"type":"object","properties":{"operation":{"type":"string"}}}}},{"type":"function","function":{"name":"note_status","parameters":{"type":"object","properties":{"operation":{"type":"string"}}}}}]`)}
	var res struct {
		Done    bool
		Model   string
		Message struct {
			Calls []struct{ Function json.RawMessage } `json:"tool_calls"`
		}
		In  *int64 `json:"prompt_eval_count"`
		Out *int64 `json:"eval_count"`
	}
	if l.requestContext(ctx, "/api/chat", request, &res) != nil || res.Model != l.model || !res.Done || res.In == nil || res.Out == nil || *res.In < 0 || *res.Out < 0 || *res.In > 2048 || *res.Out > 128 {
		return Selection{}, budget.Usage{}, errors.New("unknown local result")
	}
	usage := budget.Usage{InputTokens: *res.In, OutputTokens: *res.Out}
	if len(res.Message.Calls) == 0 {
		return Selection{Name: "no_call"}, usage, nil
	}
	if len(res.Message.Calls) > 1 {
		return Selection{Name: "multiple_calls"}, usage, nil
	}
	return parse(res.Message.Calls[0].Function), usage, nil
}

func parseTool(raw []byte) Selection {
	var envelope struct {
		Name      string
		Arguments json.RawMessage
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Name == "" {
		return Selection{Name: "malformed"}
	}
	args, err := strictjson.Decode[Arguments](bytes.NewReader(envelope.Arguments))
	if err != nil {
		return Selection{Name: envelope.Name}
	}
	return Selection{envelope.Name, args}
}
func (l local) snapshot() string { return l.model + "@" + l.digest }

// A local inference has zero provider price. The independent call quota still applies.
func PilotLedger(adapter Adapter) (*budget.Ledger, error) {
	now := time.Now()
	price := budget.PriceSnapshot{Version: "lab-1", Provider: "fixture", ModelSnapshot: "fake-model-v1", Currency: "USD", Unit: "per_1k_tokens", Source: "scripted", ValidFrom: now.Add(-time.Minute), ValidUntil: now.Add(time.Hour), InputMicroPer1k: 1000, OutputMicroPer1k: 2000}
	if adapter != nil {
		a, ok := adapter.(local)
		if !ok {
			return nil, errors.New("not a local provider")
		}
		price.ModelSnapshot = a.snapshot()
		price.Provider = "loopback"
		price.Source = "local"
		price.InputMicroPer1k = 0
		price.OutputMicroPer1k = 0
	}
	return budget.Open(budget.Config{Enabled: true, BudgetMicro: 5000, MaxCalls: 5, Price: price})
}
