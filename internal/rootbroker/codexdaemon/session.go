package codexdaemon

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
)

const cwd = "/root/repos/mcpshka"

var (
	identifier  = regexp.MustCompile("^[A-Za-z0-9_-]{8,128}$")
	configName  = regexp.MustCompile("^[A-Za-z0-9_.@/-]{1,128}$")
	unconfirmed = errors.New("Codex daemon result unconfirmed")
)

type SessionResult struct {
	ThreadID       string
	SessionID      string
	PolicyVerified bool
	Isolated       bool
	Servers        []string
}

func Session(ctx context.Context, action, threadID string, servers []string) (SessionResult, error) {
	if (action != "create" && action != "load" && action != "probe") ||
		(action != "create" && !identifier.MatchString(threadID)) || len(servers) > 128 {
		return SessionResult{}, unconfirmed
	}
	r, err := open(ctx, true)
	if err != nil {
		return SessionResult{}, unconfirmed
	}
	defer r.conn.Close()
	return session(r.call, action, threadID, servers)
}

func session(call caller, action, threadID string, servers []string) (SessionResult, error) {
	if action != "create" {
		reply, err := readThread(call, threadID)
		status := field(obj(reply["status"]), "type")
		if err != nil || field(reply, "id") != threadID || field(reply, "cwd") != cwd ||
			(status != "idle" && !(action == "load" && status == "notLoaded")) {
			return SessionResult{}, unconfirmed
		}
		if action == "probe" {
			return probe(call, threadID, servers)
		}
	}
	overrides, servers, err := isolatedConfig(call)
	if err != nil {
		return SessionResult{}, unconfirmed
	}
	params := object{"cwd": cwd, "approvalPolicy": "never", "sandbox": "read-only", "config": overrides}
	method := "thread/start"
	if action == "load" {
		method = "thread/resume"
		params["threadId"], params["excludeTurns"] = threadID, true
	} else {
		params["ephemeral"], params["serviceName"] = false, "mcpshka"
	}
	reply, err := call(method, params)
	if err != nil {
		return SessionResult{}, unconfirmed
	}
	result, err := metadata(reply, threadID)
	result.Servers = servers
	return result, err
}

func isolatedConfig(call caller) (object, []string, error) {
	reply, err := call("config/read", object{"cwd": cwd, "includeLayers": false})
	config := obj(reply["config"])
	if err != nil || config == nil {
		return nil, nil, unconfirmed
	}
	overrides := object{"apps._default.enabled": false, "apps._default.destructive_enabled": false, "apps._default.open_world_enabled": false}
	servers := []string{}
	budget := 4096
	for _, section := range []string{"mcp_servers", "plugins", "apps"} {
		raw, present := config[section]
		if !present {
			continue
		}
		entries := obj(raw)
		if entries == nil || len(entries) > 128 {
			return nil, nil, unconfirmed
		}
		for name, value := range entries {
			if section == "apps" && name == "_default" && value == nil {
				continue
			}
			if !configName.MatchString(name) || obj(value) == nil {
				return nil, nil, unconfirmed
			}
			overrides[section+"."+strconv.Quote(name)+".enabled"] = false
			if section == "mcp_servers" {
				servers = append(servers, name)
				budget -= len(name)
			}
		}
	}
	if budget < 0 {
		return nil, nil, unconfirmed
	}
	return overrides, servers, nil
}

func metadata(reply object, expected string) (SessionResult, error) {
	thread := obj(reply["thread"])
	id := field(thread, "id")
	if !identifier.MatchString(id) || (expected != "" && id != expected) {
		return SessionResult{}, unconfirmed
	}
	out := SessionResult{ThreadID: id}
	if sid := field(thread, "sessionId"); identifier.MatchString(sid) {
		out.SessionID = sid
		sandbox := obj(reply["sandbox"])
		network, present := sandbox["networkAccess"]
		out.PolicyVerified = field(reply, "cwd") == cwd && field(thread, "cwd") == cwd &&
			field(reply, "approvalPolicy") == "never" && field(sandbox, "type") == "readOnly" &&
			(!present || network == false)
	}
	return out, nil
}

func probe(call caller, thread string, servers []string) (SessionResult, error) {
	reply, err := call("mcpServerStatus/list", object{"threadId": thread, "limit": 128})
	data, ok := reply["data"].([]any)
	if err != nil || !ok || len(data) > 128 || truth(reply["nextCursor"]) {
		return SessionResult{}, unconfirmed
	}
	seen := make(map[string]bool, len(data))
	for _, entry := range data {
		server := obj(entry)
		if field(server, "runtimeStatus") != "disabled" || truth(server["tools"]) ||
			truth(server["resources"]) || truth(server["resourceTemplates"]) || truth(server["toolsError"]) {
			return SessionResult{}, unconfirmed
		}
		seen[field(server, "name")] = true
	}
	for _, name := range servers {
		if !seen[name] {
			return SessionResult{}, unconfirmed
		}
	}
	return SessionResult{ThreadID: thread, Isolated: true}, nil
}

func readThread(call caller, thread string) (object, error) {
	reply, err := call("thread/read", object{"threadId": thread, "includeTurns": false})
	return obj(reply["thread"]), err
}

func obj(value any) object                   { out, _ := value.(object); return out }
func field(object object, key string) string { out, _ := object[key].(string); return out }

func truth(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case float64:
		return v != 0
	case json.Number:
		n, _ := v.Float64()
		return n != 0
	case bool:
		return v
	case []any:
		return len(v) != 0
	case object:
		return len(v) != 0
	default:
		return true
	}
}
