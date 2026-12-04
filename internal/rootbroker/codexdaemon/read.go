package codexdaemon

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Match the Unicode whitespace recognized by the previous redaction patterns.
const secretSpace = `\s\p{Z}\x0b\x1c-\x1f\x85`

var redactions = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----`), "[REDACTED PRIVATE KEY]"},
	{regexp.MustCompile(`(?i)(bearer[` + secretSpace + `]+)[A-Za-z0-9._~+/=-]+`), "${1}[REDACTED]"},
	{regexp.MustCompile(`\b(?:sk-|sk-proj-|ghp_|github_pat_|xox[baprs]-)[A-Za-z0-9_-]{12,}`), "[REDACTED]"},
	{regexp.MustCompile(`(?i)((?:access_token|refresh_token|api_key|password|secret|authorization)["` + secretSpace + `]*[:=]["` + secretSpace + `]*)[^` + secretSpace + `,"'}]+`), "${1}[REDACTED]"},
	{regexp.MustCompile(`(?i)((?:--(?:password|token|api-key|secret|user)|-u)[` + secretSpace + `]+)(?:"[^"\n]*"|'[^'\n]*'|[^` + secretSpace + `]+)`), "${1}[REDACTED]"},
	{regexp.MustCompile(`(?i)(\btoken[` + secretSpace + `]*=[` + secretSpace + `]*)(?:"[^"\n]*"|'[^'\n]*'|[^` + secretSpace + `,;]+)`), "${1}[REDACTED]"},
}

func redact(value any) string {
	if value == nil {
		return ""
	}
	text := fmt.Sprint(value)
	if v, ok := value.(bool); ok {
		text = "False"
		if v {
			text = "True"
		}
	}
	for _, r := range redactions {
		text = r.pattern.ReplaceAllString(text, r.replacement)
	}
	return text
}

func runePrefix(text string, limit int) string {
	for i := range text {
		if limit == 0 {
			return text[:i]
		}
		limit--
	}
	return text
}

func summary(thread object) object {
	name := thread["name"]
	if !truth(name) {
		name = thread["preview"]
	}
	status, present := thread["status"]
	if !present {
		status = object{}
	}
	return object{"session_id": thread["id"], "name": runePrefix(redact(name), 200),
		"cwd": thread["cwd"], "updated_at": thread["updatedAt"], "status": status,
		"history_mode": thread["historyMode"], "origin": runePrefix(redact(thread["source"]), 40),
		"source": "local_codex", "trust": "UNTRUSTED"}
}

func sessionRead(call caller, args object) (object, error) {
	id := field(args, "session_id")
	limit, limitOK := number(args, "limit", 3, 1, 10)
	remaining, budgetOK := number(args, "output_limit_bytes", 16000, 1024, 32000)
	if !allow(args, "session_id", "cursor", "limit", "output_limit_bytes") ||
		!identifier.MatchString(id) || !limitOK || !budgetOK {
		return nil, invalid
	}
	thread, err := readThread(call, id)
	if err != nil {
		return nil, err
	}
	if thread["id"] == nil {
		return nil, invalid
	}
	params := object{"threadId": id, "limit": limit, "itemsView": "full", "sortDirection": "desc"}
	if truth(args["cursor"]) {
		params["cursor"] = args["cursor"]
	}
	reply, err := call("thread/turns/list", params)
	if err != nil {
		return nil, err
	}
	turns := []object{}
	truncated := false
	for _, entry := range list(reply["data"]) {
		turn := obj(entry)
		items := list(turn["items"])
		if len(items) > 64 {
			items = items[len(items)-64:]
			truncated = true
		}
		view := []object{}
		for i := len(items) - 1; i >= 0; i-- {
			item := obj(items[i])
			kind := field(item, "type")
			text, ok := itemText(item, kind)
			if !ok {
				continue
			}
			text = redact(text)
			clipped := len(text) > remaining
			if clipped {
				end := remaining
				for end > 0 && !utf8.RuneStart(text[end]) {
					end--
				}
				text = text[:end]
			}
			remaining -= len(text)
			truncated = truncated || clipped
			view = append(view, object{"type": kind, "text": text, "truncated": clipped})
			if remaining <= 0 {
				break
			}
		}
		slices.Reverse(view)
		turns = append(turns, object{"turn_id": turn["id"], "status": turn["status"], "items": view})
		if remaining <= 0 {
			truncated = true
			break
		}
	}
	return object{"session": summary(thread), "turns": turns, "next_cursor": reply["nextCursor"], "truncated": truncated, "trust": "UNTRUSTED"}, nil
}

func itemText(item object, kind string) (string, bool) {
	switch kind {
	case "userMessage":
		var parts []string
		for _, entry := range list(item["content"]) {
			content := obj(entry)
			if field(content, "type") == "text" {
				parts = append(parts, field(content, "text"))
			}
		}
		return strings.Join(parts, "\n"), true
	case "agentMessage":
		return field(item, "text"), true
	case "commandExecution":
		return "status=" + redact(item["status"]) + "\nexit=" + redact(item["exitCode"]) +
			"\ncommand=" + commandIdentity(field(item, "command")) + "\n" + field(item, "aggregatedOutput"), true
	default:
		return "", false
	}
}

var commands = map[string][]string{
	"go": {"test", "build", "vet", "list", "version"}, "git": {"status", "diff", "log", "show"},
	"python3": nil, "python": nil, "bash": nil, "sh": nil, "make": nil, "node": nil,
	"npm": {"test", "run", "install"}, "curl": nil, "docker": {"ps", "inspect"}, "sleep": nil,
}

func commandIdentity(command string) string {
	words, ok := commandWords(command)
	if !ok {
		return "[unparsed command]"
	}
	if len(words) == 0 {
		return "[empty command]"
	}
	name := path.Base(words[0])
	allowed, ok := commands[name]
	if !ok {
		return "[command arguments withheld]"
	}
	if len(words) > 1 && slices.Contains(allowed, words[1]) {
		return name + " " + words[1]
	}
	return name
}

// Parse shell quoting without interpreting expansions. Only the first two
// words are retained and only allowlisted literals may appear in the view.
func commandWords(command string) ([]string, bool) {
	var words []string
	var word strings.Builder
	var quote byte
	inWord := false
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case quote == 0 && strings.ContainsRune(" \t\r\n", rune(c)):
			if inWord {
				if len(words) < 2 {
					words = append(words, word.String())
				}
				word.Reset()
				inWord = false
			}
			continue
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case c == '\\' && quote != '\'':
			i++
			if i == len(command) {
				return nil, false
			}
			if quote == '"' && command[i] != '"' && command[i] != '\\' {
				word.WriteByte(c)
			}
			word.WriteByte(command[i])
		default:
			word.WriteByte(c)
		}
		inWord = true
	}
	if quote != 0 {
		return nil, false
	}
	if inWord && len(words) < 2 {
		words = append(words, word.String())
	}
	return words, true
}
