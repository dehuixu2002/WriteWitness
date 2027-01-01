package verify

import (
	"github.com/dehuixu2002/WriteWitness/internal/strictjson"
	"io"
)

const MaxBytes = strictjson.MaxBytes

// Decode uses a bounded, exact-key walk before Go's case-insensitive struct decoder.
// This also rejects duplicate keys, missing booleans, trailing values and nulls.
func Decode(r io.Reader) (Input, error) {
	return strictjson.Decode[Input](r)
}

// DecodeObservation validates the same projection structure on the private pipe.
func DecodeObservation(r io.Reader) (Observation, error) {
	return strictjson.Decode[Observation](r)
}
