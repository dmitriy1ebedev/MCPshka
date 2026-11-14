package projectrelease

import (
	"errors"
	"regexp"
	"strings"

	"mcpshka/internal/pipeline"
)

var artifactRef = regexp.MustCompile(`\{artifact:([^{}]*)\}`)

// ExpandArtifacts substitutes only recipe-authored artifact references, before captured values.
func ExpandArtifacts(repo, head, arg string) (string, error) {
	var failure error
	out := artifactRef.ReplaceAllStringFunc(arg, func(ref string) string {
		path, _, err := pipeline.ResolveArtifactAt(repo, head, ref[len("{artifact:"):len(ref)-1])
		if err != nil {
			failure = err
		}
		return path
	})
	if failure != nil {
		return "", failure
	}
	if strings.Contains(out, "{artifact:") {
		return "", errors.New("malformed artifact reference")
	}
	return out, nil
}
