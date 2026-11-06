package main

import (
	"context"
	"errors"
	"os"

	"mcpshka/internal/agents"
	"mcpshka/internal/roadmaprun"
	"mcpshka/internal/rootbroker"
)

var checkAgentRootAdmission = rootbroker.RunAdminSession

// Recheck the original owner grant on quota successors and every roadmap
// attempt; revocation stops new admissions without killing an existing writer.
func checkAgentAttempt(ctx context.Context, agent, path string) error {
	session, owner := os.Getenv("MCPSHKA_AGENT_SESSION_ID"), os.Getenv("MCPSHKA_AGENT_OWNER")
	if session == "" || owner == "" {
		return errors.New("native_only: missing owner-approved runner session")
	}
	_, err := checkAgentRootAdmission(ctx, []string{"agent-admission", session, owner, path, agent})
	return err
}

func runAuthorizedAgentTask(ctx context.Context, agent, path, prompt, report string) (string, error) {
	if err := checkAgentAttempt(ctx, agent, path); err != nil {
		return "", err
	}
	return agents.RunInUnit(ctx, agent, path, prompt, report)
}

func authorizedRoadmapAgent(report string) func(context.Context, string, string, string) (string, error) {
	run := roadmaprun.AgentRunner(report)
	return func(ctx context.Context, agent, path, prompt string) (string, error) {
		if err := checkAgentAttempt(ctx, agent, path); err != nil {
			return "", err
		}
		return run(ctx, agent, path, prompt)
	}
}
