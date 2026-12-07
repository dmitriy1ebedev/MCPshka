package codexdaemon

import "slices"

func taskStatus(call caller, args object) (object, error) {
	id := field(args, "session_id")
	queue, request, turnID := field(args, "queue_id"), field(args, "request_id"), field(args, "turn_id")
	queueCursor, turnCursor := field(args, "queue_cursor"), field(args, "turn_cursor")
	if !allow(args, "session_id", "queue_id", "request_id", "turn_id", "queue_cursor", "turn_cursor") ||
		!identifier.MatchString(id) || (args["request_id"] != nil && !requestID.MatchString(request)) ||
		(truth(args["queue_id"]) && !identifier.MatchString(queue)) ||
		(truth(args["turn_id"]) && !identifier.MatchString(turnID)) ||
		(truth(args["queue_cursor"]) && (queueCursor == "" || len([]rune(queueCursor)) > 2048)) ||
		(truth(args["turn_cursor"]) && (turnCursor == "" || len([]rune(turnCursor)) > 2048)) {
		return nil, invalid
	}
	thread, err := readThread(call, id)
	if err != nil {
		return nil, err
	}
	if field(thread, "id") != id {
		return nil, invalid
	}
	params := object{"threadId": id, "limit": 30}
	if queueCursor != "" {
		params["cursor"] = queueCursor
	}
	page, err := call("thread/queue/list", params)
	if err != nil {
		return nil, err
	}
	data := list(page["data"])
	out := object{"session": summary(thread), "state": "unknown", "queued": nil, "queue_count": len(data),
		"queue_next_cursor": page["nextCursor"], "result_tool": "codex_intent", "result_action": "codex_session_read", "trust": "UNTRUSTED",
		"request_id": args["request_id"], "observation_scope": "submission and linked turns; not workflow DONE or writer authorization"}
	if queue != "" || request != "" {
		for _, entry := range data {
			item := obj(entry)
			if (queue == "" || field(item, "id") == queue) && (request == "" || field(item, "clientUserMessageId") == request) {
				if out["queued"] == true || item["id"] == nil {
					return nil, invalid
				}
				out["state"], out["queued"], out["queue_id"] = "queued", true, item["id"]
			}
		}
		if out["queued"] == true {
			return out, nil
		}
		if !truth(page["nextCursor"]) && queueCursor == "" {
			out["queued"] = false
		}
	}
	if request == "" && turnID == "" {
		return out, nil
	}
	return turnStatus(call, id, request, turnID, turnCursor, thread, out)
}

func turnStatus(call caller, id, request, turnID, cursor string, thread, out object) (object, error) {
	params := object{"threadId": id, "limit": 10, "itemsView": "summary", "sortDirection": "desc"}
	latest, err := call("thread/turns/list", params)
	if err != nil {
		return nil, err
	}
	history := latest
	if cursor != "" {
		params["cursor"] = cursor
		history, err = call("thread/turns/list", params)
		if err != nil {
			return nil, err
		}
	}
	fresh := list(latest["data"])
	turns := slices.Clone(fresh)
	for _, entry := range list(history["data"]) {
		if !slices.ContainsFunc(fresh, func(v any) bool { return field(obj(v), "id") == field(obj(entry), "id") }) {
			turns = append(turns, entry)
		}
	}
	out["turn_next_cursor"] = history["nextCursor"]
	var matched object
	for _, entry := range turns {
		turn := obj(entry)
		match := request == "" && field(turn, "id") == turnID
		if request != "" {
			match = slices.ContainsFunc(list(turn["items"]), func(entry any) bool {
				item := obj(entry)
				return field(item, "type") == "userMessage" && field(item, "clientId") == request
			})
		}
		if match {
			if matched != nil || field(turn, "id") == "" {
				return nil, invalid
			}
			matched = turn
		}
	}
	if matched == nil {
		return out, nil
	}
	anchor, root := field(matched, "id"), field(matched, "rootTurnId")
	if root == "" {
		root = anchor
	}
	linked := func(turn object) bool { return field(turn, "id") == anchor || field(turn, "rootTurnId") == root }
	if turnID != "" && !slices.ContainsFunc(turns, func(entry any) bool {
		turn := obj(entry)
		return field(turn, "id") == turnID && linked(turn)
	}) {
		return out, nil
	}
	for _, entry := range fresh {
		turn := obj(entry)
		if !linked(turn) {
			continue
		}
		state := map[string]string{"inProgress": "running", "completed": "completed", "failed": "failed", "interrupted": "blocked"}[field(turn, "status")]
		if state == "" {
			state = "unknown"
		}
		if state == "running" && slices.ContainsFunc(list(obj(thread["status"])["activeFlags"]), func(v any) bool {
			return v == "waitingOnApproval" || v == "waitingOnUserInput"
		}) {
			state = "blocked"
		}
		out["state"], out["turn_id"], out["root_turn_id"], out["turn_status"] = state, turn["id"], root, turn["status"]
		break
	}
	return out, nil
}
