package releaseops

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/releaseprep"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/adminops"
	"mcpshka/internal/tools/integration"
)

const Root = "/root/repos/mcpshka"

type ReleaseLocalInput struct {
	Version        string `json:"version"`
	CurrentVersion string `json:"current_version"`
	SourceDigest   string `json:"source_digest" jsonschema:"manifest.source.release_digest from release_build_prepare."`
	BuildPermit    string `json:"build_permit" jsonschema:"permit_id from release_build_prepare."`
	LaunchID       string `json:"launch_id" jsonschema:"launch_id from release_build_prepare."`
	TestPermit     string `json:"test_permit" jsonschema:"Fenced successful module or GitVerse test permit of the same commit."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"A new key per call (each call is one step)."`
}

func Register(add func(tooldef.Def)) {
	closed := false
	add(tooldef.New(&mcp.Tool{Name: "release_local", Description: "Prepare a paired candidate from a sealed local build without GitHub, one step per call: launch the release_build_prepare permit, wait (BUILD_RUNNING), fence it, then fetch the root-sealed receipt and both images and stage candidate, broker, plan, receipt and coordinated manifest in bin/ (STAGED, prepared metadata). Use a new idempotency_key per call. No installation. Once BUILD_FENCING has passed, release_apply can install directly (it re-hashes the images itself); COLLECTING reports progress and next_action. Otherwise promote the STAGED candidate with project_deploy.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in ReleaseLocalInput) (*mcp.CallToolResult, releaseprep.LocalProgress, error) {
		raw, err := json.Marshal(releaseprep.LocalRequest{Source: "local", Version: in.Version, CurrentVersion: in.CurrentVersion, SourceDigest: in.SourceDigest, BuildPermit: in.BuildPermit, LaunchID: in.LaunchID, TestPermit: in.TestPermit})
		if err != nil {
			return nil, releaseprep.LocalProgress{}, err
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		out, err := releaseprep.StepLocal(ctx, raw)
		return nil, out, err
	}))
	add(tooldef.New(&mcp.Tool{Name: "release_build_prepare", Description: "Seal an offline paired ARM64 build from an immutable commit under the active Face ID administrative session. Preparation waits in the host heavy-task queue under load; QUEUED includes reason and position. Does not launch or deploy. Poll with the same arguments and idempotency key until SEALED; pass permit_id, launch_id and manifest.source.release_digest to release_local with the fenced successful gitverse/module test permit of the same commit.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseBuildPrepareInput) (*mcp.CallToolResult, map[string]any, error) {
		owner, e := adminops.Owner(ctx)
		if e != nil {
			return nil, nil, e
		}
		if in.Attempt < 0 || in.Attempt > 9 {
			return nil, nil, errors.New("release build attempt must be 1-9")
		}
		args := []string{"release-build-prepare", in.SessionID, owner, in.Path, in.Commit}
		if in.Attempt > 1 {
			args = append(args, strconv.Itoa(in.Attempt))
		}
		out, e := adminops.Run[map[string]any](ctx, args...)
		return nil, out, e
	}))
}

type ReleaseBuildPrepareInput = integration.ReleaseBuildPrepareInput
