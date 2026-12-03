package codexdaemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"
)

const bridgeSession = "session-123"
const bridgeRequest = "1234567890abcdef1234567890abcdef"

func threadReply(status string) object {
	return object{"thread": object{"id": bridgeSession, "status": object{"type": status, "activeFlags": []any{"waitingOnApproval"}}}}
}

func TestBridgeStatus(t *testing.T) {
	item := object{"id": "queued-123", "clientUserMessageId": bridgeRequest}
	turn := object{"id": "original-123", "status": "completed", "items": []any{object{"type": "userMessage", "clientId": bridgeRequest}}}
	linked := object{"id": "continued-123", "rootTurnId": "original-123", "status": "inProgress"}
	for _, tt := range []struct {
		name    string
		queue   []any
		queueID string
		latest  []any
		history []any
		state   string
		queued  any
		cursor  bool
	}{
		{name: "queue after lost reply", queue: []any{item}, state: "queued", queued: true},
		{name: "queue and request disagree", queue: []any{item}, queueID: "other-123", state: "unknown", queued: false},
		{name: "ambiguous", queue: []any{item, item}},
		{name: "unknown state", latest: []any{object{"id": "original-123", "status": "other", "items": turn["items"]}}, state: "unknown", queued: false},
		{name: "older cursor rechecks continuation", latest: []any{linked}, history: []any{turn}, state: "blocked", cursor: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := object{"session_id": bridgeSession, "request_id": bridgeRequest}
			if tt.queueID != "" {
				args["queue_id"] = tt.queueID
			}
			if tt.cursor {
				args["turn_cursor"] = "turn-next"
				args["queue_cursor"] = "queue-next"
			}
			reply, err := taskStatus(func(method string, params object) (object, error) {
				switch method {
				case "thread/read":
					return threadReply("active"), nil
				case "thread/queue/list":
					return object{"data": tt.queue}, nil
				case "thread/turns/list":
					if params["itemsView"] != "summary" || params["sortDirection"] != "desc" {
						t.Fatalf("unbounded status request: %v", params)
					}
					if params["cursor"] == "turn-next" {
						return object{"data": tt.history, "nextCursor": "older"}, nil
					}
					return object{"data": tt.latest}, nil
				default:
					t.Fatalf("unexpected method %s", method)
					return nil, nil
				}
			}, args)
			if tt.state == "" {
				if !errors.Is(err, invalid) {
					t.Fatalf("ambiguous request: %v, %v", reply, err)
				}
				return
			}
			if err != nil || reply["state"] != tt.state || reply["queued"] != tt.queued {
				t.Fatalf("status: %v, %v", reply, err)
			}
			if tt.cursor && (reply["turn_next_cursor"] != "older" || reply["turn_id"] != "continued-123" || reply["root_turn_id"] != "original-123") {
				t.Fatalf("continuation: %v", reply)
			}
		})
	}
	t.Run("reject wrong session", func(t *testing.T) {
		_, err := taskStatus(func(method string, _ object) (object, error) {
			if method != "thread/read" {
				t.Fatalf("unexpected %s", method)
			}
			return object{"thread": object{"id": "wrong-123"}}, nil
		}, object{"session_id": bridgeSession})
		if !errors.Is(err, invalid) {
			t.Fatal(err)
		}
	})
}

func TestBridgeSubmit(t *testing.T) {
	for _, tt := range []struct {
		mode, status, model string
		want                []string
	}{
		{"queue", "active", "", []string{"thread/read", "thread/queue/add"}},
		{"start", "idle", "", []string{"thread/read", "turn/start"}},
		{"start", "active", "", []string{"thread/read"}},
		{"start", "idle", "model", []string{"model/list"}},
		{"queue", "idle", "model", nil},
	} {
		args := object{"session_id": bridgeSession, "request_id": bridgeRequest, "message": "review documentation", "mode": tt.mode}
		if tt.model != "" {
			args["model"] = tt.model
		}
		var methods []string
		reply, err := taskSubmit(func(method string, params object) (object, error) {
			methods = append(methods, method)
			switch method {
			case "thread/read":
				return threadReply(tt.status), nil
			case "thread/queue/add":
				if params["clientUserMessageId"] != bridgeRequest {
					t.Fatal(params)
				}
				return object{"queuedSubmission": object{"id": "queued-123"}}, nil
			case "turn/start":
				if params["approvalPolicy"] != "never" || field(obj(params["sandboxPolicy"]), "type") != "readOnly" || params["clientUserMessageId"] != bridgeRequest {
					t.Fatal(params)
				}
				return object{"turn": object{"id": "turn-123", "status": "inProgress"}}, nil
			case "model/list":
				return object{}, nil
			default:
				t.Fatalf("unexpected %s", method)
				return nil, nil
			}
		}, args)
		if !reflect.DeepEqual(methods, tt.want) || (err == nil) != (len(tt.want) == 2) {
			t.Fatalf("%v: %v %v %v", tt, methods, reply, err)
		}
	}
}

func TestBridgeRead(t *testing.T) {
	const private = "private-credential"
	items := make([]any, 64)
	for i := range items {
		items[i] = object{"type": "agentMessage", "text": "old"}
	}
	items = append(items, object{"type": "userMessage", "content": []any{object{"type": "text", "text": nil}}},
		object{"type": "commandExecution", "status": "inProgress", "exitCode": nil, "command": "curl --token " + private, "aggregatedOutput": "Bearer " + private},
		object{"type": "agentMessage", "text": strings.Repeat("界", 340)})
	reply, err := sessionRead(func(method string, params object) (object, error) {
		if method == "thread/read" {
			return threadReply("active"), nil
		}
		if method != "thread/turns/list" || params["itemsView"] != "full" || params["cursor"] != "next" {
			t.Fatal(method, params)
		}
		return object{"data": []any{object{"id": "turn-123", "items": items}}}, nil
	}, object{"session_id": bridgeSession, "output_limit_bytes": json.Number("1024"), "cursor": "next"})
	if err != nil {
		t.Fatal(err)
	}
	view := reply["turns"].([]object)[0]["items"].([]object)
	total := 0
	for _, item := range view {
		text := field(item, "text")
		total += len(text)
		if !utf8.ValidString(text) || strings.Contains(text, private) {
			t.Fatal(item)
		}
	}
	if len(view) > 64 || total > 1024 || reply["truncated"] != true || reply["trust"] != "UNTRUSTED" || field(view[len(view)-1], "text") != strings.Repeat("界", 340) {
		t.Fatalf("unexpected bounded output: %d bytes, %d items", total, len(view))
	}
	command, _ := itemText(obj(items[65]), "commandExecution")
	if !strings.Contains(redact(command), "exit=\ncommand=curl\nBearer [REDACTED]") {
		t.Fatal("command identity or redaction changed")
	}
}

func TestBridgeListCancelAndFailure(t *testing.T) {
	reply, err := sessionsList(func(method string, params object) (object, error) {
		if method != "thread/list" || params["limit"] != 30 || params["cwd"] != "/example" || params["useStateDbOnly"] != true || !reflect.DeepEqual(params["sourceKinds"], []string{"cli", "vscode", "exec", "appServer"}) {
			t.Fatal(method, params)
		}
		return object{"data": []any{object{"id": bridgeSession, "name": "password=private-credential"}}}, nil
	}, object{"limit": json.Number("30"), "cwd": "/example"})
	if err != nil || reply["sessions"].([]object)[0]["name"] != "password=[REDACTED]" {
		t.Fatal(reply, err)
	}
	reply, err = taskCancel(func(method string, params object) (object, error) {
		if method != "thread/queue/delete" || params["queuedSubmissionId"] != "queued-123" || params["threadId"] != bridgeSession {
			t.Fatal(method, params)
		}
		return object{"deleted": false}, nil
	}, object{"session_id": bridgeSession, "queue_id": "queued-123"})
	if err != nil || reply["deleted"] != false {
		t.Fatal(reply, err)
	}
	for _, args := range [][]string{{"unsupported"}, {"task_status"}} {
		var output bytes.Buffer
		if Bridge(context.Background(), args, strings.NewReader(strings.Repeat("x", maxBridgeInput+1)), &output) || !strings.Contains(output.String(), "\"reason\":\"ValueError\"") {
			t.Fatal(output.String())
		}
	}
	if text := redact("Bearer\u00a0private-credential"); text != "Bearer\u00a0[REDACTED]" {
		t.Fatal("Unicode whitespace bypassed redaction")
	}
	if failureClass(errors.Join(errors.New("private-credential"), syscall.ENOENT)) != "FileNotFoundError" {
		t.Fatal("transport reason changed")
	}
}
