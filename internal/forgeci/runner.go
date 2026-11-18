package forgeci

import (
	"bytes"
	"context"
	"encoding/json"
	"mcpshka/internal/gitprovider"
	"mcpshka/internal/ownerweb"
	"mcpshka/internal/runnerhub"
	"os"
)

func runnerJobEnv(mode string) map[string]string {
	if mode != "runner" && mode != "publish" {
		return nil
	}
	return map[string]string{
		"MCPSHKA_PASSKEY_ORIGIN":               os.Getenv("MCPSHKA_PASSKEY_ORIGIN"),
		"MCPSHKA_GIGAIDE_WORKSPACE_URL":        os.Getenv("MCPSHKA_GIGAIDE_WORKSPACE_URL"),
		"MCPSHKA_GIGAIDE_VCPU_HOURS_REMAINING": os.Getenv("MCPSHKA_GIGAIDE_VCPU_HOURS_REMAINING"),
	}
}

func wakeRunner(ctx context.Context, site string, argv []string) ([]byte, int, error) {
	if site == "gigaide" {
		return wakeGigaIDE(ctx, os.Getenv("MCPSHKA_GIGAIDE_WORKSPACE_URL"), browserRun)
	}
	client, err := gitprovider.New(gitprovider.Site(site))
	if err != nil {
		return wakeReport(site, "refused", "CI_AUTH_UNAVAILABLE")
	}
	provider := gitprovider.CIProvider{Client: client, Repo: Root}
	if err := provider.Probe(ctx); err != nil {
		return wakeReport(site, "refused", "CI_CAPACITY_UNAVAILABLE")
	}
	return dispatchRunner(ctx, site, argv, runnerhub.Default, runScriptEnv)
}

func dispatchRunner(ctx context.Context, site string, argv []string, hub *runnerhub.Hub,
	run func(context.Context, []string, []string) ([]byte, int, error)) ([]byte, int, error) {
	origin, err := ownerweb.OriginConfigured()
	if err != nil {
		return wakeReport(site, "refused", "ORIGIN_NOT_CONFIGURED")
	}
	token, _, err := hub.MintEphemeral(site)
	if err != nil {
		return wakeReport(site, "refused", "TOKEN_UNAVAILABLE")
	}
	out, code, err := run(ctx, argv, []string{"MCPSHKA_RUNNER_URL=" + origin, "MCPSHKA_RUNNER_TOKEN=" + token})
	// No child output or error can disclose the registration credential.
	if err != nil {
		return wakeReport(site, "refused", "DISPATCH_UNVERIFIED_DO_NOT_REPLAY")
	}
	return bytes.ReplaceAll(out, []byte(token), []byte("[redacted]")), code, nil
}

func wakeReport(site, state, reason string) ([]byte, int, error) {
	out, err := json.Marshal(map[string]string{"schema": "mcpshka.runner-wake/v1", "site": site, "state": state, "reason": reason})
	code := 2
	if state == "accepted" {
		code = 0
	}
	return out, code, err
}
