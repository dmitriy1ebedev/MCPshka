package releasecleanup

import (
	"regexp"

	"mcpshka/internal/permitrecord"
	"mcpshka/internal/statestore"
)

// Layout describes the trusted release storage and manifest reader.
type Layout struct {
	LegacyModuleRoots                                       []string
	CIScratch                                               string
	KeepVersions                                            int
	Bin, Home, Authority, Parts, Installed, InstalledBroker string
	UID, CandidateUID                                       uint32
	ReadManifest                                            func(string) (Manifest, error)
}

// Manifest contains the verified manifest fields used by retention.
type Manifest struct {
	Pin     permitrecord.Pin
	Source  *permitrecord.SourceSnapshot
	Purpose string
}

const (
	LocalReleasePurpose = "project-local-release-v1"
	CIEvidencePurpose   = "project-ci-evidence-v1"
	ModuleTestPurpose   = "project-module-test-v1"
)

type cleaner struct{ db *statestore.DB }

func newCleaner(db *statestore.DB) *cleaner { return &cleaner{db: db} }

var commitPattern = regexp.MustCompile("^[0-9a-f]{40}$")
var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
