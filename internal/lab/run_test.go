package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// Allow the test binary to run the same real child processes as the CLI.
func TestMain(m *testing.M) {
	if os.Getenv("WW_CHILD") == "1" && len(os.Args) == 3 {
		if err := Child(context.Background(), os.Args[1], os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestRealStdio(t *testing.T) {
	if testing.Short() {
		t.Skip("requires process spawning")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	t.Setenv("SYNTHETIC_SECRET", "ww_secret_sentinel")
	report, err := Demo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		verdict, reply, visibility string
		rows, requests             int
	}
	expected := map[string]want{
		"internal":        {"CONFIRMED", "accepted", "internal", 1, 1},
		"public":          {"CONFLICT", "accepted", "public", 1, 1},
		"masked-internal": {"UNKNOWN", "accepted", "internal", 1, 1},
		"masked-public":   {"UNKNOWN", "accepted", "public", 1, 1},
		"lost-reply":      {"CONFIRMED", "connection_lost", "internal", 1, 1},
		"exit-before":     {"UNKNOWN", "connection_lost", "none", 0, 1},
		"exit-after":      {"UNKNOWN", "connection_lost", "internal", 1, 1},
		"refused":         {"NO_EFFECT", "tool_error", "none", 0, 1},
		"race":            {"CONFIRMED", "accepted", "internal", 1, 32},
	}
	if report.SDK == "" {
		t.Fatal("missing dependency revision")
	}
	for _, r := range report.Runs {
		w, ok := expected[r.Scenario]
		got := want{r.Decision.Result.Verdict, r.Decision.Reply, r.Truth, r.Effects, r.Requests}
		if !ok || w != got || r.Calls != 1 || r.Protocol != revision || r.Decision.Protocol != revision || r.InnerRPC == "" || r.Decision.Request == "" {
			t.Fatalf("unexpected transcript %+v", r)
		}
		delete(expected, r.Scenario)
	}
	if len(expected) != 0 {
		t.Fatal("missing scenarios", expected)
	}
	raw, _ := json.Marshal(report)
	for _, bad := range []string{"ww_secret_sentinel", "Reviewed"} {
		if strings.Contains(string(raw), bad) {
			t.Fatal("report contains private content")
		}
	}
}
