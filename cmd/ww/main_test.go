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
