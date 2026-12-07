package fstools

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/filesystem"
	"mcpshka/internal/tooldef"
	"path/filepath"
)

type MoveInput struct {
	Source         string `json:"source"`
	Destination    string `json:"destination"`
	Overwrite      bool   `json:"overwrite,omitempty"`
	LeaseToken     string `json:"lease_token,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}
type CopyInput struct {
	Source         string `json:"source" jsonschema:"Regular file inside the allowed roots."`
	Destination    string `json:"destination" jsonschema:"File path inside the allowed roots; missing parents (up to 8) are created."`
	ExpectedSHA256 string `json:"expected_sha256,omitempty" jsonschema:"SHA-256 of an existing destination to replace; omit to create."`
	LeaseToken     string `json:"lease_token,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}
type MkdirInput struct {
	Path           string `json:"path"`
	LeaseToken     string `json:"lease_token,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

func (d Deps) withWrite(ctx context.Context, paths []string, token string, apply func(string) error) error {
	for i, path := range paths {
		paths[i], _ = filesystem.ExistingAnchor(filepath.Clean(path))
	}
	return d.Write(ctx, paths, token, apply)
}

func (d Deps) writeFile(ctx context.Context, path, token string, apply func(string) (filesystem.AtomicWriteResult, error)) (out filesystem.AtomicWriteResult, err error) {
	anchor, missing := filesystem.ExistingAnchor(filepath.Clean(path))
	err = d.Write(ctx, []string{anchor}, token, func(token string) error {
		if len(missing) > 0 {
			if err := d.Files.CanCreateIn(anchor); err != nil {
				return err
			}
		}
		if err := filesystem.MakeMissing(missing); err != nil {
			return err
		}
		var err error
		out, err = apply(token)
		if err != nil {
			filesystem.RemoveMissing(missing)
		}
		return err
	})
	return out, err
}

func registerOperations(add func(tooldef.Def), d Deps) {
	closed := false
	add(tooldef.New(&mcp.Tool{Name: "fs_move", Description: "Rename or move an allowed file or directory atomically. Refuses overwrite by default, symlink endpoints and allowed roots; no cross-device copy. Both paths require idle-project and lease admission.", Annotations: &mcp.ToolAnnotations{OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in MoveInput) (*mcp.CallToolResult, filesystem.Entry, error) {
		var out filesystem.Entry
		err := d.withWrite(ctx, []string{in.Source, in.Destination}, in.LeaseToken, func(string) error {
			var err error
			out, err = d.Files.Move(in.Source, in.Destination, in.Overwrite)
			return err
		})
		return nil, out, err
	}))
	add(tooldef.New(&mcp.Tool{Name: "fs_copy", Description: "Copy one regular file (binary too, up to 4 MiB) inside the allowed roots on the server — between worktrees or into a project — and return its SHA-256; no base64 through the chat. Creates the destination, or replaces it with expected_sha256; same lease and idle-project rules as fs_write. No directories or symlinks.", Annotations: &mcp.ToolAnnotations{OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in CopyInput) (*mcp.CallToolResult, filesystem.AtomicWriteResult, error) {
		out, err := d.writeFile(ctx, in.Destination, in.LeaseToken, func(token string) (filesystem.AtomicWriteResult, error) {
			result, err := d.Files.CopyFile(in.Source, in.Destination, in.ExpectedSHA256)
			if err == nil && d.Leases != nil {
				d.Leases.NoteWrite(in.Destination, token, result.NewSHA256)
			}
			return result, err
		})
		return nil, out, err
	}))
	add(tooldef.New(&mcp.Tool{Name: "fs_mkdir", Description: "Create an allowed directory and up to eight missing parents, like mkdir -p, under the same write and lease policies as fs_write.", Annotations: &mcp.ToolAnnotations{OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in MkdirInput) (*mcp.CallToolResult, filesystem.Entry, error) {
		var out filesystem.Entry
		err := d.withWrite(ctx, []string{filepath.Join(in.Path, ".probe")}, in.LeaseToken, func(string) error {
			var err error
			out, err = d.Files.Mkdir(in.Path)
			return err
		})
		return nil, out, err
	}))
}
