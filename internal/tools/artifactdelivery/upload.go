package artifactdelivery

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/artifacts"
	"mcpshka/internal/authn"
	"mcpshka/internal/jobs"
	"mcpshka/internal/tooldef"
)

type ArtifactUploadInput struct {
	ID             string `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	Size           int64  `json:"size,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
	Offset         int64  `json:"offset,omitempty"`
	DataBase64     string `json:"data_base64,omitempty"`
	IdempotencyKey string `json:"idempotency_key"`
}
type ArtifactUploadStatusInput struct {
	ID string `json:"id"`
}

func RunUpload(ctx context.Context, inbox *artifacts.Inbox, m *jobs.Manager, action string, in ArtifactUploadInput) (artifacts.Upload, error) {
	var zero artifacts.Upload
	if action != "status" {
		if _, e := m.Policy().DecideCommand("mcpshka-artifact-upload", nil); e != nil {
			return zero, e
		}
	}
	owner := authn.Owner(ctx)
	switch action {
	case "begin":
		return inbox.Begin(owner, in.IdempotencyKey, in.Name, in.Size, in.SHA256)
	case "status":
		return inbox.Status(owner, in.ID)
	case "chunk":
		if len(in.DataBase64) > base64.StdEncoding.EncodedLen(artifacts.MaxUploadChunk) {
			return zero, errors.New("artifact chunk exceeds 24KiB")
		}
		data, e := base64.StdEncoding.Strict().DecodeString(in.DataBase64)
		if e != nil || base64.StdEncoding.EncodeToString(data) != in.DataBase64 {
			return zero, errors.New("invalid canonical base64 chunk")
		}
		return inbox.Chunk(owner, in.ID, in.Offset, data)
	case "finish":
		return inbox.Finish(owner, in.ID)
	case "cancel":
		return inbox.Cancel(owner, in.ID)
	default:
		return zero, errors.New("artifact-upload action requires begin/chunk/status/finish/cancel")
	}
}
func RegisterUploads(add func(tooldef.Def), m *jobs.Manager, inbox *artifacts.Inbox) {
	closed := false
	add(tooldef.New(&mcp.Tool{Name: "artifact_upload_status", Description: "Probe the authenticated principal's durable artifact inbox entry and confirmed byte offset. No file bytes or automatic import; UNTRUSTED evidence. reconcile_required means probe receipts before resuming.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in ArtifactUploadStatusInput) (*mcp.CallToolResult, artifacts.Upload, error) {
		out, e := inbox.Status(authn.Owner(ctx), in.ID)
		return nil, out, e
	}))
	for _, action := range []string{"begin", "chunk", "finish", "cancel"} {
		add(tooldef.New(&mcp.Tool{Name: "artifact_upload_" + action, Description: "Receive a file through authenticated MCP without URLs, shell or caller-selected destination. begin requires name/size/SHA-256; chunk requires id/offset/canonical base64 (24KiB max); finish verifies full SHA-256 into an UNTRUSTED inbox. 16MiB/file, 64MiB inbox, 24h incomplete TTL; cancellation deletes only incomplete owned blobs. No automatic apply or execution. Requires retry key.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in ArtifactUploadInput) (*mcp.CallToolResult, artifacts.Upload, error) {
			out, e := RunUpload(ctx, inbox, m, action, in)
			return nil, out, e
		}))
	}
}
