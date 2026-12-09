package effectreconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"mcpshka/internal/dockerops"
	"mcpshka/internal/gitops"
	"mcpshka/internal/gitprovider"
	"mcpshka/internal/systemdsvc"
)

func Marker(owner, key string) string {
	digest := sha256.Sum256([]byte(owner + "\x00" + key))
	return hex.EncodeToString(digest[:16])
}

func CommitMarker(owner, key string) string { return "mcpshka-" + Marker(owner, key) }

func DockerGeneration(s dockerops.Status) string { return s.StartedAt }

func ServiceGeneration(s systemdsvc.Status) string {
	if s.InvocationID != "" && s.InvocationID != strings.Repeat("0", 32) {
		return s.InvocationID
	}
	return ""
}

func hostObservation(in Intent, running, stopped bool, generation string, output any) Observation {
	action := in.Target.Action
	proof := map[string]any{"target": in.Target.Name, "action": action, "generation": generation}
	switch {
	case action == "start" && running, action == "stop" && stopped,
		action == "restart" && running && in.Before != "" && generation != "" && in.Before != generation:
		return Observation{Output: output, Proof: proof}
	case (running || stopped) && in.Before == generation:
		proof["state"] = "unchanged"
		return Observation{Absent: true, Proof: proof}
	default:
		return Observation{}
	}
}

func DockerProbe(service *dockerops.Service) Observe {
	return func(ctx context.Context, in Intent) (Observation, error) {
		s, err := service.Status(ctx, in.Target.Name)
		if err != nil {
			return Observation{}, err
		}
		return hostObservation(in, s.Running && s.Status == "running" && !s.Restarting, !s.Running && (s.Status == "exited" || s.Status == "created"),
			DockerGeneration(s), s), nil
	}
}

func SystemdProbe(service *systemdsvc.Service) Observe {
	return func(ctx context.Context, in Intent) (Observation, error) {
		s, err := service.Status(ctx, in.Target.Name)
		if err != nil {
			return Observation{}, err
		}
		if s.LoadState != "loaded" || s.Result != "" && s.Result != "success" {
			return Observation{}, nil
		}
		return hostObservation(in, s.ActiveState == "active", s.ActiveState == "inactive", ServiceGeneration(s), s), nil
	}
}

func ProviderProbe(get func(context.Context, string, string) (gitprovider.Repository, error)) Observe {
	return func(ctx context.Context, in Intent) (Observation, error) {
		t := in.Target
		r, err := get(ctx, t.Namespace, t.Name)
		var response *gitprovider.HTTPError
		if errors.As(err, &response) && response.Status == http.StatusNotFound {
			return Observation{Absent: true, Proof: map[string]any{"provider": t.Provider, "repository": t.Namespace + "/" + t.Name, "http_status": 404}}, nil
		}
		if err != nil {
			return Observation{}, err
		}
		if !strings.EqualFold(r.FullName, t.Namespace+"/"+t.Name) || r.Private != t.Private ||
			(t.Kind == "provider-fork" && (!r.Fork || r.Parent == nil || !strings.EqualFold(r.Parent.FullName, t.Parent))) {
			return Observation{}, nil
		}
		out := map[string]any{"action": t.Action, "provider": t.Provider, "state": "RECONCILED",
			"result": gitprovider.Result{Provider: gitprovider.Site(t.Provider), State: "RECONCILED", Reconciled: true, Repository: r}}
		return Observation{Output: out, Proof: map[string]any{"provider": t.Provider, "repository": r.FullName}}, nil
	}
}

func ReleaseProbe(get func(context.Context, string, string, string) (gitprovider.ReleaseInfo, error)) Observe {
	return func(ctx context.Context, in Intent) (Observation, error) {
		t := in.Target
		out, err := get(ctx, t.Namespace, t.Name, t.Tag)
		if err != nil {
			return Observation{}, err
		}
		proof := map[string]any{"provider": t.Provider, "repository": t.Namespace + "/" + t.Name, "tag": t.Tag}
		if out.Tag != t.Tag {
			return Observation{}, nil
		}
		if out.State == "PUBLISHED" && out.Commit == t.Commit && out.ContentHash == t.ContentHash {
			proof["commit"] = out.Commit
			return Observation{Output: map[string]any{"action": t.Action, "provider": t.Provider, "state": "PUBLISHED", "result": out}, Proof: proof}, nil
		}
		return Observation{Absent: out.State == "ABSENT" || (out.State == "TAG_ONLY" && out.Commit == t.Commit), Proof: proof}, nil
	}
}

// Resource uses the same allowlisted read clients as the original handlers.
func Resource(ctx context.Context, in Intent) (Observation, error) {
	switch t := in.Target; t.Kind {
	case "git-ref":
		return CommitProbe(ctx, in)
	case "docker":
		return DockerProbe(dockerops.NewFromEnvironment())(ctx, in)
	case "systemd":
		return SystemdProbe(systemdsvc.NewFromEnvironment())(ctx, in)
	case "provider-release":
		client, err := gitprovider.New(gitprovider.Site(t.Provider))
		if err != nil {
			return Observation{}, err
		}
		return ReleaseProbe(client.Release)(ctx, in)
	case "provider-create", "provider-fork":
		client, err := gitprovider.New(gitprovider.Site(t.Provider))
		if err != nil {
			return Observation{}, err
		}
		return ProviderProbe(client.Get)(ctx, in)
	default:
		return Observation{}, errors.New("no effect observer for " + strconv.Quote(t.Kind))
	}
}

func CommitProbe(ctx context.Context, in Intent) (Observation, error) {
	result, absent, err := gitops.ObserveCommit(ctx, in.Target.Name, in.Target.Action, in.Before)
	if err != nil {
		return Observation{}, err
	}
	if result.Commit != "" {
		return Observation{Output: result, Proof: map[string]any{"commit": result.Commit, "source": "git_reflog"}}, nil
	}
	return Observation{Absent: absent, Proof: map[string]any{"source": "git_reflog", "head": in.Before}}, nil
}
