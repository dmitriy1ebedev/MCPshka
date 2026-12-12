package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"mcpshka/internal/artifacts"
	"mcpshka/internal/authn"
	"mcpshka/internal/jobs"
	"mcpshka/internal/tools/artifactdelivery"
)

type ArtifactUploadInput = artifactdelivery.ArtifactUploadInput
type ArtifactUploadStatusInput = artifactdelivery.ArtifactUploadStatusInput

var uploadOwner = authn.Owner
var runArtifactUpload = artifactdelivery.RunUpload

func registerArtifactUploads(r *toolRegistry, m *jobs.Manager, inbox *artifacts.Inbox) {
	artifactdelivery.RegisterUploads(r.install, m, inbox)
}
func artifactUploadCompat(ctx context.Context, m *jobs.Manager, inbox *artifacts.Inbox, in ExecStartInput) (jobs.Snapshot, error) {
	if len(in.Args) != 3 || len(in.Args[2]) > 40*1024 || len(in.Env) != 0 || in.ApprovalToken != "" || in.PlanHash != "" {
		return jobs.Snapshot{}, errors.New("artifact-upload requires ACTION JSON and no execution overrides")
	}
	if _, e := m.Policy().CheckWorkdir(in.Workdir); e != nil {
		return jobs.Snapshot{}, e
	}
	var input ArtifactUploadInput
	if e := json.Unmarshal([]byte(in.Args[2]), &input); e != nil {
		return jobs.Snapshot{}, e
	}
	if input.IdempotencyKey != "" && input.IdempotencyKey != in.IdempotencyKey {
		return jobs.Snapshot{}, errors.New("upload retry key differs from exec_start key")
	}
	input.IdempotencyKey = in.IdempotencyKey
	out, e := runArtifactUpload(ctx, inbox, m, in.Args[1], input)
	if e != nil {
		return jobs.Snapshot{}, e
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return jobs.Snapshot{}, e
	}
	hash := sha256.Sum256([]byte(in.Args[2]))
	ownerHash := sha256.Sum256([]byte(uploadOwner(ctx)))
	return m.StoreReceipt("mcpshka", []string{"artifact-upload", in.Args[1], "request-sha256:" + hex.EncodeToString(hash[:]), "owner-sha256:" + hex.EncodeToString(ownerHash[:])}, in.Workdir, string(raw))
}
func artifactInbox(m *jobs.Manager) *artifacts.Inbox {
	return artifacts.NewInbox(filepath.Join(filepath.Dir(m.StateDir()), "artifact-inbox"), m.Database())
}

func isArtifactUploadMutation(name string, input map[string]any) bool {
	if strings.HasPrefix(name, "artifact_upload_") {
		return true
	}
	if name != "exec_start" {
		return false
	}
	command, _ := input["command"].(string)
	args, _ := input["args"].([]any)
	return (command == "mcpshka" || command == "/usr/local/bin/mcpshka") && len(args) > 0 && args[0] == "artifact-upload"
}

func uploadReceiptKey(ctx context.Context, name, key string, input map[string]any) string {
	if isArtifactUploadMutation(name, input) {
		return uploadOwner(ctx) + "\x00" + key
	}
	return key
}
func authorizeUploadReceipt(ctx context.Context, m *jobs.Manager, id string) error {
	snapshot, e := m.Get(id)
	if e != nil {
		return e
	}
	if snapshot.Command != "mcpshka" || len(snapshot.Args) == 0 || snapshot.Args[0] != "artifact-upload" {
		return nil
	}
	h := sha256.Sum256([]byte(uploadOwner(ctx)))
	if len(snapshot.Args) != 4 || snapshot.Args[3] != "owner-sha256:"+hex.EncodeToString(h[:]) {
		return errors.New("artifact receipt owner mismatch")
	}
	return nil
}
func validateCachedUpload(ctx context.Context, r *toolRegistry, name string, input, cached map[string]any) error {
	if !isArtifactUploadMutation(name, input) {
		return nil
	}
	if name == "exec_start" {
		id, _ := cached["id"].(string)
		result, e := r.lookupTool("job_output").reader(ctx, map[string]any{"job_id": id, "limit": 4096})
		if e != nil {
			return e
		}
		value, e := object(result)
		if e != nil {
			return e
		}
		text, _ := value["text"].(string)
		if e = json.Unmarshal([]byte(text), &cached); e != nil {
			return e
		}
	}
	id, _ := cached["id"].(string)
	result, e := r.lookupTool("artifact_upload_status").reader(ctx, map[string]any{"id": id})
	if e != nil {
		return e
	}
	current, e := object(result)
	if e != nil {
		return e
	}
	if cached["state"] == "ready" && current["state"] != "ready" {
		return errors.New("cached artifact no longer ready")
	}
	if current["state"] == "cancelled" && cached["state"] != "cancelled" {
		return errors.New("cached artifact was cancelled")
	}
	return nil
}
