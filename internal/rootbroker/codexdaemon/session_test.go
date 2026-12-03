package codexdaemon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const threadID = "thread_12345678"

func TestSessionCreateAndLoadIsolateConfig(t *testing.T) {
	for _, action := range []string{"create", "load"} {
		t.Run(action, func(t *testing.T) {
			method, id := "thread/start", ""
			if action == "load" {
				method, id = "thread/resume", threadID
			}
			calls := 0
			call := func(name string, args object) (object, error) {
				calls++
				switch name {
				case "thread/read":
					if action != "load" || args["threadId"] != id {
						t.Fatal(name, args)
					}
					return object{"thread": object{"id": id, "cwd": cwd, "status": object{"type": "notLoaded"}}}, nil
				case "config/read":
					return object{"config": object{"mcp_servers": object{"gitverse": object{}}, "plugins": object{"plugin@market": object{}}, "apps": object{"_default": nil, "app-id": object{}}}}, nil
				case method:
					for _, key := range []string{`mcp_servers."gitverse".enabled`, `plugins."plugin@market".enabled`, `apps."app-id".enabled`, "apps._default.enabled", "apps._default.destructive_enabled", "apps._default.open_world_enabled"} {
						if obj(args["config"])[key] != false {
							t.Fatal(key, args)
						}
					}
					if args["sandbox"] != "read-only" || args["approvalPolicy"] != "never" ||
						(action == "load" && (args["threadId"] != id || args["excludeTurns"] != true)) ||
						(action == "create" && (args["ephemeral"] != false || args["serviceName"] != "mcpshka")) {
						t.Fatal(args)
					}
					return object{"thread": object{"id": threadID, "sessionId": threadID, "cwd": cwd}, "cwd": cwd, "sandbox": object{"type": "readOnly"}, "approvalPolicy": "never"}, nil
				default:
					t.Fatal(name)
				}
				return nil, nil
			}
			out, err := session(call, action, id, nil)
			wantCalls := 2
			if action == "load" {
				wantCalls++
			}
			if err != nil || out.ThreadID != threadID || !out.PolicyVerified || len(out.Servers) != 1 || out.Servers[0] != "gitverse" || calls != wantCalls {
				t.Fatal(out, err, calls)
			}
		})
	}
}

func TestSessionFailClosed(t *testing.T) {
	oversized := object{}
	for i := range 129 {
		oversized[fmt.Sprint(i)] = object{}
	}
	for _, config := range []object{{"apps": []any{}}, {"plugins": nil}, {"mcp_servers": oversized}} {
		_, err := session(func(method string, _ object) (object, error) {
			if method != "config/read" {
				t.Fatal(method)
			}
			return object{"config": config}, nil
		}, "create", "", nil)
		if err == nil {
			t.Fatal(config)
		}
	}
	_, err := session(func(method string, _ object) (object, error) {
		if method != "thread/read" {
			t.Fatal(method)
		}
		return object{"thread": object{"id": threadID, "cwd": cwd, "status": object{"type": "active"}}}, nil
	}, "load", threadID, nil)
	if err == nil {
		t.Fatal("busy thread resumed")
	}

	for _, sandbox := range []any{nil, []any{}, "readOnly", object{"type": "dangerFullAccess"}, object{"type": "readOnly", "networkAccess": true}} {
		out, err := metadata(object{"thread": object{"id": threadID, "sessionId": threadID, "cwd": cwd}, "cwd": cwd, "approvalPolicy": "never", "sandbox": sandbox}, "")
		if err != nil || out.ThreadID != threadID || out.PolicyVerified {
			t.Fatal(out, err)
		}
	}
	out, err := metadata(object{"thread": object{"id": threadID, "sessionId": "bad"}}, "")
	if err != nil || out.ThreadID != threadID || out.SessionID != "" || out.PolicyVerified {
		t.Fatal(out, err)
	}
}

func TestSessionProbeRequiresCompleteDisabledInventory(t *testing.T) {
	good := object{"name": "gitverse", "runtimeStatus": "disabled", "tools": object{}, "resources": []any{}}
	for _, tc := range []struct {
		entry  object
		cursor string
		ok     bool
	}{
		{good, "", true}, {good, "more", false}, {nil, "", false},
		{object{"name": "gitverse", "runtimeStatus": "starting"}, "", false},
		{object{"name": "gitverse", "runtimeStatus": "disabled", "tools": object{"writer": object{}}}, "", false},
	} {
		reply, err := session(func(method string, args object) (object, error) {
			if args["threadId"] != threadID {
				t.Fatal(args)
			}
			if method == "thread/read" {
				return object{"thread": object{"id": threadID, "cwd": cwd, "status": object{"type": "idle"}}}, nil
			}
			if method != "mcpServerStatus/list" {
				t.Fatal(method)
			}
			data := []any{}
			if tc.entry != nil {
				data = append(data, tc.entry)
			}
			return object{"data": data, "nextCursor": tc.cursor}, nil
		}, "probe", threadID, []string{"gitverse"})
		if (err == nil) != tc.ok || reply.Isolated != tc.ok {
			t.Fatal(tc, reply, err)
		}
	}
}

func TestPeerMatchesOnlySelectedExecutable(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "selected"), filepath.Join(dir, "other")
	for _, path := range []string{a, b} {
		if err := os.WriteFile(path, []byte("fixture"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	selected, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	if !peerMatches(0, selected, selected) || peerMatches(1, selected, selected) || peerMatches(0, selected, other) {
		t.Fatal("peer identity check")
	}
	if err := os.Chmod(a, 0777); err != nil {
		t.Fatal(err)
	}
	writable, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	if peerMatches(0, writable, writable) {
		t.Fatal("writable executable accepted")
	}
}
