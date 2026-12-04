package codexdaemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/gorilla/websocket"
)

const maxBridgeInput = 12000
const maxBridgeOutput = 48000

var invalid = errors.New("invalid or unconfirmed Codex operation")
var requestID = regexp.MustCompile("^[0-9a-f]{32}$")
var modelID = regexp.MustCompile("^[A-Za-z0-9._-]{1,80}$")

type bridgeOperation func(caller, object) (object, error)

var operations = map[string]bridgeOperation{
	"sessions_list": sessionsList, "session_read": sessionRead,
	"task_submit": taskSubmit, "task_status": taskStatus, "task_cancel": taskCancel,
}

func Bridge(ctx context.Context, args []string, input io.Reader, output io.Writer) bool {
	err := invalid
	if len(args) == 1 {
		var raw []byte
		raw, err = bridge(ctx, operations[args[0]], input)
		if err == nil {
			_, err = output.Write(append(raw, '\n'))
			return err == nil
		}
	}
	json.NewEncoder(output).Encode(object{
		"error":  "Codex bridge unavailable or request rejected; probe before retry",
		"reason": failureClass(err),
	})
	return false
}

// Report only fixed class names because daemon errors can contain private data.
func failureClass(err error) string {
	var network net.Error
	var closed *websocket.CloseError
	var syntax *json.SyntaxError
	switch {
	case errors.Is(err, syscall.ENOENT):
		return "FileNotFoundError"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "ConnectionRefusedError"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "TimeoutError"
	case errors.Is(err, io.EOF):
		return "EOFError"
	case errors.As(err, &closed):
		return "ConnectionClosedError"
	case errors.Is(err, websocket.ErrBadHandshake):
		return "InvalidStatus"
	case errors.As(err, &syntax):
		return "JSONDecodeError"
	default:
		return "ValueError"
	}
}

func bridge(ctx context.Context, operation bridgeOperation, input io.Reader) ([]byte, error) {
	if operation == nil {
		return nil, invalid
	}
	raw, err := io.ReadAll(io.LimitReader(input, maxBridgeInput+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxBridgeInput {
		return nil, invalid
	}
	var args object
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&args); err != nil {
		return nil, err
	}
	if args == nil || !json.Valid(raw) {
		return nil, invalid
	}
	rpc, err := open(ctx, false)
	if err != nil {
		return nil, err
	}
	defer rpc.conn.Close()
	result, err := operation(rpc.call, args)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(result) != nil || buf.Len()-1 > maxBridgeOutput {
		return nil, invalid
	}
	return buf.Bytes()[:buf.Len()-1], nil
}

func allow(args object, keys ...string) bool {
	for key := range args {
		if !slices.Contains(keys, key) {
			return false
		}
	}
	return true
}

func number(args object, key string, fallback, min, max int) (int, bool) {
	raw, present := args[key]
	if !present {
		return fallback, true
	}
	if v, ok := raw.(bool); ok && min == 1 && v {
		return 1, true
	}
	n, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	v, err := n.Int64()
	return int(v), err == nil && v >= int64(min) && v <= int64(max)
}

func list(value any) []any { out, _ := value.([]any); return out }

func sessionsList(call caller, args object) (object, error) {
	limit, ok := number(args, "limit", 10, 1, 30)
	if !allow(args, "cursor", "limit", "cwd", "archived") || !ok {
		return nil, invalid
	}
	params := object{"limit": limit, "useStateDbOnly": true, "sortKey": "updated_at", "sourceKinds": []string{"cli", "vscode", "exec", "appServer"}}
	for _, key := range []string{"cursor", "cwd", "archived"} {
		if v, present := args[key]; present {
			if len([]rune(field(args, key))) > 2048 {
				return nil, invalid
			}
			params[key] = v
		}
	}
	reply, err := call("thread/list", params)
	data, ok := reply["data"].([]any)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, invalid
	}
	out := make([]object, 0, len(data))
	for _, entry := range data {
		thread := obj(entry)
		if _, ok := thread["id"]; !ok {
			return nil, invalid
		}
		out = append(out, summary(thread))
	}
	return object{"sessions": out, "next_cursor": reply["nextCursor"], "source": "local_codex", "cloud_history": "not_verified"}, nil
}

func taskSubmit(call caller, args object) (object, error) {
	id, message, request := field(args, "session_id"), field(args, "message"), field(args, "request_id")
	mode := field(args, "mode")
	if _, present := args["mode"]; !present {
		mode = "queue"
	}
	if !allow(args, "session_id", "message", "request_id", "mode", "model", "reasoning_effort") ||
		!identifier.MatchString(id) || strings.TrimSpace(message) == "" || len(message) > 4096 ||
		!requestID.MatchString(request) || (mode != "queue" && mode != "start") {
		return nil, invalid
	}
	if args["model"] != nil || args["reasoning_effort"] != nil {
		model, effort := field(args, "model"), field(args, "reasoning_effort")
		if mode == "start" && modelID.MatchString(model) && (args["reasoning_effort"] == nil ||
			slices.Contains([]string{"minimal", "low", "medium", "high", "xhigh"}, effort)) {
			// Overrides remain unavailable. Keep the existing bounded model lookup.
			_, _ = call("model/list", object{"limit": 100, "includeHidden": false})
		}
		return nil, invalid
	}
	thread, err := readThread(call, id)
	status := field(obj(thread["status"]), "type")
	if err != nil {
		return nil, err
	}
	if (status != "active" && status != "idle") || (mode == "start" && status != "idle") {
		return nil, invalid
	}
	params := object{"threadId": id, "input": []object{{"type": "text", "text": message}}, "clientUserMessageId": request}
	if mode == "start" {
		params["approvalPolicy"], params["sandboxPolicy"] = "never", object{"type": "readOnly"}
		reply, err := call("turn/start", params)
		turn := obj(reply["turn"])
		if err != nil {
			return nil, err
		}
		if turn["id"] == nil || turn["status"] == nil {
			return nil, invalid
		}
		return object{"session_id": id, "turn_id": turn["id"], "state": turn["status"], "request_id": request, "mode": "read-only"}, nil
	}
	reply, err := call("thread/queue/add", params)
	queued := obj(reply["queuedSubmission"])
	if err != nil {
		return nil, err
	}
	if queued["id"] == nil {
		return nil, invalid
	}
	return object{"session_id": id, "queue_id": queued["id"], "state": "queued", "request_id": request, "note": "existing session owner processes queue"}, nil
}

func taskCancel(call caller, args object) (object, error) {
	id, queue := field(args, "session_id"), field(args, "queue_id")
	if !allow(args, "session_id", "queue_id") || !identifier.MatchString(id) || !identifier.MatchString(queue) {
		return nil, invalid
	}
	reply, err := call("thread/queue/delete", object{"threadId": id, "queuedSubmissionId": queue})
	if err != nil {
		return nil, err
	}
	if _, ok := reply["deleted"]; !ok {
		return nil, invalid
	}
	return object{"deleted": reply["deleted"], "session_id": id, "queue_id": queue}, nil
}
