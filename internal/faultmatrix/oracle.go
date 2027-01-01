package faultmatrix

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"sort"
	"strings"
)

// The scorer gets fingerprints and truth only after predictions have been saved.
// Normalization removes synthetic row labels but preserves equality and multiplicity.
func normalized(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var v verify.Input
	if json.Unmarshal(raw, &v) != nil {
		panic("invalid fixture")
	}
	var rows []string
	for _, c := range v.Observation.Changes {
		c.NoteID = ""
		b, _ := json.Marshal(c)
		rows = append(rows, string(b))
	}
	sort.Strings(rows)
	v.Observation.Changes = nil
	header, _ := json.Marshal(v)
	return string(header) + "|" + strings.Join(rows, "|")
}

func oracle(m Manifest) []map[string]any {
	var out []map[string]any
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	for _, c := range m.Cells {
		out = append(out, map[string]any{"case": c.CellID, "token": c.Token, "legacy": c.Holdout, "excluded": c.ExcludeReason, "world": c.PhysicalTruth, "family": c.Family, "profile": c.Profile, "expected": c.ExpectedVerdict, "reason": c.ExpectedReason, "early": c.EarlyExpected, "finalHash": hash(string(c.RawInput)), "pairHash": hash(string(c.EarlyRaw) + "\x00" + string(c.RawInput)), "group": hash(normalized(c.EarlyRaw) + "\x00" + normalized(c.RawInput))})
	}
	return out
}
