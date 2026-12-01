package projectlease

import (
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"mcpshka/internal/repopath"
)

// Only stale-record recovery admits nested scopes; fence repair stays immediate.
// The root worker checks every path component and the exact record ownership.
func RecoveryRepository(path string) bool {
	if filepath.Clean(path) != path || !strings.HasPrefix(path, "/root/repos/") {
		return filepath.Clean(path) == path && DeadScratchClone(path)
	}
	parts := strings.Split(strings.TrimPrefix(path, "/root/repos/"), "/")
	if len(parts) > 9 || !repopath.IsImmediateRepository("/root/repos/"+parts[0]) || parts[0] == "mcpshka-controlled" {
		return false
	}
	for _, part := range parts[1:] {
		if len(part) == 0 || len(part) > 128 || strings.Trim(part, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") != "" {
			return false
		}
	}
	return true
}

func DecodeForceResetPlan(raw string) (ForceResetPlan, error) {
	var p ForceResetPlan
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) > 4096 || d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF ||
		!RecoveryRepository(p.Path) || !retirementHex(p.LeaseID, 32) || (p.GitCommonDir != "" && !RecoveryCommonDir(p.Path, p.GitCommonDir)) {
		return p, errors.New("invalid pinned force-reset plan")
	}
	return p, nil
}

func DecodeStaleReleasePlan(raw string) (StaleReleasePlan, error) {
	var p StaleReleasePlan
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) > 4096 || d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || !RecoveryRepository(p.Path) || p.LeaseID == "" || p.Owner == "" || !retirementHex(p.RecordSHA256, 64) || p.LastHeartbeat.IsZero() || (p.GitCommonDir != "" && !RecoveryCommonDir(p.Path, p.GitCommonDir)) {
		return p, errors.New("invalid stale lease release plan")
	}
	return p, nil
}

// Linked worktrees may share a registered project's Git authority. Live Git
// identity is rechecked inside the root worker, never trusted from this shape.
func RecoveryCommonDir(path, common string) bool {
	if common == path+"/.git" {
		return true
	}
	return strings.HasSuffix(common, "/.git") && RecoveryRepository(strings.TrimSuffix(common, "/.git"))
}
