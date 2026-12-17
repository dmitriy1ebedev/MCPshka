// Package storagetools resolves the source of a storage operation and hands
// it to the root broker; the MCP registration stays in mcpserver.
package storagetools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"mcpshka/internal/artifacts"
	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/officedocs"
	"mcpshka/internal/policy"
	"mcpshka/internal/storagefabric"
)

type Input struct {
	Provider       string   `json:"provider,omitempty"`
	Path           string   `json:"path,omitempty"`
	Destination    string   `json:"destination,omitempty"`
	ArtifactID     string   `json:"artifact_id,omitempty"`
	Document       string   `json:"document,omitempty" jsonschema:"storage_upload: output.path of a doc_edit run, uploaded instead of an artifact_id."`
	File           string   `json:"file,omitempty" jsonschema:"storage_upload: a file inside the allowed roots (a project build output, e.g. /root/repos/<project>/out/V85.shortcut), up to 16 MiB; sealed server-side with its SHA-256, no base64 through the chat. Needs idempotency_key."`
	ID             string   `json:"id,omitempty"`
	Repositories   []string `json:"repositories,omitempty"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
}

// Call runs one storage action through the root broker.
func Call(ctx context.Context, inbox *artifacts.Inbox, pol *policy.Policy, action string, in Input) (storagefabric.Result, error) {
	owner := authn.Owner(ctx)
	r := storagefabric.Request{Action: action, Provider: in.Provider, Path: in.Path, Destination: in.Destination, ID: in.ID, Key: in.IdempotencyKey, Repositories: in.Repositories, Owner: owner}
	if action == "upload" {
		var err error
		if r.ArtifactPath, r.ArtifactSHA256, r.ArtifactSize, err = source(inbox, pol, owner, in); err != nil {
			return storagefabric.Result{}, err
		}
	}
	raw, e := json.Marshal(r)
	if e != nil || len(raw) > 4096 {
		return storagefabric.Result{}, errors.New("storage input budget exceeded")
	}
	response, e := brokerclient.Run(ctx, "storage", string(raw))
	if e != nil {
		return storagefabric.Result{}, e
	}
	var out storagefabric.Result
	e = json.Unmarshal(response, &out)
	return out, e
}

// source is exactly one of document, file or artifact_id, as a sealed path
// the broker accepts (a doc_edit output or a ready inbox blob).
func source(inbox *artifacts.Inbox, pol *policy.Policy, owner string, in Input) (string, string, int64, error) {
	set := 0
	for _, v := range []string{in.Document, in.File, in.ArtifactID} {
		if v != "" {
			set++
		}
	}
	if set != 1 {
		return "", "", 0, errors.New("INVALID_ARGUMENT: storage_upload takes exactly one of file, artifact_id or document")
	}
	if in.Document != "" {
		sum, size, e := officedocs.Result(in.Document)
		return in.Document, sum, size, e
	}
	artifact, e := inbox.Status(owner, in.ArtifactID)
	if in.File != "" {
		artifact, e = importFile(inbox, pol, owner, in.IdempotencyKey, in.File)
	}
	if e != nil {
		return "", "", 0, e
	}
	if artifact.State != "ready" {
		return "", "", 0, errors.New("ready owned artifact required")
	}
	return artifact.Path, artifact.SHA256, artifact.Size, nil
}

// importFile seals an allowed local file into the owner's inbox (MCP-280).
func importFile(inbox *artifacts.Inbox, pol *policy.Policy, owner, key, path string) (artifacts.Upload, error) {
	if key == "" {
		return artifacts.Upload{}, errors.New("INVALID_ARGUMENT: storage_upload file needs idempotency_key")
	}
	real, err := pol.ResolveExisting(path)
	if err != nil {
		return artifacts.Upload{}, err
	}
	f, err := os.OpenFile(real, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return artifacts.Upload{}, err
	}
	defer f.Close()
	return inbox.ImportFile(owner, "storage-file:"+key, filepath.Base(real), f)
}
