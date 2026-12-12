package permitrecord

import (
	"regexp"
	"time"

	"mcpshka/internal/heavyqueue"
	"mcpshka/internal/unitfence"
)

const AuthorityRoot = "/var/lib/mcpshka-executor"
const Prefix = "executor/permits/"
const ScanLimit = 512

var idPattern = regexp.MustCompile("^[0-9a-f]{32}$")

func ValidID(id string) bool { return idPattern.MatchString(id) }

type Pin struct {
	PermitID    string `json:"permit_id"`
	LeaseID     string `json:"lease_id"`
	Generation  uint64 `json:"generation"`
	ExecutionID string `json:"execution_id"`
}
type Identity = unitfence.Identity
type Launch struct {
	ID          string    `json:"id"`
	State       string    `json:"state"`
	Identity    *Identity `json:"identity,omitempty"`
	FenceReason string    `json:"fence_reason,omitempty"`
	ReservedAt  time.Time `json:"reserved_at,omitempty"`
}
type Snapshot struct {
	Queue      *heavyqueue.Status `json:"queue,omitempty"`
	CreatedAt  time.Time          `json:"created_at,omitempty"`
	NextAction string             `json:"next_action,omitempty"`
	Pin        Pin                `json:"pin"`
	Revision   uint64             `json:"revision"`
	State      string             `json:"state"`
	Launches   []Launch           `json:"launches"`
	Result     *ExecutionResult   `json:"result,omitempty"`
	Source     *SourceSnapshot    `json:"source,omitempty"`
}
type ExecutionResult struct {
	Pin        Pin       `json:"pin"`
	LaunchID   string    `json:"launch_id"`
	Identity   Identity  `json:"identity"`
	ExitCode   int       `json:"exit_code"`
	WaitFailed bool      `json:"wait_failed"`
	Output     string    `json:"output"`
	ObservedAt time.Time `json:"observed_at"`
	State      string    `json:"state"`
	Trust      string    `json:"trust"`
}

type SourceSnapshot struct {
	Repo          string `json:"repo"`
	Commit        string `json:"commit"`
	Package       string `json:"package"`
	Digest        string `json:"digest"`
	Tree          string `json:"tree,omitempty"`
	ReleaseDigest string `json:"release_digest,omitempty"`
}

func ValidPin(p Pin) bool {
	return idPattern.MatchString(p.PermitID) && idPattern.MatchString(p.LeaseID) && p.Generation > 0 && idPattern.MatchString(p.ExecutionID)
}
func Key(p Pin) string { return Prefix + p.PermitID + ".json" }
