package readback

import (
	"bytes"
	"testing"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

func TestAuditBody(t *testing.T) {
	var prior []byte
	for i, body := range []*string{nil, strPtr(""), strPtr("Reviewed")} {
		m := mergePages(t.Context(), testMeta(true, 1), verify.LabContract(), DefaultBudget(),
			pageSeq([]Page{{Rows: []ProjectedChange{testSelfNote(1, "internal", body)}, End: true}}))
		v, err := verify.Decode(bytes.NewReader(m.JSON))
		if err != nil {
			t.Fatal(err)
		}
		res, err := verify.Evaluate(v)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("case=%d live=%v decoded=%v previousJSONequal=%v", i, m.Result, res, bytes.Equal(m.JSON, prior))
		if m.Result != res {
			t.Errorf("case=%d verdict changed after JSON round trip: live=%+v decoded=%+v", i, m.Result, res)
		}
		prior = m.JSON
	}
}
