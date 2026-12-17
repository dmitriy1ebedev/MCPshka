package projectrelease

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"mcpshka/internal/ciartifact"
	"mcpshka/internal/localartifact"
	"mcpshka/internal/pipeline"
)

var artifactRef = regexp.MustCompile(`\{(artifact|artifact_sha256):([^{}]*)\}`)

// Artifact sources reported by one expanded step.
const (
	SourceCI    = "verified-ci"
	SourceLocal = "h96-admitted-local"
)

// ExpandArtifacts substitutes only recipe-authored verified artifact paths and
// digests, before captured values. A digest never grants execution authority.
// External-only projects use ExpandArtifactsFrom with the owner's fallback.
func ExpandArtifacts(repo, head, arg string) (string, error) {
	out, _, err := ExpandArtifactsFrom(repo, head, arg, false)
	return out, err
}

// ExpandArtifactsFrom additionally accepts, only when allowLocal is set, the
// sealed local ARM64 artifact the owner admitted for this commit. The verified
// CI artifact always wins; a present but invalid CI artifact never falls back.
func ExpandArtifactsFrom(repo, head, arg string, allowLocal bool) (string, string, error) {
	var failure error
	source := ""
	out := artifactRef.ReplaceAllStringFunc(arg, func(ref string) string {
		parts := artifactRef.FindStringSubmatch(ref)
		kind, rel := parts[1], parts[2]
		var path, digest string
		var err error
		if strings.HasPrefix(rel, "out/distributed/") {
			path, digest, err = ciartifact.Resolve(repo, head, rel)
			if err != nil && allowLocal && (errors.Is(err, ciartifact.ErrStoreUnavailable) || errors.Is(err, ciartifact.ErrManifestUnavailable)) {
				path, digest, err = localartifact.Resolve(repo, head, rel)
				if err == nil {
					source = SourceLocal
				}
			}
		} else {
			path, digest, err = pipeline.ResolveArtifactAt(repo, head, rel)
		}
		if err != nil {
			failure = err
		}
		if kind == "artifact_sha256" {
			return digest
		}
		return path
	})
	if failure != nil {
		return "", "", failure
	}
	if strings.Contains(out, "{artifact:") || strings.Contains(out, "{artifact_sha256:") {
		return "", "", errors.New("malformed artifact reference")
	}
	return out, source, nil
}

// externalRecipe keeps the external-only contract: installation consumes
// sealed artifacts, never a host build. The owner's H96 fallback
// (local_artifact) changes only where the sealed artifact came from.
func externalRecipe(recipe Recipe) error {
	hasArtifact := false
	for _, step := range recipe.Steps {
		if len(step.Argv) == 0 {
			return errors.New("empty external install step")
		}
		switch filepath.Base(step.Argv[0]) {
		case "go", "make", "gcc", "cc", "npm", "npx", "cargo", "python", "python3", "sh", "bash":
			return errors.New("external-only CI profile refuses host build/test interpreters; install verified CI artifacts")
		}
		for _, arg := range step.Argv {
			if strings.Contains(arg, "{artifact:out/distributed/") {
				hasArtifact = true
			}
		}
	}
	if !hasArtifact {
		return errors.New("external-only CI profile requires {artifact:out/distributed/...}: run forge_ci provider=distributed, or, when no live CI provider exists, project_build path=<project> local=true then project_release local_artifact=true")
	}
	return nil
}
