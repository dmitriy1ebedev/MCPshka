package rootbroker

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
)

// ReleaseGate is the validator embedded in the broker image. cmd/mcpshka-broker
// sets it from packaging/native: the controller links this package too and is
// built from cmd+internal only (0.19.5 build failed on that import, 29.11).
var ReleaseGate string

// Run only the validator embedded in this broker; caller input is one fixed ID.
func runReleaseProof(ctx context.Context, args []string) ([]byte, error) {
	if len(args) != 1 || !adminDeploymentID.MatchString(args[0]) {
		return nil, errors.New("release-proof requires an exact deployment identity")
	}
	if ReleaseGate == "" {
		return nil, errors.New("release-proof validator is not embedded in this binary")
	}
	command := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-S", "-c", ReleaseGate, "production-proof", "--deployment-id", args[0])
	command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	out := &limitedBuffer{limit: 16384}
	command.Stdout, command.Stderr = out, &limitedBuffer{limit: 2048}
	if err := command.Run(); err != nil || out.truncated || !json.Valid(out.Bytes()) {
		return nil, errors.New("signed production provenance unavailable: HOLD")
	}
	return out.Bytes(), nil
}
