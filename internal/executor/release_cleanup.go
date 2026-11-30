package executor

import (
	"context"
	"errors"

	"mcpshka/internal/releasecleanup"
)

type ReleaseCleanupItem = releasecleanup.ReleaseCleanupItem
type ReleaseCleanupPlan = releasecleanup.ReleaseCleanupPlan

// Maintenance is root-only and uses the deployment lock shared with apply.
// The plan is regenerated while locked; persisted plans never authorize deletion.
func MaintainReleaseStorage(ctx context.Context, apply bool) (ReleaseCleanupPlan, error) {
	return maintainReleaseStorage(ctx, apply, 0, false)
}

// RetainReleaseArtifacts runs after a successful release, or plans without writes.
func RetainReleaseArtifacts(ctx context.Context, apply bool, keep int) (ReleaseCleanupPlan, error) {
	if keep < 1 || keep > 100 {
		return ReleaseCleanupPlan{}, errors.New("release retention requires 1..100 versions")
	}
	return maintainReleaseStorage(ctx, apply, keep, true)
}

func maintainReleaseStorage(ctx context.Context, apply bool, keep int, binOnly bool) (ReleaseCleanupPlan, error) {
	c, err := openAuthority(ctx, !apply)
	if err != nil {
		if ctx.Err() != nil {
			return releasecleanup.Partial(ctx.Err().Error()), nil
		}
		return ReleaseCleanupPlan{}, err
	}
	layout := liveCleanupLayout()
	layout.KeepVersions = keep
	return releasecleanup.Maintain(ctx, c.db, layout, apply, binOnly)
}

func liveCleanupLayout() releasecleanup.Layout {
	return releasecleanup.Layout{
		Bin: "/root/repos/mcpshka/bin", Home: "/root", Authority: AuthorityRoot,
		CandidateUID: 994, Parts: "/var/lib/mcpshka/release-local", Installed: "/usr/local/bin/mcpshka", InstalledBroker: "/usr/local/libexec/mcpshka-broker", ReadManifest: readCleanupManifest,
	}
}

func readCleanupManifest(id string) (releasecleanup.Manifest, error) {
	m, err := readManifest(id)
	return releasecleanup.Manifest{Pin: m.Pin, Source: m.Source, Purpose: m.Purpose}, err
}
