package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/jobs"
	"mcpshka/internal/policy"
)

// The fixed executable fixture observes the actual child environment without
// compiling another Go toolchain; it does not simulate the MCP admission path.
func TestExecStartGoTestPrivateTemp(t *testing.T) {
	for _, tc := range []struct {
		name, subcommand string
		custom           bool
	}{
		{"default", "test", false}, {"explicit_tmpdir", "test", true}, {"build_unchanged", "build", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, state := t.TempDir(), t.TempDir()
			command := filepath.Join(work, "go")
			if err := os.WriteFile(command, []byte("#!/bin/sh\nprintf '%s\\n' \"$TMPDIR\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			manager, err := jobs.New(state, &policy.Policy{AllowedWorkdirs: []string{work}, DeniedCommands: map[string]struct{}{}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { manager.Close(time.Second) })
			client := uploadClient(t, manager, "holder", "operator")
			args := map[string]any{"command": command, "args": []string{tc.subcommand}, "workdir": work, "timeout_seconds": 10, "idempotency_key": "temp-" + tc.name}
			want := ""
			if tc.custom {
				want = t.TempDir()
				args["env"] = map[string]string{"TMPDIR": want}
			}
			first := callSnapshot(t, context.Background(), client, args)
			replay := callSnapshot(t, context.Background(), client, args)
			if first.ID == "" || replay.ID != first.ID {
				t.Fatal("retry started a second job")
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				s, err := manager.Get(first.ID)
				if err != nil {
					t.Fatal(err)
				}
				if s.State == jobs.Done {
					break
				}
				if s.State != jobs.Running || time.Now().After(deadline) {
					t.Fatalf("job failed to finish: %+v", s)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if tc.subcommand == "test" && !tc.custom {
				want = filepath.Join(state, first.ID, "tmp")
			}
			out, err := manager.Read(first.ID, "stdout", 0, 4096)
			if err != nil || strings.TrimSpace(out.Text) != want {
				t.Fatalf("child TMPDIR=%q want %q: %v", out.Text, want, err)
			}
			private := filepath.Join(state, first.ID, "tmp")
			info, err := os.Stat(private)
			if tc.subcommand == "test" && !tc.custom {
				if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
					t.Fatalf("private tmp not 0700: %v %v", info, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("changed explicit/non-test temp behavior: %v", err)
			}
		})
	}
}
