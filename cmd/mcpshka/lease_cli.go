package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"mcpshka/internal/failure"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/rootbroker"
)

func leaseResetCommand(ctx context.Context, args []string) int {
	out := json.NewEncoder(os.Stdout)
	flags := flag.NewFlagSet("lease reset", flag.ContinueOnError)
	force := flags.Bool("force", false, "revoke the observed lease on the owner's explicit decision")
	session := flags.String("session-id", os.Getenv("MCPSHKA_ADMIN_SESSION_ID"), "active owner Face ID session ID")
	owner := flags.String("owner", os.Getenv("MCPSHKA_ADMIN_OWNER"), "authenticated owner ID")
	if flags.Parse(args) != nil || flags.NArg() != 1 || *session == "" || *owner == "" {
		fmt.Fprintln(os.Stderr, "usage: mcpshka lease reset [--force] --session-id <active Face ID session> --owner <owner ID> <project>")
		return 2
	}
	path, err := filepath.Abs(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	result, err := leaseReset(ctx, rootbroker.RunAdminSession, path, *session, *owner, *force)
	if err != nil {
		result := map[string]any{"state": "HOLD", "reason": err.Error()}
		if detail := failure.Details(err); detail != nil {
			result["reason_code"] = detail.Code
			result["next_safe_action"] = detail.NextSafeAction
		}
		_ = out.Encode(result)
		return 1
	}
	_, err = fmt.Fprintln(os.Stdout, string(result))
	if err != nil {
		return 1
	}
	return 0
}

func leaseReset(ctx context.Context, broker func(context.Context, []string) ([]byte, error), path, session, owner string, force bool) ([]byte, error) {
	if !force {
		plan, err := broker(ctx, []string{"preview-stale-lease", session, owner, path})
		if err != nil {
			return nil, err
		}
		return broker(ctx, []string{"release-stale-lease", session, owner, string(plan)})
	}

	raw, err := broker(ctx, []string{"status-legacy-lease", session, owner, path})
	if err != nil {
		return nil, err
	}
	var status projectlease.Status
	if err := json.Unmarshal(raw, &status); err != nil {
		return nil, err
	}
	if !status.Held || status.ProjectRoot != path {
		return nil, errors.New("no held lease for the exact scope")
	}
	plan, err := json.Marshal(projectlease.ForceResetPlan{
		Path: path, LeaseID: status.LeaseID, Generation: status.Generation, GitCommonDir: status.CommonGitDir,
	})
	if err != nil {
		return nil, err
	}
	return broker(ctx, []string{"force-revoke-lease", session, owner, string(plan)})
}
