package lanetools

import (
	"encoding/hex"
	"encoding/json"
	"errors"
)

func snapshotReceipt(in Input, raw []byte) (json.RawMessage, error) {
	var reply struct {
		OK       *bool  `json:"ok"`
		Code     string `json:"code"`
		Outcome  string `json:"outcome"`
		Snapshot string `json:"snapshot"`
		Result   struct {
			File   string   `json:"file"`
			SHA    string   `json:"backup_sha256"`
			Unknown []string `json:"unknown"`
		} `json:"result"`
		Journal struct {
			State    string `json:"state"`
			Verified bool   `json:"verified"`
		} `json:"journal"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply.OK == nil {
		return nil, errors.New("LANE_ROUTER_RESULT_UNKNOWN: check Lane before retrying")
	}
	if !*reply.OK {
		if reply.Outcome == "UNKNOWN" || reply.Journal.State == "REVERT_FAILED" {
			return nil, errors.New("LANE_ROUTER_RESULT_UNKNOWN: check Lane before retrying")
		}
		code := "LANE_ROUTER_REFUSED"
		if reply.Code == "BE900_SESSION_BUSY" {
			code = reply.Code
		}
		if reply.Journal.State == "REVERTED" {
			code = "LANE_ROUTER_REVERTED"
		}
		return json.Marshal(map[string]any{"ok": false, "code": code, "snapshot_id": in.SnapshotID})
	}
	expected := "/var/lib/lane/router/mcp-" + in.SnapshotID + ".json"
	if in.Action == "router snapshot" {
		digest, err := hex.DecodeString(reply.Result.SHA)
		if reply.Result.File != expected || err != nil || len(digest) != 32 {
			return nil, errors.New("LANE_SNAPSHOT_UNVERIFIED: check Lane before retrying")
		}
		return json.Marshal(map[string]any{
			"ok": true, "snapshot_id": in.SnapshotID, "backup_sha256": reply.Result.SHA,
			"snapshot_created": true, "actual_mutation": false,
			"unread_forms": len(reply.Result.Unknown),
		})
	}
	if reply.Snapshot != expected || reply.Journal.State != "VERIFIED" || !reply.Journal.Verified {
		return nil, errors.New("LANE_ROLLBACK_UNVERIFIED: check Lane before retrying")
	}
	return json.Marshal(map[string]any{
		"ok": true, "snapshot_id": in.SnapshotID, "state": "VERIFIED", "actual_mutation": true,
	})
}
