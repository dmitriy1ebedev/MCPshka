package releaseapply

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"

	"mcpshka/internal/versionbump"
)

func CardRollbackTarget(version string) (string, error) {
	v, err := versionbump.Parse(version)
	if err != nil {
		return "", err
	}
	previous, ok := v.PreviousCard()
	if !ok {
		return "", fmt.Errorf("card rollback requires a card version")
	}
	return previous.String(), nil
}

// StartCardRollback is called only by the authenticated root broker. The
// installed helper validates the plan, installed pins and predecessor under
// the deployment lock before restoring the pair.
func StartCardRollback(ctx context.Context, version string) ([]byte, error) {
	previous, err := CardRollbackTarget(version)
	if err != nil {
		return nil, err
	}
	unit := "mcpshka-release-rollback-" + strings.ReplaceAll(version, ".", "-")
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", "--unit="+unit, "--collect", "--no-block", "--quiet",
		"/usr/bin/python3", "-I", "-S", "/usr/local/libexec/mcpshka-coordinated-upgrade", "--rollback", "--version", version, "--expected-previous-version", previous)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("start release rollback: %w: %s", err, out)
	}
	return json.Marshal(map[string]string{"version": version, "unit": unit, "state": "ROLLING_BACK", "reason": "target " + previous})
}
