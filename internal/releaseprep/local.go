package releaseprep

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"mcpshka/internal/brokerclient"
)

const LocalSchema = "mcpshka.operator-verified-local/v1"

type TestEvidence struct {
	Kind       string            `json:"kind"`
	ID         string            `json:"id"`
	Tree       string            `json:"tree"`
	Conclusion string            `json:"conclusion"`
	Suites     map[string]string `json:"suites"`
}
type LocalReceipt struct {
	Schema         string       `json:"schema"`
	Provider       string       `json:"provider"`
	Repository     string       `json:"repository"`
	SourceSHA      string       `json:"source_sha"`
	HeadSHA        string       `json:"head_sha"`
	Tree           string       `json:"tree"`
	SourceDigest   string       `json:"source_digest"`
	BuildPermit    string       `json:"build_permit"`
	BuildEnvDigest string       `json:"build_env_digest"`
	BinarySHA      string       `json:"binary_sha256"`
	BrokerSHA      string       `json:"broker_binary_sha256"`
	TestEvidence   TestEvidence `json:"test_evidence"`
}

func ParseLocalReceipt(raw []byte) (LocalReceipt, error) {
	var r LocalReceipt
	if len(raw) > 8192 || strict(raw, &r) != nil {
		return r, errInvalid
	}
	if r.Schema != LocalSchema || r.Provider != "h96-local" || r.Repository != "dmitriy1ebedev/mcpshka" || !digest(r.SourceSHA, 40) || r.HeadSHA != r.SourceSHA || !digest(r.Tree, 40) || !digest(r.SourceDigest, 64) || !digest(r.BuildPermit, 32) || !digest(r.BuildEnvDigest, 64) || !digest(r.BinarySHA, 64) || !digest(r.BrokerSHA, 64) {
		return r, errInvalid
	}
	ev := r.TestEvidence
	if !digest(ev.ID, 32) || ev.Tree != r.Tree || ev.Conclusion != "success" {
		return r, errInvalid
	}
	suites := []string{"module"}
	switch ev.Kind {
	case "module":
	case "gitverse":
		suites = []string{"release-suite", "snapshot-contracts"}
	default:
		return r, errInvalid
	}
	if len(ev.Suites) != len(suites) {
		return r, errInvalid
	}
	for _, s := range suites {
		if ev.Suites[s] != "success" {
			return r, errInvalid
		}
	}
	return r, nil
}

type LocalRequest struct {
	Source         string `json:"source"`
	Version        string `json:"version"`
	CurrentVersion string `json:"current_version"`
	SourceDigest   string `json:"source_digest"`
	BuildPermit    string `json:"build_permit"`
	LaunchID       string `json:"launch_id"`
	TestPermit     string `json:"test_permit"`
}

func ParseLocalRequest(raw []byte) (LocalRequest, error) {
	var r LocalRequest
	if len(raw) > 8192 || strict(raw, &r) != nil || r.Source != "local" || !versionPattern.MatchString(r.Version) || !versionPattern.MatchString(r.CurrentVersion) || r.Version == r.CurrentVersion || !digest(r.SourceDigest, 64) || !digest(r.BuildPermit, 32) || !digest(r.LaunchID, 32) || !digest(r.TestPermit, 32) {
		return r, errInvalid
	}
	return r, nil
}

type localCall func(context.Context, string, ...string) ([]byte, error)

// A lost launch reply remains UNKNOWN. Re-entry probes the same permit and
// never launches it again once intent exists; successful results need fencing.
func awaitLocalBuild(ctx context.Context, r LocalRequest, call localCall) error {
	for {
		raw, err := call(ctx, "executor", "status", r.BuildPermit, r.LaunchID)
		if err != nil {
			return err
		}
		var s struct {
			State  string `json:"state"`
			Source *struct {
				Package       string `json:"package"`
				ReleaseDigest string `json:"release_digest"`
			} `json:"source"`
			Launches []json.RawMessage `json:"launches"`
			Result   *struct {
				State      string `json:"state"`
				ExitCode   int    `json:"exit_code"`
				WaitFailed bool   `json:"wait_failed"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &s) != nil || s.Source == nil || s.Source.Package != "release:paired" || s.Source.ReleaseDigest != r.SourceDigest {
			return errInvalid
		}
		if s.State == "FENCED" {
			if s.Result == nil || s.Result.State != "SUCCEEDED" || s.Result.ExitCode != 0 || s.Result.WaitFailed {
				return errors.New("local build not successful: HOLD")
			}
			return nil
		}
		if s.State != "ACTIVE" {
			return errInvalid
		}
		if len(s.Launches) == 0 {
			if _, err = call(ctx, "executor", "launch", r.BuildPermit, r.LaunchID); err != nil {
				return err
			}
		}
		if s.Result != nil {
			if _, err = call(ctx, "executor", "canary-fence", r.BuildPermit, r.LaunchID); err != nil {
				return err
			}
			continue
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func readLocalImage(ctx context.Context, permit, name, want string, call localCall) ([]byte, error) {
	var data []byte
	for {
		raw, err := call(ctx, "executor", "release-read", permit, name, strconv.Itoa(len(data)))
		if err != nil {
			return nil, err
		}
		var part struct {
			Data []byte `json:"data"`
			EOF  bool   `json:"eof"`
		}
		if json.Unmarshal(raw, &part) != nil || len(part.Data) > 32768 || len(data)+len(part.Data) > maxArchive || (!part.EOF && len(part.Data) == 0) {
			return nil, errInvalid
		}
		data = append(data, part.Data...)
		if part.EOF {
			break
		}
	}
	if sum(data) != want || len(data) < 64 || !bytes.Equal(data[:6], []byte("\x7fELF\x02\x01")) || binary.LittleEndian.Uint16(data[18:20]) != 183 {
		return nil, errInvalid
	}
	return data, nil
}

func RunLocal(ctx context.Context, raw []byte) (map[string]any, error) {
	r, err := ParseLocalRequest(raw)
	if err != nil {
		return nil, err
	}
	return runLocal(ctx, r, production(), brokerclient.Run)
}
func runLocal(ctx context.Context, r LocalRequest, env environment, call localCall) (map[string]any, error) {
	if err := awaitLocalBuild(ctx, r, call); err != nil {
		return nil, err
	}
	return collectAndStage(ctx, r, env, call)
}

// LocalProgress is one step of a local release: the root broker only accepts
// the controller's own PID, so every broker call happens in the MCPshka
// process, one non-blocking step per tool call (release_local).
type LocalProgress struct {
	Stage    string         `json:"stage"`
	Detail   string         `json:"detail,omitempty"`
	Prepared map[string]any `json:"prepared,omitempty"`
}

func StepLocal(ctx context.Context, raw []byte) (LocalProgress, error) {
	r, err := ParseLocalRequest(raw)
	if err != nil {
		return LocalProgress{}, err
	}
	return stepLocal(ctx, r, production(), brokerclient.Run)
}

func stepLocal(ctx context.Context, r LocalRequest, env environment, call localCall) (LocalProgress, error) {
	raw, err := call(ctx, "executor", "status", r.BuildPermit, r.LaunchID)
	if err != nil {
		return LocalProgress{}, err
	}
	var s struct {
		State  string `json:"state"`
		Source *struct {
			Package       string `json:"package"`
			ReleaseDigest string `json:"release_digest"`
		} `json:"source"`
		Launches []json.RawMessage `json:"launches"`
		Result   *struct {
			State      string `json:"state"`
			ExitCode   int    `json:"exit_code"`
			WaitFailed bool   `json:"wait_failed"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &s) != nil || s.Source == nil || s.Source.Package != "release:paired" || s.Source.ReleaseDigest != r.SourceDigest {
		return LocalProgress{}, errInvalid
	}
	switch {
	case s.State == "ACTIVE" && len(s.Launches) == 0:
		if _, err = call(ctx, "executor", "launch", r.BuildPermit, r.LaunchID); err != nil {
			return LocalProgress{}, err
		}
		return LocalProgress{Stage: "BUILD_LAUNCHED", Detail: "sealed paired build started"}, nil
	case s.State == "ACTIVE" && s.Result == nil:
		return LocalProgress{Stage: "BUILD_RUNNING", Detail: "sealed paired build is running"}, nil
	case s.State == "ACTIVE":
		if _, err = call(ctx, "executor", "canary-fence", r.BuildPermit, r.LaunchID); err != nil {
			return LocalProgress{}, err
		}
		return LocalProgress{Stage: "BUILD_FENCING", Detail: "build result recorded; fence requested"}, nil
	case s.State != "FENCED":
		return LocalProgress{}, errInvalid
	case s.Result == nil || s.Result.State != "SUCCEEDED" || s.Result.ExitCode != 0 || s.Result.WaitFailed:
		return LocalProgress{}, errors.New("local build not successful: HOLD")
	}
	// Staging rewrites identical bytes idempotently, so a repeat is a no-op.
	prepared, err := collectAndStage(ctx, r, env, call)
	if err != nil {
		return LocalProgress{}, err
	}
	return LocalProgress{Stage: "STAGED", Detail: "candidate, broker, plan, receipt and coordinated manifest staged", Prepared: prepared}, nil
}

func collectAndStage(ctx context.Context, r LocalRequest, env environment, call localCall) (map[string]any, error) {
	raw, err := call(ctx, "executor", "release-receipt", r.BuildPermit, r.TestPermit)
	if err != nil {
		return nil, err
	}
	c, err := ParseLocalReceipt(raw)
	if err != nil || c.BuildPermit != r.BuildPermit || c.TestEvidence.ID != r.TestPermit || c.SourceDigest != r.SourceDigest {
		return nil, errInvalid
	}
	image, err := readLocalImage(ctx, r.BuildPermit, "controller", c.BinarySHA, call)
	if err != nil {
		return nil, err
	}
	broker, err := readLocalImage(ctx, r.BuildPermit, "broker", c.BrokerSHA, call)
	if err != nil {
		return nil, err
	}
	var receiptMap map[string]any
	if json.Unmarshal(canonical(c), &receiptMap) != nil {
		return nil, errInvalid
	}
	req := request{Version: r.Version, CurrentVersion: r.CurrentVersion, SourceDigest: r.SourceDigest, Receipt: receipt{SourceSHA: c.SourceSHA, Tree: c.Tree, BinarySHA: c.BinarySHA, BrokerSHA: c.BrokerSHA, ArchiveSHA: c.BuildEnvDigest}}
	return stage(image, broker, identity{Schema: "mcpshka.source-identity/v1", SourceDigest: c.SourceDigest}, req, env, canonical(receiptMap))
}
