// Package rdcusage summarizes Remote Desktop Commander activity.
package rdcusage

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

const LogPath = "/root/.claude-server-commander/claude_tool_call.log"

type Summary struct {
	Total                 int            `json:"total"`
	ByTool                map[string]int `json:"by_tool"`
	StartProcessByCommand map[string]int `json:"start_process_by_command"`
}

func (s Summary) MOTD() string {
	return fmt.Sprintf("RDC сутки: %d (start_process %d)", s.Total, s.ByTool["start_process"])
}

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_]{1,64}$`)
var commandWord = regexp.MustCompile(`^[a-zA-Z0-9_./+~-]{1,128}$`)

func Read(ctx context.Context, path string, now time.Time) (Summary, error) {
	f, err := os.Open(path)
	if err != nil {
		return Summary{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Summary{}, err
	}
	return count(ctx, io.LimitReader(f, info.Size()), now)
}

func count(ctx context.Context, input io.Reader, now time.Time) (Summary, error) {
	s := Summary{ByTool: map[string]int{}, StartProcessByCommand: map[string]int{}}
	r := bufio.NewReaderSize(input, 128<<10)
	cutoff := now.Add(-24 * time.Hour)
	for continuation := false; ; {
		if err := ctx.Err(); err != nil {
			return Summary{}, err
		}
		line, err := r.ReadSlice('\n')
		if !continuation && len(line) != 0 {
			s.add(line, cutoff, now)
		}
		if err == io.EOF {
			return s, nil
		}
		continuation = err == bufio.ErrBufferFull
		if err != nil && !continuation {
			return Summary{}, err
		}
	}
}

func (s *Summary) add(line []byte, cutoff, now time.Time) {
	ts, rest, ok := bytes.Cut(line, []byte("|"))
	if !ok {
		return
	}
	tool, rest, ok := bytes.Cut(rest, []byte("|"))
	name := string(bytes.TrimSpace(tool))
	args, hasArgs := bytes.CutPrefix(bytes.TrimSpace(rest), []byte("Arguments:"))
	if !ok || !hasArgs || !toolName.MatchString(name) {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, string(bytes.TrimSpace(ts)))
	if err != nil || at.Before(cutoff) || at.After(now) {
		return
	}
	s.Total++
	s.ByTool[name]++
	if name == "start_process" {
		var in struct{ Command string }
		key := "(unknown)"
		if json.Unmarshal(args, &in) == nil {
			words := strings.Fields(in.Command)
			if len(words) != 0 {
				word := words[0]
				if i := strings.IndexAny(word, ";|&"); i >= 0 {
					word = word[:i]
				}
				if commandWord.MatchString(word) {
					key = word
				}
			}
		}
		s.StartProcessByCommand[key]++
	}
}
