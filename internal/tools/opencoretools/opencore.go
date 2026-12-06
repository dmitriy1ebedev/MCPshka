// Package opencoretools publishes the open core (0.19.1, owner 25.11): the
// working MCPshka without the owner's journals and identifiers, on a public
// GitHub repository where its CI runs free. Secrets never were in Git; the
// export only removes private history and replaces addresses (internal/opencore).
package opencoretools

import (
	"context"
	"encoding/json"
	"errors"
	"mcpshka/internal/failure"
	"mcpshka/internal/jobs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/opencore"
	"mcpshka/internal/tooldef"
)

// Root is the canonical checkout the release conveyor publishes from.
var Root = "/root/repos/mcpshka"

const (
	work    = "/var/lib/mcpshka/opencore"
	Worker  = "opencore-publish"
	command = "/usr/local/bin/mcpshka"
)

type PreviewInput struct {
	Commit string `json:"commit,omitempty" jsonschema:"Full 40-hex commit of the canonical repository; default its main."`
}

type PublishInput struct {
	Commit         string `json:"commit,omitempty" jsonschema:"Full 40-hex commit of the canonical main to publish; default main."`
	Version        string `json:"version,omitempty" jsonschema:"Release shown in the public commit title, e.g. 0.19.1."`
	AdminSessionID string `json:"admin_session_id" jsonschema:"Active owner Face ID session."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type Result struct {
	Manifest opencore.Manifest `json:"manifest"`
	Publish  json.RawMessage   `json:"publish,omitempty"`
	Next     string            `json:"next,omitempty"`
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

func resolve(ctx context.Context, commit string) (string, error) {
	if commit == "" {
		out, err := exec.CommandContext(ctx, "git", "-C", Root, "rev-parse", "refs/heads/main").Output()
		if err != nil {
			return "", errors.New("canonical main not readable")
		}
		commit = strings.TrimSpace(string(out))
	}
	if !shaRE.MatchString(commit) {
		return "", errors.New("commit must be a full 40-hex SHA")
	}
	if exec.CommandContext(ctx, "git", "-C", Root, "merge-base", "--is-ancestor", commit, "refs/heads/main").Run() != nil {
		return "", errors.New("only commits already in the canonical main are published")
	}
	return commit, nil
}

// export rebuilds the tree of commit under the service's work folder.
func export(ctx context.Context, parent, commit string) (string, opencore.Manifest, error) {
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", opencore.Manifest{}, err
	}
	scratch, err := os.MkdirTemp(parent, "export-")
	if err != nil {
		return "", opencore.Manifest{}, err
	}
	dest := filepath.Join(scratch, "tree")
	m, err := opencore.Export(ctx, Root, commit, dest, opencore.HostRules(ctx))
	if len(m.Audit.Findings) > 40 {
		m.Audit.Findings, m.Audit.Truncated = m.Audit.Findings[:40], true
	}
	return dest, m, err
}

// Register installs the read-only preview and the Face ID-gated publish.
func Register(add func(tooldef.Def), store *idempotency.Store, requireAdmin func(context.Context, string) error, owner func(context.Context) string, start func(string, []string, string, jobs.StartOptions) (jobs.Snapshot, error), lookup func(string) (jobs.Snapshot, error)) {
	destructive, closed := false, false
	add(tooldef.New(&mcp.Tool{
		Name:        "opencore_preview",
		Description: "Open core dry run: export the canonical commit (default main) without private journals and with the owner's addresses replaced, audit it and report files, excluded paths, tree digest and any blocking finding. Publishes nothing.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in PreviewInput) (*mcp.CallToolResult, Result, error) {
		commit, err := resolve(ctx, in.Commit)
		if err != nil {
			return nil, Result{}, err
		}
		dest, m, err := export(ctx, work, commit)
		cleanExport(dest)
		res := Result{Manifest: m, Next: "opencore_publish with the same commit and an active Face ID session"}
		if err != nil {
			res.Next = "fix the blocking findings in the canonical tree (or the export policy " + opencore.ConfigPath + "), commit, preview again"
		}
		return nil, res, nil
	}))
	add(tooldef.New(&mcp.Tool{
		Name:        "opencore_publish",
		Description: "Queue one bounded open-core publication job for a pinned canonical main commit. Wait with job_wait and read per-site receipts with job_output. The export is audited before any push and public main updates are non-forced.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, IdempotentHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in PublishInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" || len(in.IdempotencyKey) > 180 || !validVersion(in.Version) {
			return nil, jobs.Snapshot{}, failure.Rejected("OPENCORE_INPUT", "opencore_publish", "valid retry key and release version required", nil)
		}
		if err := requireAdmin(ctx, in.AdminSessionID); err != nil {
			return nil, jobs.Snapshot{}, failure.RejectedAs(failure.AuthRequired, "OPENCORE_ADMIN_REQUIRED", "opencore_publish", "Face ID authorization refused before queueing", err)
		}
		if prior, err := store.Lookup(in.IdempotencyKey); err == nil && prior.Operation == "opencore_publish" {
			return nil, jobs.Snapshot{}, failure.NewHold(failure.FencedUnknown, "OPENCORE_LEGACY_RECEIPT", "opencore_publish", "reconcile the public refs of the prior synchronous publication", nil)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, jobs.Snapshot{}, err
		}
		actor := owner(ctx)
		key := actor + "\x00" + in.IdempotencyKey
		id := jobs.PublicationID(actor, in.IdempotencyKey)
		if receipt, err := store.Lookup(key); err == nil && receipt.Operation == "opencore_publish" && receipt.State == idempotency.Pending {
			fp, fpErr := idempotency.Fingerprint(receipt.Operation, in)
			if fpErr == nil && fp == receipt.Fingerprint {
				if job, lookupErr := lookup(id); lookupErr == nil && job.Command == command && len(job.Args) == 3 && job.Args[0] == Worker {
					if err := store.Complete(key, receipt.Operation, fp, job); err == nil {
						return nil, job, nil
					}
				}
			}
		}
		out, err := idempotency.Run(store, key, "opencore_publish", in, func() (jobs.Snapshot, error) {
			commit, err := resolve(ctx, in.Commit)
			if err != nil {
				return jobs.Snapshot{}, failure.Rejected("OPENCORE_SOURCE_UNVERIFIED", "opencore_publish", "canonical publication source unverified", err)
			}
			job, err := start(command, []string{Worker, commit, in.Version}, Root, jobs.StartOptions{
				ReservedID: id, Timeout: 10 * time.Minute, CPUTimeLimit: 3 * time.Minute, MemoryLimitBytes: 256 << 20,
				ProcessLimit: 64, OutputLimitBytes: 64 << 10, LowPriority: true, PrivateTemp: true,
			})
			if jobs.IsLaunchRejected(err) {
				err = failure.Rejected("OPENCORE_JOB_REJECTED", "opencore_publish", "publication worker was not started", err)
			} else if err != nil {
				e := failure.NewHold(failure.FencedUnknown, "OPENCORE_ADMISSION_UNVERIFIED", "opencore_publish", "observe the reserved publication job", nil)
				e.NextSafeAction = failure.Action{Tool: "job_status", Arguments: map[string]any{"job_id": id}}
				err = e
			}
			return job, err
		})
		return nil, out, err
	}))
}

var versionRE = regexp.MustCompile("^[0-9][0-9A-Za-z.+-]{0,63}$")

func validVersion(version string) bool { return version == "" || versionRE.MatchString(version) }

func cleanExport(dest string) {
	if dest != "" {
		_ = os.RemoveAll(filepath.Dir(dest))
	}
}

// Run uses the regular job worker's lifetime. Each target gets the same pin.
func Run(ctx context.Context, commit, version string) (Result, error) {
	if !shaRE.MatchString(commit) || !validVersion(version) {
		return Result{}, errors.New("invalid pinned publication")
	}
	if _, err := resolve(ctx, commit); err != nil {
		return Result{}, err
	}
	dest, manifest, err := export(ctx, os.TempDir(), commit)
	defer cleanExport(dest)
	res := Result{Manifest: manifest}
	// Target authentication paths are worker inputs only.
	res.Manifest.Targets = nil
	if err != nil {
		return res, err
	}
	all := make([]json.RawMessage, 0, len(manifest.Targets))
	var failed []string
	uncertain := false
	for _, target := range manifest.Targets {
		publish := opencore.Publish{Tree: dest, Commit: commit, Digest: manifest.Digest, Version: version, Target: target,
			GitDir: filepath.Join(filepath.Dir(dest), "publish-"+target.Site+".git")}
		raw, err := publish.Run(ctx)
		all = append(all, raw)
		if err != nil {
			failed = append(failed, target.Site)
			uncertain = uncertain || errors.Is(err, opencore.ErrEffectUnverified)
		}
	}
	res.Publish, _ = json.Marshal(all)
	if uncertain {
		return res, opencore.ErrEffectUnverified
	}
	if len(failed) != 0 {
		return res, errors.New("publication unverified on: " + strings.Join(failed, ", ") + "; inspect per-site receipts")
	}
	return res, nil
}
