package memory

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"mcpshka/internal/knowledge"
)

var errDistillJSON = errors.New("invalid distillation response")

func parseDistill(reply string) ([]Record, error) {
	if len(reply) > 48<<10 || !utf8.ValidString(reply) {
		return nil, errDistillJSON
	}
	d := json.NewDecoder(strings.NewReader(reply))
	if token, err := d.Token(); err != nil || token != json.Delim('[') {
		return nil, errDistillJSON
	}
	var records []Record
	seen := map[string]bool{}
	for d.More() {
		if len(records) == 5 {
			return nil, errDistillJSON
		}
		r, err := distillRecord(d)
		if err != nil {
			return nil, err
		}
		key := titleKey(r.Kind, r.Project, r.Title)
		if seen[key] {
			return nil, errDistillJSON
		}
		seen[key] = true
		records = append(records, r)
	}
	if token, err := d.Token(); err != nil || token != json.Delim(']') {
		return nil, errDistillJSON
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errDistillJSON
	}
	return records, nil
}

func distillRecord(d *json.Decoder) (Record, error) {
	var r Record
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return r, errDistillJSON
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return r, errDistillJSON
		}
		seen[key] = true
		switch key {
		case "kind":
			if err := d.Decode(&r.Kind); err != nil {
				return r, errDistillJSON
			}
		case "title":
			r.Title, err = distillString(d, maxTitle)
		case "body":
			r.Body, err = distillString(d, 600)
		case "questions":
			if token, err := d.Token(); err != nil || token != json.Delim('[') {
				return r, errDistillJSON
			}
			for d.More() {
				if len(r.Questions) == 10 {
					return r, errDistillJSON
				}
				q, err := distillString(d, 200)
				if err != nil {
					return r, err
				}
				r.Questions = append(r.Questions, q)
			}
			if token, err := d.Token(); err != nil || token != json.Delim(']') || len(r.Questions) == 0 {
				return r, errDistillJSON
			}
		default:
			return r, errDistillJSON
		}
		if err != nil {
			return r, err
		}
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') || len(seen) != 4 {
		return r, errDistillJSON
	}
	switch r.Kind {
	case "decision", "lesson", "problem", "fact":
		return r, nil
	default:
		return r, errDistillJSON
	}
}

func distillString(d *json.Decoder, max int) (string, error) {
	var value string
	if err := d.Decode(&value); err != nil || strings.ContainsRune(value, 0) || utf8.RuneCountInString(value) > max {
		return "", errDistillJSON
	}
	value = strings.TrimSpace(knowledge.MaskSecrets(value))
	if value == "" || utf8.RuneCountInString(value) > max {
		return "", errDistillJSON
	}
	return value, nil
}
