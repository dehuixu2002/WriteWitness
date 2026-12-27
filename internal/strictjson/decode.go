// Package strictjson checks bounded JSON against exact struct keys before decoding.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"
)

const MaxBytes = 64 << 10

var errInput = errors.New("invalid or oversized JSON input")

// Decode rejects missing fields, unknown or repeated keys, nulls and trailing documents.
func Decode[T any](r io.Reader) (T, error) {
	var zero T
	b, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil || len(b) > MaxBytes || !utf8.Valid(b) {
		return zero, errInput
	}
	var input T
	d := json.NewDecoder(bytes.NewReader(b))
	if !shape(d, reflect.TypeOf(input)) {
		return zero, errInput
	}
	if _, err = d.Token(); err != io.EOF {
		return zero, errInput
	}
	if err = json.Unmarshal(b, &input); err != nil {
		return zero, errInput
	}
	return input, nil
}

func shape(d *json.Decoder, t reflect.Type) bool {
	token, err := d.Token()
	if err != nil || token == nil {
		return false
	}
	switch t.Kind() {
	case reflect.Struct:
		if token != json.Delim('{') {
			return false
		}
		fields := make(map[string]reflect.StructField, t.NumField())
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			fields[strings.Split(f.Tag.Get("json"), ",")[0]] = f
		}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return false
			}
			name, ok := k.(string)
			if !ok {
				return false
			}
			f, ok := fields[name]
			if !ok || !shape(d, f.Type) {
				return false
			}
			delete(fields, name)
		}
		for _, f := range fields {
			if !strings.Contains(f.Tag.Get("json"), ",omitempty") {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}')
	case reflect.Slice:
		if token != json.Delim('[') {
			return false
		}
		for d.More() {
			if !shape(d, t.Elem()) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	default:
		_, isDelimiter := token.(json.Delim)
		return !isDelimiter // json.Unmarshal validates concrete scalar types.
	}
}
