package lab

import (
	"encoding/csv"
	"os"
	"strconv"
	"testing"
)

func TestPrototypeParity(t *testing.T) {
	f, err := os.Open("../../bench/prototype-parity.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	records, err := csv.NewReader(f).ReadAll()
	if err != nil || len(records) != 10 {
		t.Fatal("expected nine prototype rows", err)
	}
	cases := make(map[string]expectation)
	for _, spec := range walkCases {
		if _, ok := cases[spec.name]; ok {
			t.Fatal("duplicate scenario", spec.name)
		}
		cases[spec.name] = spec
	}
	for _, row := range records[1:] {
		spec, ok := cases[row[0]]
		if !ok {
			t.Fatal("missing or repeated prototype", row[0])
		}
		delete(cases, row[0])
		want := row[2]
		if spec.name == "expired" {
			// The prototype retained APPROVED on timeout. The product
			// projects EXPIRED and still performs no write.
			want = "EXPIRED"
		}
		if spec.state != want || strconv.Itoa(spec.effects) != row[3] || row[5] != spec.state+" / "+spec.reason || row[6] == "" {
			t.Fatalf("prototype drift for %s", spec.name)
		}
	}
}

func TestWalkReportRejectsRepeatedSend(t *testing.T) {
	e := expectation{"race", "accepted", "CONFIRMED", "exact_change", 1, 1}
	r := WalkRow{"race", "example", 33, "accepted", "CONFIRMED", "exact_change", 1, 1}
	if err := e.check(r); err != nil {
		t.Fatal(err)
	}
	r.Calls++
	if e.check(r) == nil {
		t.Fatal("a repeated send must fail even if the target has only one row")
	}
}
