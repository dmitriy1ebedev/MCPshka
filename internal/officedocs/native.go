package officedocs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type fields = map[string]any

func extension(name string) string { return strings.ToLower(filepath.Ext(name)) }

func isText(ext string) bool {
	switch ext {
	case ".txt", ".md", ".json", ".xml", ".yaml", ".yml", ".ini", ".conf", ".log", ".py", ".sh", ".bas", ".vbs", ".sql", ".tsv":
		return true
	}
	return false
}

// errLegacy: the native reader does not cover this document or operation;
// Run then hands the same spec to the LibreOffice (UNO) worker.
var errLegacy = errors.New("native Go reader does not cover this document or operation")

func legacyRequired() error { return errLegacy }

func runNative(ctx context.Context, spec Spec, out io.Writer) error {
	res := fields{"schema": "mcpshka.doc/v1", "trust": "UNTRUSTED", "state": "failed", "id": spec.ID, "action": spec.Action}
	err := executeNative(ctx, spec, res)
	if err != nil {
		res["error"] = err.Error()
	} else {
		res["state"] = "done"
	}
	if writeErr := json.NewEncoder(out).Encode(res); writeErr != nil {
		return writeErr
	}
	return err
}

func executeNative(ctx context.Context, spec Spec, res fields) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dst := extension(spec.Path)
	if spec.Action == "edit" {
		if spec.Output == "" {
			return errors.New("output path required")
		}
		dst = extension(spec.Output)
	}
	src := extension(spec.Path)
	if spec.Script != "" || spec.Preview {
		return legacyRequired()
	}
	budget := spec.MaxCells
	if budget <= 0 {
		budget = 2000
	}
	budget = min(budget, 20000)
	if isText(src) && isText(dst) {
		return runText(spec, res, budget)
	}
	if src != dst || src != ".docx" && src != ".xlsx" {
		return legacyRequired()
	}
	return runOOXML(ctx, spec, res, budget)
}

func limitRunes(s string, limit int) string {
	for i := range s {
		if limit == 0 {
			return s[:i]
		}
		limit--
	}
	return s
}

func stringValue(v any) string {
	switch v := v.(type) {
	case nil:
		return "None"
	case bool:
		if v {
			return "True"
		}
		return "False"
	default:
		return fmt.Sprint(v)
	}
}

func textValue(op fields, key string) string {
	if v, ok := op[key]; ok {
		return stringValue(v)
	}
	return ""
}

func integer(op fields, key string, fallback int) (int, error) {
	switch v := op[key].(type) {
	case nil:
		return fallback, nil
	case int:
		return v, nil
	case float64:
		if v >= -(1<<30) && v <= 1<<30 {
			return int(v), nil
		}
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 31)
		return int(n), err
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	}
	return 0, fmt.Errorf("%s must be an integer", key)
}

func boundedRead(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxSourceBytes+1))
	if len(b) > MaxSourceBytes {
		return nil, errors.New("document is larger than 64 MiB")
	}
	return b, err
}

func readText(path string) (string, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := boundedRead(f)
	if err != nil {
		return "", err
	}
	var clean strings.Builder
	for len(raw) != 0 {
		r, n := utf8.DecodeRune(raw)
		clean.WriteRune(r)
		raw = raw[n:]
	}
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(clean.String()), nil
}

func sliceIndex(i, length int) int {
	if i < 0 {
		i += length
	}
	return min(max(i, 0), length)
}

// lineOffset returns the byte offset of the zero-based line.
func lineOffset(text string, line int) int {
	offset := 0
	for i := 0; i < line; i++ {
		next := strings.IndexByte(text[offset:], '\n')
		if next < 0 {
			return len(text)
		}
		offset += next + 1
	}
	return offset
}

func replaceText(text string, op fields) (string, int, error) {
	find, ok := op["find"].(string)
	if !ok {
		return text, 0, errors.New("replace needs find")
	}
	replacement := textValue(op, "replace")
	if op["regex"] != true {
		count := strings.Count(text, find)
		if int64(len(text))+int64(count)*int64(len(replacement)-len(find)) > MaxSourceBytes {
			return text, 0, errors.New("document is larger than 64 MiB")
		}
		return strings.ReplaceAll(text, find, replacement), count, nil
	}
	re, err := regexp.Compile("(?m)" + find)
	if err != nil || strings.Contains(replacement, "\\") {
		return text, 0, legacyRequired()
	}
	matches := re.FindAllStringIndex(text, MaxSourceBytes/64+1)
	if len(matches) > MaxSourceBytes/64 {
		return text, 0, errors.New("replacement exceeds the document budget")
	}
	var result strings.Builder
	end := 0
	for _, match := range matches {
		if result.Len()+match[0]-end+len(replacement) > MaxSourceBytes {
			return text, 0, errors.New("document is larger than 64 MiB")
		}
		result.WriteString(text[end:match[0]])
		result.WriteString(replacement)
		end = match[1]
	}
	result.WriteString(text[end:])
	return result.String(), len(matches), nil
}

func runText(spec Spec, res fields, budget int) error {
	text, err := readText(spec.Path)
	if err != nil {
		return err
	}
	res["kind"] = "text"
	done := make([]fields, 0, len(spec.Ops))
	for _, op := range spec.Ops {
		name, _ := op["op"].(string)
		info := fields{"op": name}
		switch name {
		case "set_text":
			text = textValue(op, "text")
		case "append":
			if text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			text += textValue(op, "text") + "\n"
		case "replace":
			var count int
			text, count, err = replaceText(text, op)
			if err != nil {
				return err
			}
			info["replaced"] = count
		case "set_lines":
			lines := strings.Count(text, "\n") + 1
			at, err := integer(op, "at", lines+1)
			if err != nil {
				return err
			}
			count, err := integer(op, "count", 0)
			if err != nil {
				return err
			}
			start := sliceIndex(at-1, lines)
			end := max(start, sliceIndex(at-1+count, lines))
			insert, _ := op["lines"].([]any)
			var result strings.Builder
			if start > 0 {
				prefix := text[:lineOffset(text, start)]
				if start < lines {
					prefix = prefix[:len(prefix)-1]
				}
				result.WriteString(prefix)
			}
			written := start
			for _, v := range insert {
				if written > 0 {
					result.WriteByte('\n')
				}
				result.WriteString(stringValue(v))
				written++
			}
			if end < lines {
				if written > 0 {
					result.WriteByte('\n')
				}
				result.WriteString(text[lineOffset(text, end):])
			}
			text = result.String()
		default:
			return fmt.Errorf("text files take ops set_text, append, replace, set_lines; got '%s'", name)
		}
		if len(text) > MaxSourceBytes {
			return errors.New("document is larger than 64 MiB")
		}
		done = append(done, info)
	}
	if spec.Action == "edit" {
		res["ops"] = done
		if err := saveNative(spec.Output, res, func(w io.Writer) error {
			_, err := io.WriteString(w, text)
			return err
		}); err != nil {
			return err
		}
	}
	content := limitRunes(text, budget*40)
	res["text"] = fields{"lines": strings.Count(text, "\n") + 1, "chars": utf8.RuneCountInString(text), "content": content, "truncated": len(content) != len(text)}
	return nil
}

func saveNative(path string, res fields, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".doc-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	hash, size, err := fileDigest(f.Name())
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	res["output"] = fields{"path": path, "sha256": hash, "size": size}
	return nil
}
