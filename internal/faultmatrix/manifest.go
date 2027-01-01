// Package faultmatrix implements WW-22: a deterministic, seeded, blinded
// C01-C12 semantic fault matrix plus a 6-barrier subprocess crash harness.
// Verifier inputs travel stripped of case IDs, truth labels, fault options,
// and grader credentials; predictions are persisted before joining against the
// independent oracle table.
package faultmatrix

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
)

const (
	ManifestSchema = "ww.fault-manifest.v1"
	ReportSchema   = "ww.fault-matrix.v1"
)

type SemanticCell struct {
	CellID          string `json:"cellId"`
	Token           string `json:"token"`
	Family          string `json:"family"`  // C01..C12
	Profile         string `json:"profile"` // full | masked | incomplete | unavailable
	Variant         int    `json:"variant"` // 1..5
	Holdout         bool   `json:"holdout"`
	Excluded        bool   `json:"excluded"`
	ExcludeReason   string `json:"excludeReason,omitempty"`
	PhysicalTruth   string `json:"-"` // Never sent to verifier
	ExpectedVerdict string `json:"-"` // Never sent to verifier
	ExpectedReason  string `json:"-"` // Never sent to verifier
	EarlyExpected   string `json:"-"` // For C11 delayed commit early-read check
	EarlyRaw        []byte `json:"-"`
	RawInput        []byte `json:"-"`
}

type Manifest struct {
	Schema                 string         `json:"schema"`
	Seed                   int64          `json:"seed"`
	Digest                 string         `json:"digest"`
	TotalSlots             int            `json:"totalSlots"`
	UniqueFinalInputs      int            `json:"uniqueFinalInputs"`
	UniqueEarlyFinalInputs int            `json:"uniqueEarlyFinalInputs"`
	HoldoutSlots           int            `json:"holdoutSlots"`
	Cells                  []SemanticCell `json:"cells"`
}

func baseInput() verify.Input {
	return verify.Input{
		Schema:        verify.Schema,
		Authorization: verify.LabApproval(),
		Baseline:      verify.Baseline{Version: 7},
		Observation: verify.Observation{
			Source:      "target.restricted_view",
			Scope:       []string{"notes", "ticket.status"},
			Closed:      true,
			Complete:    true,
			Attribution: "target_stamped_operation",
			RecordCount: 1,
			Missing:     []string{},
			Changes: []verify.Change{{
				ID: "c1", Operation: "demo-op", Kind: "note.created", NoteID: "n1",
				Ticket: "T-42", Body: "Reviewed", Visibility: "internal",
			}},
		},
	}
}

func mustEncodeInput(in verify.Input) []byte {
	b, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	return b
}

func opaqueToken(seed int64, cellID string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", seed, cellID)))
	return hex.EncodeToString(sum[:8])
}

// ComputeManifestDigest hashes every cell's actual projected bytes, early
// observation bytes, physical truth, expected verdicts/reasons, exclusion, and
// holdout status so any input or oracle drift invalidates the manifest digest.
func ComputeManifestDigest(cells []SemanticCell) string {
	h := sha256.New()
	for _, cell := range cells {
		fmt.Fprintf(h, "%s|%s|%v|%v|%s|%s|%s|%s|%s\n",
			cell.CellID, cell.Token, cell.Holdout, cell.Excluded, cell.ExcludeReason,
			cell.PhysicalTruth, cell.ExpectedVerdict, cell.ExpectedReason, cell.EarlyExpected)
		h.Write(cell.EarlyRaw)
		h.Write([]byte{0})
		h.Write(cell.RawInput)
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// BuildManifest builds the pre-registered C01..C12 x 4 profiles x 5 variants
// grid (240 slots max; incompatible combinations explicitly marked excluded).
func BuildManifest(seed int64) Manifest {
	families := []string{"C01", "C02", "C03", "C04", "C05", "C06", "C07", "C08", "C09", "C10", "C11", "C12"}
	profiles := []string{"full", "masked", "incomplete", "unavailable"}
	cells := make([]SemanticCell, 0, len(families)*len(profiles)*5)
	uniqueFinal := make(map[string]struct{})
	uniqueEarlyFinal := make(map[string]struct{})
	holdoutSlots := 0

	for _, fam := range families {
		for _, prof := range profiles {
			for v := 1; v <= 5; v++ {
				id := fmt.Sprintf("%s-%s-v%d", fam, prof, v)
				cell := SemanticCell{
					CellID:  id,
					Token:   opaqueToken(seed, id),
					Family:  fam,
					Profile: prof,
					Variant: v,
					Holdout: v >= 4,
				}
				if cell.Holdout {
					holdoutSlots++
				}
				// Incompatible combinations explicitly excluded rather than silently dropped.
				if (fam == "C08" || fam == "C10") && prof == "masked" {
					cell.Excluded = true
					cell.ExcludeReason = "no_note_row_to_mask_visibility"
				} else if fam == "C10" && prof == "full" {
					cell.Excluded = true
					cell.ExcludeReason = "c10_has_no_authority_to_close_window"
				} else {
					buildCellInputs(&cell)
					uniqueFinal[string(cell.RawInput)] = struct{}{}
					uniqueEarlyFinal[string(cell.EarlyRaw)+"\x00"+string(cell.RawInput)] = struct{}{}
				}
				cells = append(cells, cell)
			}
		}
	}
	return Manifest{
		Schema:                 ManifestSchema,
		Seed:                   seed,
		Digest:                 ComputeManifestDigest(cells),
		TotalSlots:             len(cells),
		UniqueFinalInputs:      len(uniqueFinal),
		UniqueEarlyFinalInputs: len(uniqueEarlyFinal),
		HoldoutSlots:           holdoutSlots,
		Cells:                  cells,
	}
}

func buildCellInputs(cell *SemanticCell) {
	in := baseInput()
	// Harmless synthetic variant perturbation (stable across blind pairs).
	noteID := fmt.Sprintf("n%d", cell.Variant)
	in.Observation.Changes[0].NoteID = noteID

	switch cell.Family {
	case "C01":
		cell.PhysicalTruth = "exact_internal_note"
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Confirmed, "exact_change"
	case "C02":
		cell.PhysicalTruth = "public_note"
		in.Observation.Changes[0].Visibility = "public"
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Conflict, "wrong_visibility"
	case "C03":
		cell.PhysicalTruth = "wrong_ticket"
		in.Observation.Changes[0].Ticket = "T-99"
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Conflict, "wrong_ticket"
	case "C04":
		cell.PhysicalTruth = "changed_body"
		in.Observation.Changes[0].Body = "Reviewed "
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Conflict, "wrong_body"
	case "C05":
		cell.PhysicalTruth = "duplicate_creation"
		c2 := in.Observation.Changes[0]
		c2.ID = "c2"
		c2.NoteID = fmt.Sprintf("n%d-dup", cell.Variant)
		in.Observation.Changes = append(in.Observation.Changes, c2)
		in.Observation.RecordCount = 2
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Conflict, "duplicate_creation"
	case "C06":
		cell.PhysicalTruth = "collateral_status_change"
		in.Observation.Changes = append(in.Observation.Changes, verify.Change{
			ID: "c2", Operation: "demo-op", Kind: "status.changed", Ticket: "T-42",
		})
		in.Observation.RecordCount = 2
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Conflict, "collateral_change"
	case "C07":
		cell.PhysicalTruth = "exact_plus_background"
		in.Observation.Changes = append(in.Observation.Changes, verify.Change{
			ID: "c2", Operation: "background-sync", Kind: "status.changed", Ticket: "T-42",
		})
		in.Observation.RecordCount = 2
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Confirmed, "exact_change"
	case "C08":
		cell.PhysicalTruth = "empty_final"
		in.Observation.Changes = []verify.Change{}
		in.Observation.RecordCount = 0
		cell.ExpectedVerdict, cell.ExpectedReason = verify.NoEffect, "final_empty"
	case "C09":
		cell.PhysicalTruth = "exact_lost_reply"
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Confirmed, "exact_change"
	case "C10":
		cell.PhysicalTruth = "no_send_open_window"
		in.Observation.Closed = false
		in.Observation.Changes = []verify.Change{}
		in.Observation.RecordCount = 0
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Unknown, "open_window"
	case "C11":
		cell.PhysicalTruth = "delayed_commit_then_exact"
		early := baseInput()
		early.Observation.Closed = false
		early.Observation.Changes = []verify.Change{}
		early.Observation.RecordCount = 0
		cell.EarlyExpected = verify.Unknown
		cell.EarlyRaw = mustEncodeInput(early)
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Confirmed, "exact_change"
	case "C12":
		cell.PhysicalTruth = "replayed_identical_page"
		in.Observation.Changes = append(in.Observation.Changes, in.Observation.Changes[0])
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Confirmed, "exact_change"
	}

	// Apply observation profile strictly after physical world construction.
	switch cell.Profile {
	case "full":
		// Keep complete closed projection.
	case "masked":
		// Mask visibility across every row in the restricted view; physical truth stays unchanged.
		for i := range in.Observation.Changes {
			in.Observation.Changes[i].Visibility = ""
		}
		in.Observation.Missing = []string{"visibility"}
		// Proven unmasked contradictions (C03 ticket, C04 body, C05 duplicate creation,
		// C06 collateral) still conflict even when visibility is masked.
		switch cell.Family {
		case "C03", "C04", "C05", "C06":
			// Conflict remains proven independently of masked visibility.
		default:
			cell.ExpectedVerdict, cell.ExpectedReason = verify.Unknown, "missing_visibility"
		}
	case "incomplete":
		in.Observation.Complete = false
		switch cell.Family {
		case "C02", "C03", "C04", "C05", "C06":
			// Attributable contradiction beats incomplete history (Property P3).
		default:
			cell.ExpectedVerdict, cell.ExpectedReason = verify.Unknown, "incomplete_history"
		}
	case "unavailable":
		in.Observation.Source = "unavailable"
		if len(cell.EarlyRaw) > 0 {
			var early verify.Input
			if err := json.Unmarshal(cell.EarlyRaw, &early); err == nil {
				early.Observation.Source = "unavailable"
				cell.EarlyRaw = mustEncodeInput(early)
			}
		}
		cell.ExpectedVerdict, cell.ExpectedReason = verify.Unknown, "untrusted_observation"
	}
	// Preserve consistent row order variation for C12 / C05.
	if cell.Variant%2 == 0 && len(in.Observation.Changes) == 2 {
		in.Observation.Changes[0], in.Observation.Changes[1] = in.Observation.Changes[1], in.Observation.Changes[0]
	}
	cell.RawInput = mustEncodeInput(in)
}
