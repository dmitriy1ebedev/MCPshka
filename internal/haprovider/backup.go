package haprovider

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"mcpshka/internal/effectreconcile"
	"mcpshka/internal/failure"
	"mcpshka/internal/idempotency"
)

const localBackupAgent = "backup.local"

var backupID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,96}$")

type BackupProof struct {
	ID   string
	Size int64
}

// FindBackup checks the exact generated name and the completed local copy.
// An idle inventory without the name cannot rule out an in-flight request.
func (c *Client) FindBackup(ctx context.Context, name string) (BackupProof, bool, error) {
	result, err := c.WS(ctx, map[string]any{"type": "backup/info"})
	if err != nil {
		return BackupProof{}, false, err
	}
	return inspectBackup(result[0], name)
}

func inspectBackup(raw json.RawMessage, name string) (BackupProof, bool, error) {
	var info struct {
		State       string
		AgentErrors map[string]json.RawMessage `json:"agent_errors"`
		Backups     []struct {
			ID            string `json:"backup_id"`
			Name          string
			HomeAssistant bool `json:"homeassistant_included"`
			Database      bool `json:"database_included"`
			Agents        map[string]struct{ Size int64 }
		}
	}
	if json.Unmarshal(raw, &info) != nil || info.State == "" || info.Backups == nil || info.AgentErrors[localBackupAgent] != nil {
		return BackupProof{}, false, errors.New("local backup inventory unavailable")
	}
	var proof BackupProof
	for _, b := range info.Backups {
		if b.Name != name {
			continue
		}
		size := b.Agents[localBackupAgent].Size
		if proof.ID != "" || !backupID.MatchString(b.ID) || size <= 0 || !b.HomeAssistant || !b.Database {
			return BackupProof{}, false, errors.New("local backup identity or contents unverified")
		}
		proof = BackupProof{ID: b.ID, Size: size}
	}
	return proof, proof.ID == "" && info.State == "idle", nil
}

func (c *Client) GenerateBackup(ctx context.Context, name string) (CallResult, error) {
	_, err := c.WS(ctx, map[string]any{
		"type": "backup/generate", "name": name, "agent_ids": []string{localBackupAgent},
		"include_database": true, "include_homeassistant": true, "include_all_addons": false,
	})
	if err != nil {
		var rejection *wsRejection
		if errors.As(err, &rejection) && rejection.code == "invalid_format" {
			return CallResult{}, failure.Rejected("BACKUP_FORMAT_REJECTED", "ha_service_call", "Home Assistant refused the backup request before dispatch", nil)
		}
		return CallResult{}, err
	}
	return CallResult{}, errors.New("backup submitted; awaiting the completed inventory entry")
}

func (ha *Client) ObserveBackup(ctx context.Context, in effectreconcile.Intent) (effectreconcile.Observation, error) {
	backup, absent, err := ha.FindBackup(ctx, in.Target.Name)
	if err != nil {
		return effectreconcile.Observation{}, err
	}
	if backup.ID != "" {
		out := CallResult{Domain: "backup", Service: "create", Changed: []State{}, BackupID: backup.ID, SizeBytes: backup.Size}
		return effectreconcile.Observation{Output: out, Proof: map[string]any{"backup_id": backup.ID, "size_bytes": backup.Size}}, nil
	}
	return effectreconcile.Observation{Absent: absent, Proof: map[string]any{"source": "backup/info", "state": "idle_without_matching_backup"}}, nil
}

func (ha *Client) CreateBackup(ctx context.Context, store *idempotency.Store, owner, key string, payload any) (CallResult, error) {
	name := "MCPshka " + effectreconcile.Marker(owner, key)
	return effectreconcile.Run(ctx, store, key, "ha_service_call", key, owner, payload, func() (effectreconcile.Target, string, error) {
		return effectreconcile.Target{Kind: "ha-backup", Name: name, Action: "create"}, "", nil
	}, ha.ObserveBackup, func() (CallResult, error) { return ha.GenerateBackup(ctx, name) })
}
