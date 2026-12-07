package executor

import (
	"context"
	"os/exec"
	"path/filepath"

	"mcpshka/internal/cardlane/candidate"
	"mcpshka/internal/executor/cardproof"
	"mcpshka/internal/integrationqueue"
	"mcpshka/internal/protectedgit"
)

const cardRepository = "/root/repos/mcpshka"

func (c *Controller) cardStores() cardproof.Stores {
	return cardproof.Stores{Root: ProtectedRepositoryRoot, ValidID: idPattern.MatchString, Git: protectedCardGit,
		Open: func(ctx context.Context, id string) (RepositoryIdentity, error) {
			repo, err := protectedDirectoryIdentity(filepath.Join(ProtectedRepositoryRoot, id+".git"), 0)
			if err != nil {
				return repo, err
			}
			if _, err := c.protectedRepositoryBirth(ctx, ProtectedRepositoryRoot, repo, 0); err != nil {
				return repo, err
			}
			return repo, protectedgit.VerifyStorage(ctx, repo.CommonDir, repo.Device, repo.Inode)
		}}
}

func protectedCardGit(ctx context.Context, repo RepositoryIdentity) cardcandidate.GitRead {
	return func(args ...string) ([]byte, error) {
		fixed := []string{"--no-replace-objects", "--no-lazy-fetch", "-c", "protocol.allow=never", "--git-dir=" + repo.CommonDir}
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append(fixed, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		var out snapshotBuffer
		cmd.Stdout = &out
		err := cmd.Run()
		return out.data, err
	}
}

func (c *Controller) resolveCardStore(ctx context.Context, m Manifest, item integrationqueue.RuntimeItem) (string, error) {
	if m.Source == nil || m.Source.Repo != cardRepository || m.Source.Package != moduleCardPackage || item.Request.TargetBranch != "main" {
		return "", ErrHold
	}
	return c.cardStores().Resolve(ctx, item.Request.TargetHead)
}

func cardGatePackages(ctx context.Context, repo, commit string) ([]string, bool, error) {
	if repo != cardRepository {
		return nil, false, nil
	}
	return cardproof.GatePackages(ctx, func(args ...string) ([]byte, error) { return gitSnapshotRead(ctx, repo, args...) }, repo, commit)
}

func (c *Controller) recordCardReleaseProof(ctx context.Context, m Manifest, item integrationqueue.RuntimeItem, repo RepositoryIdentity, store string) error {
	if m.Source.Repo != cardRepository || m.Source.Package != moduleCardPackage || item.Request.TargetBranch != "main" {
		return ErrHold
	}
	git := func(args ...string) ([]byte, error) { return gitSnapshotRead(ctx, m.Source.Repo, args...) }
	candidate, err := cardcandidate.VerifyCandidate(git, item.Request.TargetHead, item.Request.Commit)
	if err != nil {
		return err
	}
	return c.cardStores().Record(ctx, c.db, m.Pin.PermitID, cardproof.Proof{Store: store, Repository: repo, Commit: m.Source.Commit, Tree: m.Source.Tree, Candidate: candidate})
}

func verifyCardReleaseProof(ctx context.Context, m Manifest) (cardproof.Proof, error) {
	if m.Source == nil || m.Source.Package != moduleCardPackage || m.Source.Repo != cardRepository {
		return cardproof.Proof{}, ErrHold
	}
	c, err := OpenAuthority()
	if err != nil {
		return cardproof.Proof{}, err
	}
	return c.cardStores().Verify(ctx, c.db, m.Pin.PermitID, m.Source.Commit, m.Source.Tree)
}
