package rootbroker

import (
	"context"
	"errors"
	"mcpshka/internal/releaseapply"
	"os"
	"regexp"
	"time"
)

// release-apply SESSION OWNER VERSION STORE BUILD_PERMIT TEST_PERMIT installs
// a paired release under the owner's Face ID window; see releaseapply.RunWorker.
var releaseVersion = regexp.MustCompile(`^0\.[0-9]{1,4}\.[0-9]{1,6}$`)

func validateReleaseApply(args []string) error {
	if len(args) != 7 || args[0] != "release-apply" || !validHex(args[1], 32) || !safeOwner(args[2]) || args[2] == "local-stdio" ||
		!releaseVersion.MatchString(args[3]) || !validHex(args[4], 32) || !validHex(args[5], 32) || !validHex(args[6], 32) {
		return errors.New("release-apply requires session, owner, version, store, build permit and test permit")
	}
	return nil
}

func runReleaseApply(ctx context.Context, args []string) ([]byte, error) {
	if len(args) == 4 && args[0] == "release-card-rollback" {
		lock, _, err := adminLegacyLeaseSession(args, time.Now())
		if err != nil {
			return nil, err
		}
		defer lock.Close()
		return releaseapply.StartCardRollback(ctx, args[3])
	}
	if err := validateReleaseApply(args); err != nil {
		return nil, err
	}
	if err := validateRootOwnedExecutable("/usr/local/libexec/mcpshka-broker"); err != nil {
		return nil, err
	}
	lock, _, err := adminLegacyLeaseSession(args, time.Now())
	if err != nil {
		return nil, err
	}
	lock.Close()
	return releaseapply.Dispatch(ctx, args[3:], "release-apply-worker")
}

// RunOwnerReleaseApply is available only through the installed broker CLI.
func RunOwnerReleaseApply(args []string) ([]byte, error) {
	if os.Geteuid() != 0 || len(args) != 5 || !releaseVersion.MatchString(args[1]) || !validHex(args[2], 32) || !validHex(args[3], 32) || !validHex(args[4], 32) {
		return nil, errors.New("owner release requires root, check or apply, version, store, build permit and test permit")
	}
	switch args[0] {
	case "check":
		return RunReleaseApplyWorker(args[1:], true, true)
	case "apply":
		if err := validateRootOwnedExecutable("/usr/local/libexec/mcpshka-broker"); err != nil {
			return nil, err
		}
		return releaseapply.Dispatch(context.Background(), args[1:], "release-owner-apply-worker")
	default:
		return nil, errors.New("owner release operation must be check or apply")
	}
}

// ReleaseApplyResult is what the root worker reports.
type ReleaseApplyResult = releaseapply.WorkerResult

// ReleaseApplyResult is what the root worker reports.
type ReleaseApplyResult = releaseapply.WorkerResult

// RunReleaseApplyWorker is releaseapply.RunWorker (kept for cmd/mcpshka-broker).
var RunReleaseApplyWorker = releaseapply.RunWorker

func hexSHA(raw []byte) string { return releaseapply.HexSHA(raw) }

func writeRootFile(path string, data []byte, mode os.FileMode) error {
	return releaseapply.WriteRootFile(path, data, mode)
}
