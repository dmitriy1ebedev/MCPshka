package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/artifacts"
	"mcpshka/internal/authn"
	"mcpshka/internal/filesystem"
	"os"
	"path/filepath"
)

func registerFilesystemTools(registry *toolRegistry, d *serverDeps) {
	manager := d.manager
	files := d.files
	artifactManager := d.artifactManager
	leases := d.leases
	pipelines := d.pipelines
	guard := d.guard
	idempotencyStore := d.idempotencyStore
	closed := false
	destructive := true
	nonDestructive := false

	addTool(registry, &mcp.Tool{
		Name:        "fs_list",
		Description: "List an allowed directory with bounded recursive depth and entry count. Symlinks are reported but never followed.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSListInput) (*mcp.CallToolResult, filesystem.ListResult, error) {
		out, err := files.List(in.Path, in.Depth, in.MaxEntries)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_read",
		Description: "Read a bounded byte range or tail of an allowed regular file. UTF-8 is returned as text; other bytes are base64. Small files include SHA-256 for safe edits.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSReadInput) (*mcp.CallToolResult, filesystem.ReadResult, error) {
		out, err := files.Read(in.Path, in.Cursor, in.Limit, in.Tail)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_find",
		Description: "Search file names or literal text under an allowed path. Results, file size and traversal are server-bounded; .git, node_modules and vendor are skipped.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSFindInput) (*mcp.CallToolResult, filesystem.FindResult, error) {
		out, err := files.Find(in.Path, in.Pattern, in.Mode, in.MaxResults)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_patch",
		Description: "Atomically replace exact UTF-8 text in an allowed file. Requires the SHA-256 observed by fs_read and an exact replacement count to reject stale or ambiguous writes.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSPatchInput) (*mcp.CallToolResult, filesystem.PatchResult, error) {
		// Bind retry identity to the holder secret without recording the secret
		// itself in durable idempotency metadata, logs or audit.
		holderDigest := sha256.Sum256([]byte(in.LeaseToken))
		payload := struct {
			Path                 string
			OldText              string
			NewText              string
			ExpectedSHA256       string
			ExpectedReplacements int
			LeaseTokenSHA256     string
		}{in.Path, in.OldText, in.NewText, in.ExpectedSHA256, in.ExpectedReplacements, hex.EncodeToString(holderDigest[:])}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "fs_patch", payload, func() (filesystem.PatchResult, error) {
			var out filesystem.PatchResult
			err := manager.WithIdleProject(filepath.Dir(in.Path), func() error {
				apply := func() error {
					var e error
					out, e = files.Patch(in.Path, in.OldText, in.NewText, in.ExpectedSHA256, in.ExpectedReplacements)
					return e
				}
				if in.LeaseToken == "" {
					if e := guard(filepath.Dir(in.Path), ""); e != nil {
						return e
					}
					return apply()
				}
				// A holder token does not override workflow/deployment fencing.
				if e := pipelines.Guard(filepath.Dir(in.Path), ""); e != nil {
					return e
				}
				return leases.WithInteractiveHolder(filepath.Dir(in.Path), in.LeaseToken, apply)
			})
			return out, err
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_stat",
		Description: "Inspect file, directory or symlink metadata without following the final symlink; a missing entry is reported explicitly.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSStatInput) (*mcp.CallToolResult, filesystem.Entry, error) {
		out, err := files.StatPath(in.Path)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_write",
		Description: "Create or SHA-pinned atomic replacement of a regular file within allowed roots; missing parent folders (up to 8) are created. Accepts base64 data up to 64 KiB; refuses symlink destination or stale file. No delete or chmod.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSWriteInput) (*mcp.CallToolResult, filesystem.AtomicWriteResult, error) {
		payload := struct{ Path, ContentBase64, ExpectedSHA256, LeaseTokenSHA256 string }{in.Path, in.ContentBase64, in.ExpectedSHA256, holderTokenDigest(in.LeaseToken)}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "fs_write", payload, func() (filesystem.AtomicWriteResult, error) {
			var result filesystem.AtomicWriteResult
			// A new file may need new folders (.gitverse/workflows): every check
			// runs on the deepest existing folder, and only then are the missing
			// ones created under it (08.11: ChatGPT and Claude got «lstat: no such file»).
			anchor, missing := existingAnchor(filepath.Clean(in.Path))
			err := manager.WithIdleProject(anchor, func() error {
				apply := func() error {
					if len(missing) > 0 {
						if err := files.CanCreateIn(anchor); err != nil {
							return err
						}
					}
					if err := makeMissing(missing); err != nil {
						return err
					}
					var writeErr error
					result, writeErr = files.AtomicWrite(in.Path, in.ContentBase64, in.ExpectedSHA256)
					if writeErr != nil {
						removeMissing(missing)
					}
					return writeErr
				}
				if in.LeaseToken == "" {
					if err := guard(anchor, ""); err != nil {
						return err
					}
					return apply()
				}
				// Same holder path as fs_patch: workflow fencing still applies.
				if err := pipelines.Guard(anchor, ""); err != nil {
					return err
				}
				return leases.WithInteractiveHolder(anchor, in.LeaseToken, apply)
			})
			return result, err
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "artifact_get",
		Description: "Create a short-lived download ticket for an allowed regular file. The file bytes are not returned through MCP context. Use download_path on the authenticated HTTP transport.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ArtifactGetInput) (*mcp.CallToolResult, artifacts.Ticket, error) {
		principal := ""
		if identity, ok := authn.IdentityFromContext(ctx); ok {
			principal = identity.ID
		}
		out, err := artifactManager.CreateFor(in.Path, principal)
		return nil, out, err
	})
}

// holderTokenDigest keeps lease tokens out of idempotency receipts; an empty
// token stays empty so tokenless requests keep their original fingerprint.
func holderTokenDigest(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// existingAnchor returns the deepest existing folder above path and the
// folders below it that must be created (outermost first, at most 8).
func existingAnchor(path string) (string, []string) {
	dir := filepath.Dir(path)
	var missing []string
	for len(missing) <= 8 {
		if _, err := os.Lstat(dir); err == nil || !errors.Is(err, os.ErrNotExist) {
			break
		}
		missing = append([]string{dir}, missing...)
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return dir, missing
}

func makeMissing(dirs []string) error {
	if len(dirs) > 8 {
		return errors.New("fs_write creates at most 8 new folders")
	}
	for i, d := range dirs {
		if err := os.Mkdir(d, 0o755); err != nil {
			removeMissing(dirs[:i])
			return err
		}
	}
	return nil
}

func removeMissing(dirs []string) {
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // only if still empty
	}
}
