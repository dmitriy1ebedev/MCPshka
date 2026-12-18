package artifacts

import (
	"context"
	"errors"
	"io"
	"path/filepath"

	"mcpshka/internal/pipeline"
)

// ResolvePublicationInputs is the pipeline path used by a publication
// authorizer after it acquires the scoped project/owner guard. It accepts
// verified package exports only, not checkout files, inbox paths or /tmp.
func (m *Manager) ResolvePublicationInputs(ctx context.Context, in PublishSelection) ([]PublicationInput, error) {
	if !publicationCommit.MatchString(in.Commit) || len(in.Artifacts) == 0 || len(in.Artifacts) > maxPublicationFiles {
		return nil, errors.New("artifact coordinates are not pinned")
	}
	real, err := m.policy.ResolveExisting(in.Repository)
	if err != nil {
		return nil, err
	}
	if real != in.Repository {
		return nil, errors.New("artifact project path must be canonical")
	}
	root, head, err := pipeline.RepositoryHead(real)
	if err != nil {
		return nil, err
	}
	if root != real || head != in.Commit {
		return nil, errors.New("artifact project HEAD does not match the reviewed commit")
	}
	store := pipeline.Exports
	output := make([]PublicationInput, 0, len(in.Artifacts))
	for _, rel := range in.Artifacts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path, sha, err := pipeline.ResolveArtifactAt(root, head, rel)
		if err != nil {
			return nil, err
		}
		name := filepath.Base(rel)
		if !pubName(name) || !publicationDigest.MatchString(sha) {
			return nil, ErrPublicationIntegrity
		}
		f, err := openPublicationExport(store, path, -1)
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		f.Close()
		if err != nil {
			return nil, err
		}
		size := info.Size()
		output = append(output, PublicationInput{Name: name, Size: size, SHA256: sha, Open: func() (io.ReadCloser, error) { return openPublicationExport(store, path, size) }})
	}
	return output, nil
}
