// Package strictjson decodes root-owned records that must be exactly one
// JSON object with exactly count distinct known fields: duplicate keys,
// unknown or missing fields and trailing data are a HOLD, not a guess.
package strictjson

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

// DecodeUnique decodes raw (≤ 8 KiB) into out.
func DecodeUnique(raw []byte, out any, count int) error {
	return decode(raw, out, count, nil)
}

// DecodeFields additionally requires the exact spelling of every field.
func DecodeFields(raw []byte, out any, fields []string) error {
	return decode(raw, out, len(fields), fields)
}

func decode(raw []byte, out any, count int, fields []string) error {
	if len(raw) == 0 || len(raw) > 8192 {
		return errors.New("historical record too large: HOLD")
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return errors.New("invalid historical object: HOLD")
	}
	seen := map[string]bool{}
	for d.More() {
		tok, e = d.Token()
		k, ok := tok.(string)
		if e != nil || !ok || seen[k] || (fields != nil && !slices.Contains(fields, k)) {
			return errors.New("duplicate historical field: HOLD")
		}
		seen[k] = true
		var x json.RawMessage
		if e = d.Decode(&x); e != nil {
			return e
		}
	}
	if _, e = d.Token(); e != nil {
		return e
	}
	var x any
	if d.Decode(&x) != io.EOF || len(seen) != count {
		return errors.New("historical object extra/missing fields: HOLD")
	}
	d = json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	return d.Decode(out)
}
