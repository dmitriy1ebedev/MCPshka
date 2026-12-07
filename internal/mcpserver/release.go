package mcpserver

import (
	"mcpshka/internal/tools/releaseops"
)

const releaseRoot = releaseops.Root

type ReleaseLocalInput = releaseops.ReleaseLocalInput

func registerReleases(r *toolRegistry) {
	releaseops.Register(r.install)
}
