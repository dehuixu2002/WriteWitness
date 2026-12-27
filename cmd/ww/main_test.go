package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestInvalidInputDoesNotEcho(t *testing.T) {
	var out bytes.Buffer
	err := run([]string{"check"}, strings.NewReader(`{"untrusted":"sentinel"}`), &out)
	if err == nil || strings.Contains(err.Error(), "sentinel") || out.Len() != 0 {
		t.Fatal("malformed input was not safely rejected")
	}
}

func TestUsageAndDisposableGuard(t *testing.T) {
	var out bytes.Buffer
	err := run(nil, nil, &out)
	if err == nil || !strings.Contains(err.Error(), "ww review HANDLE") || !strings.Contains(err.Error(), "ww decide HANDLE VERSION approve|reject") {
		t.Fatal("missing reviewer commands")
	}
	t.Setenv("WW_DISPOSABLE", "")
	if err := run([]string{"walkthrough"}, nil, &out); err == nil || out.Len() != 0 {
		t.Fatal("walkthrough accepted without a launcher")
	}
}

func TestReplayRejectsPrivateOrIncompleteInput(t *testing.T) {
	for _, raw := range []string{
		`{"schema":"ww.journal.v1","private":"secret-sentinel"}`, `{"events":[]}`,
		`{"schema":"ww.journal.v1","schema":"ww.journal.v1"}`,
		strings.Repeat("x", 65537),
	} {
		var out bytes.Buffer
		err := run([]string{"replay"}, strings.NewReader(raw), &out)
		if err == nil || strings.Contains(err.Error(), "secret-sentinel") || out.Len() != 0 {
			t.Fatal("invalid replay produced output")
		}
	}
}
