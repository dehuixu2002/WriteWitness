package strictjson

import (
	"bytes"
	"testing"
)

type sample struct {
	Ticket     string `json:"ticket"`
	Visibility string `json:"visibility"`
	Body       string `json:"body"`
}

func BenchmarkNote(b *testing.B) {
	data := []byte(`{"ticket":"T-42","visibility":"internal","body":"Reviewed"}`)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode[sample](bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}
