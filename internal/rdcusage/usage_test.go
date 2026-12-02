package rdcusage

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestReadCountsLast24Hours(t *testing.T) {
	now := time.Date(2026, 11, 27, 17, 0, 0, 0, time.UTC)
	log := `2026-11-26T16:59:59Z | start_process | Arguments: {"command":"old"}
2026-11-26T20:00:00+03:00 | start_process      	| Arguments: {"command":"git; printf done"}
2026-11-27T15:11:22.123Z | start_process | Arguments: {"command":"git diff | head"}
2026-11-27T15:12:22Z | start_process | Arguments: {"command":" true\targ"}
2026-11-27T15:13:22Z | read_file | Arguments: {}` + strings.Repeat(" ", 140<<10) + `
2026-11-27T15:14:22Z | start_process | Arguments: {"command":"TOKEN=secret command"}
broken
2026-11-27T17:00:01Z | start_process | Arguments: {"command":"future"}
2026-11-27T17:00:00Z | read_process_output | Arguments: {}`
	path := filepath.Join(t.TempDir(), "calls.log")
	if err := os.WriteFile(path, []byte(log), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(context.Background(), path, now)
	if err != nil {
		t.Fatal(err)
	}
	want := Summary{Total: 6, ByTool: map[string]int{"start_process": 4, "read_file": 1, "read_process_output": 1},
		StartProcessByCommand: map[string]int{"git": 2, "true": 1, "(unknown)": 1}}
	if !reflect.DeepEqual(got, want) || got.MOTD() != "RDC сутки: 6 (start_process 4)" {
		t.Fatalf("got %+v (%s), want %+v", got, got.MOTD(), want)
	}
}
