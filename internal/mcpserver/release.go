package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/releaseprep"
)

const releaseRoot = "/root/repos/mcpshka"
const releaseRunner = releaseRoot + "/packaging/native/release-artifact.py"

type ReleasePrepareInput struct {
	ArtifactURL    string         `json:"artifact_url"`
	ArtifactPath   string         `json:"artifact_path,omitempty"`
	Version        string         `json:"version"`
	CurrentVersion string         `json:"current_version"`
	SourceDigest   string         `json:"source_digest"`
	Receipt        map[string]any `json:"receipt"`
	IdempotencyKey string         `json:"idempotency_key"`
}
type ReleaseStatusInput struct {
	JobID string `json:"job_id"`
}
type ReleaseStatus struct {
	JobID    string         `json:"job_id"`
	State    jobs.State     `json:"state"`
	ExitCode *int           `json:"exit_code,omitempty"`
	Error    string         `json:"error,omitempty"`
	Prepared map[string]any `json:"prepared,omitempty"`
	Trust    string         `json:"trust"`
}

func releaseJobInput(in ReleasePrepareInput) ([]string, jobs.StartOptions, error) {
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return nil, jobs.StartOptions{}, errors.New("release_prepare requires retry key")
	}
	if (in.ArtifactURL == "") == (in.ArtifactPath == "") {
		return nil, jobs.StartOptions{}, errors.New("exactly one release artifact source required")
	}
	env := map[string]string{"GOMAXPROCS": "1", "GOMEMLIMIT": "160MiB"}
	if in.ArtifactURL != "" {
		u, e := url.Parse(in.ArtifactURL)
		if e != nil || len(in.ArtifactURL) > 8192 || strings.ContainsAny(in.ArtifactURL, "\r\n\t ") || u.Scheme != "https" || u.User != nil || u.Fragment != "" || !strings.HasSuffix(u.Hostname(), ".oaiusercontent.com") || (u.Port() != "" && u.Port() != "443") {
			return nil, jobs.StartOptions{}, errors.New("release artifact URL rejected")
		}
		env["MCPSHKA_RELEASE_URL"] = in.ArtifactURL
	} else {
		const prefix = "/var/lib/mcpshka/artifact-inbox/"
		name := strings.TrimPrefix(in.ArtifactPath, prefix)
		if !strings.HasPrefix(in.ArtifactPath, prefix) || len(name) != 37 || !strings.HasSuffix(name, ".blob") {
			return nil, jobs.StartOptions{}, errors.New("release artifact inbox path rejected")
		}
		for _, c := range name[:32] {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return nil, jobs.StartOptions{}, errors.New("release artifact inbox ID rejected")
			}
		}
		env["MCPSHKA_RELEASE_FILE"] = in.ArtifactPath
	}
	payload := map[string]any{"version": in.Version, "current_version": in.CurrentVersion, "source_digest": in.SourceDigest, "receipt": in.Receipt}
	raw, e := json.Marshal(payload)
	if e != nil || len(raw) > 8192 {
		return nil, jobs.StartOptions{}, errors.New("invalid bounded release metadata")
	}
	return []string{"release-artifact", string(raw)}, jobs.StartOptions{
		Timeout: 120 * time.Second, OutputLimitBytes: 8192, MemoryLimitBytes: 256 << 20,
		CPUTimeLimit: 60 * time.Second, CPUQuotaPercent: 100, ProcessLimit: 8, PrivateTemp: true,
		Env: env,
	}, nil
}
func startRelease(m *jobs.Manager, store *idempotency.Store, in ReleasePrepareInput) (jobs.Snapshot, error) {
	args, opts, e := releaseJobInput(in)
	if e != nil {
		return jobs.Snapshot{}, e
	}
	return runIdempotent(store, in.IdempotencyKey, "release_prepare", in, func() (jobs.Snapshot, error) {
		return m.StartWithOptions(releaseprep.Command, args, releaseRoot, opts)
	})
}
func readRelease(m *jobs.Manager, id string) (ReleaseStatus, error) {
	s, e := m.Get(id)
	if e != nil {
		return ReleaseStatus{}, e
	}
	legacy := filepath.Base(s.Command) == "python3" && len(s.Args) == 3 && s.Args[0] == "-I" && s.Args[1] == releaseRunner
	native := s.Command == releaseprep.Command && len(s.Args) == 2 && s.Args[0] == "release-artifact"
	if !legacy && !native {
		return ReleaseStatus{}, errors.New("job is not release preparation")
	}
	out := ReleaseStatus{JobID: id, State: s.State, ExitCode: s.ExitCode, Error: s.Error, Trust: "UNTRUSTED"}
	if s.ExitCode != nil && *s.ExitCode == 0 {
		raw, e := m.Read(id, "stdout", 0, 8192)
		if e != nil {
			return out, e
		}
		if raw.Truncated || json.Unmarshal([]byte(raw.Text), &out.Prepared) != nil || out.Prepared["schema"] != "mcpshka.release-prepared/v1" {
			return out, errors.New("release result missing or invalid; reconcile candidate")
		}
	} else if s.ExitCode != nil {
		out.Error = "preparation failed; inspect bounded job output and candidate; do not replay UNKNOWN"
	}
	return out, nil
}
func registerReleases(r *toolRegistry, m *jobs.Manager, store *idempotency.Store) {
	closed := false
	addTool(r, &mcp.Tool{Name: "release_prepare", Description: "Prepare a source/digest-pinned GitHub ARM64 artifact as one bounded unprivileged job. artifact_url is a short-lived oaiusercontent HTTPS download; receipt is operator-verified CI evidence for all five suites. URL is environment-only, never job arguments. No installation or candidate execution. Probe release_status before retry; promote separately through project_deploy.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in ReleasePrepareInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, jobs.Snapshot{}, errors.New("release_prepare requires retry key")
		}
		in.IdempotencyKey = uploadOwner(ctx) + "\x00" + in.IdempotencyKey
		out, e := startRelease(m, store, in)
		return nil, out, e
	})
	addTool(r, &mcp.Tool{Name: "release_status", Description: "Return one compact native preparation job state and validated bounded final metadata. UNTRUSTED evidence; no deployment authorization or replay.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in ReleaseStatusInput) (*mcp.CallToolResult, ReleaseStatus, error) {
		out, e := readRelease(m, in.JobID)
		return nil, out, e
	})
}
func releasePrepareCompat(ctx context.Context, m *jobs.Manager, store *idempotency.Store, in ExecStartInput) (jobs.Snapshot, error) {
	if len(in.Args) != 2 || len(in.Args[1]) > 16384 || len(in.Env) != 0 || in.ApprovalToken != "" || in.PlanHash != "" {
		return jobs.Snapshot{}, errors.New("release-prepare requires JSON and no execution overrides")
	}
	if _, e := m.Policy().CheckWorkdir(in.Workdir); e != nil {
		return jobs.Snapshot{}, e
	}
	var input ReleasePrepareInput
	if e := json.Unmarshal([]byte(in.Args[1]), &input); e != nil {
		return jobs.Snapshot{}, errors.New("invalid release JSON")
	}
	if input.IdempotencyKey != "" && input.IdempotencyKey != in.IdempotencyKey {
		return jobs.Snapshot{}, errors.New("release retry key mismatch")
	}
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return jobs.Snapshot{}, errors.New("release_prepare requires retry key")
	}
	input.IdempotencyKey = uploadOwner(ctx) + "\x00" + in.IdempotencyKey
	return startRelease(m, store, input)
}
