package proposal

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func task() Enrollment {
	return Enrollment{Workspace: "w", Subject: "a", Role: "assistant", Run: "r1", Task: "t1", Slot: "s1",
		Route: "ticket.add_note", ToolRevision: "note.v1", Verifier: "v1", TargetVersion: 7, PolicyEpoch: 7, ExpiresAt: 1000}
}

const original = `{"ticket":"T-42","visibility":"internal","body":"Reviewed"}`

func service(t *testing.T, store Store, e Enrollment) *Service {
	t.Helper()
	s, err := Enroll(e, store)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Unix(999, 0) }
	return s
}

func TestStrictProposal(t *testing.T) {
	store := NewMemory()
	s := service(t, store, task())
	for name, raw := range map[string]string{
		"missing":           `{}`,
		"null":              strings.Replace(original, `"Reviewed"`, "null", 1),
		"wrong-case":        strings.Replace(original, "ticket", "Ticket", 1),
		"wrong-ticket":      strings.Replace(original, "T-42", "T-99", 1),
		"public":            strings.Replace(original, "internal", "public", 1),
		"empty":             strings.Replace(original, "Reviewed", "  ", 1),
		"unknown":           strings.Replace(original, "{", `{"subject":"alice",`, 1),
		"duplicate":         strings.Replace(original, "{", `{"ticket":"T-42",`, 1),
		"duplicate-escaped": strings.Replace(original, "{", `{"\u0074icket":"T-42",`, 1),
		"overlong":          strings.Replace(original, "Reviewed", strings.Repeat("树", 171), 1),
		"invalid-utf8":      strings.Replace(original, "Reviewed", string([]byte{0xff}), 1),
		"invalid-control":   strings.Replace(original, "Reviewed", `\u0000`, 1),
		"trailing":          original + original,
	} {
		t.Run(name, func(t *testing.T) {
			v, err := s.Call(t.Context(), "propose_note", []byte(raw))
			if err != ErrInvalid || v != (Status{}) {
				t.Fatalf("accepted invalid proposal %v %v", v, err)
			}
		})
	}
	if len(store.(*memory).slots) != 0 {
		t.Fatal("invalid input occupied a slot")
	}
	equalLimit := strings.Replace(original, "Reviewed", strings.Repeat("x", 512), 1)
	v, err := s.Call(t.Context(), "propose_note", []byte(equalLimit))
	if err != nil || v.Operation == "" || v.State != "PENDING" || v.Claimed {
		t.Fatal("512-byte boundary")
	}
}

func TestIdenticalSubmissions(t *testing.T) {
	store := NewMemory()
	s := service(t, store, task())
	type result struct {
		s   Status
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 32)
	for range 32 {
		go func() {
			<-start
			v, err := s.Call(t.Context(), "propose_note", []byte(original))
			results <- result{v, err}
		}()
	}
	close(start)
	var first Status
	for i := 0; i < 32; i++ {
		got := <-results
		if i == 0 {
			first = got.s
		}
		if got.err != nil || got.s != first || got.s.Operation == "" {
			t.Fatal("unstable handle", got.err)
		}
	}
	if len(store.(*memory).slots) != 1 {
		t.Fatal("duplicate proposal")
	}
	for _, replacement := range []string{"Reviewed ", "reviewed", " Reviewed", "Reviewed\\n"} {
		raw := strings.Replace(original, "Reviewed", replacement, 1)
		if v, err := s.Call(t.Context(), "propose_note", []byte(raw)); err != ErrMismatch || v.Operation != "" {
			t.Fatalf("changed content %q", replacement)
		}
	}
	reordered := []byte(`{ "body":"Reviewed", "ticket":"T-42", "visibility":"internal" }`)
	if got, err := s.Call(t.Context(), "propose_note", reordered); got != first || err != nil {
		t.Fatal("JSON key order changed binding")
	}
}

func TestForeignAndExpired(t *testing.T) {
	store := NewMemory()
	s := service(t, store, task())
	issued, err := s.Call(t.Context(), "propose_note", []byte(original))
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := json.Marshal(Reference{issued.Operation})
	for name, change := range map[string]func(*Enrollment){
		"subject":    func(e *Enrollment) { e.Subject = "bob" },
		"role":       func(e *Enrollment) { e.Role = "other" },
		"policy":     func(e *Enrollment) { e.PolicyEpoch++ },
		"target":     func(e *Enrollment) { e.TargetVersion++ },
		"tool":       func(e *Enrollment) { e.ToolRevision = "v2" },
		"route":      func(e *Enrollment) { e.Route = "new" },
		"verifier":   func(e *Enrollment) { e.Verifier = "v2" },
		"expiration": func(e *Enrollment) { e.ExpiresAt++ },
	} {
		t.Run(name, func(t *testing.T) {
			e := task()
			change(&e)
			other := service(t, store, e)
			if name == "role" || name == "route" || name == "policy" {
				for _, tool := range []string{"propose_note", "note_status", "execute_note"} {
					raw := ref
					if tool == "propose_note" {
						raw = []byte(original)
					}
					if v, err := other.Call(t.Context(), tool, raw); err != ErrDenied || v != (Status{}) {
						t.Fatal("policy check did not fail closed")
					}
				}
				return
			}
			if _, err := other.Call(t.Context(), "propose_note", []byte(original)); err != ErrMismatch {
				t.Fatal("slot reused")
			}
			for _, tool := range []string{"note_status", "execute_note"} {
				if v, err := other.Call(t.Context(), tool, ref); err != ErrUnavailable || v != (Status{}) {
					t.Fatal("scope leak")
				}
			}
		})
	}
	for _, otherKey := range []string{"workspace", "run", "task", "slot"} {
		e := task()
		switch otherKey {
		case "workspace":
			e.Workspace = "new"
		case "run":
			e.Run = "new"
		case "task":
			e.Task = "new"
		case "slot":
			e.Slot = "new"
		}
		other := service(t, store, e)
		if _, err := other.Call(t.Context(), "note_status", ref); err != ErrUnavailable {
			t.Fatal(otherKey, "leaked status")
		}
		if newStatus, err := other.Call(t.Context(), "propose_note", []byte(original)); err != nil || newStatus == issued {
			t.Fatal("scope collision", otherKey)
		}
	}
	for _, tool := range []string{"note_status", "execute_note"} {
		if v, err := s.Call(t.Context(), tool, ref); err != nil || v != issued || v.Claimed {
			t.Fatal("a pending call changed state")
		}
	}
	s.now = func() time.Time { return time.Unix(1000, 0) }
	for _, tool := range []string{"note_status", "execute_note", "propose_note"} {
		data := ref
		if tool == "propose_note" {
			data = []byte(original)
		}
		if _, err := s.Call(t.Context(), tool, data); err != ErrExpired {
			t.Fatal("expired scope accepted")
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := service(t, store, task()).Call(canceled, "note_status", ref); err != ErrStore {
		t.Fatal("backend details escaped")
	}
}
