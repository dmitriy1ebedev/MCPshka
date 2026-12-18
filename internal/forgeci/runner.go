package forgeci

import (
	"context"
	"encoding/json"
	"mcpshka/internal/gitprovider"
	"mcpshka/internal/ownerweb"
	"mcpshka/internal/runnerhub"
	"os"
	"strings"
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

func wakeRunner(ctx context.Context, site string, private bool) ([]byte, int, error) {
	if site == "gigaide" {
		return wakeGigaIDE(ctx, os.Getenv("MCPSHKA_GIGAIDE_WORKSPACE_URL"), browserRun)
	}
	client, err := gitprovider.New(gitprovider.Site(site))
	if err != nil {
		return wakeReport(site, "refused", "CI_AUTH_UNAVAILABLE")
	}
	provider := gitprovider.RunnerCIProvider(client, private)
	if err := provider.ProbeRunner(ctx); err != nil {
		// The class stays stable for callers; the detail says which check
		// failed (quarantine, minutes, Actions disabled, auth) — 30.11 all
		// three sites refused with nothing to act on.
		return wakeReport(site, "refused", "CI_CAPACITY_UNAVAILABLE", err.Error())
	}
	if private {
		return dispatchRunner(ctx, site, runnerhub.Default, client.DispatchRunner)
	}
	if err := provider.DispatchOpenCore(ctx); err != nil {
		return wakeReport(site, "refused", "DISPATCH_UNVERIFIED_DO_NOT_REPLAY")
	}
	return wakeReport(site, "accepted", "DISPATCH_ACCEPTED")
}

// dispatchRunner mints a one-time registration token and sends it with
// one POST (post); the token never reaches a child process or the output.
func dispatchRunner(ctx context.Context, site string, hub *runnerhub.Hub,
	post func(ctx context.Context, origin, token string) error) ([]byte, int, error) {
	origin, err := ownerweb.OriginConfigured()
	if err != nil {
		return wakeReport(site, "refused", "ORIGIN_NOT_CONFIGURED")
	}
	token, _, err := hub.MintEphemeral(site)
	if err != nil {
		return wakeReport(site, "refused", "TOKEN_UNAVAILABLE")
	}
	// Even an error may follow acceptance: never replay this POST.
	if err := post(ctx, origin, token); err != nil {
		return wakeReport(site, "refused", "DISPATCH_UNVERIFIED_DO_NOT_REPLAY")
	}
	return wakeReport(site, "accepted", "DISPATCH_ACCEPTED")
}

func wakeReport(site, state, reason string, detail ...string) ([]byte, int, error) {
	report := map[string]string{"schema": "mcpshka.runner-wake/v1", "site": site, "state": state, "reason": reason}
	if len(detail) > 0 && detail[0] != "" {
		report["detail"] = wakeFailureDetail(detail[0])
	}
	out, err := json.Marshal(report)
	code := 2
	if state == "accepted" {
		code = 0
	}
	return out, code, err
}

// wakeFailureDetail keeps one bounded line of a probe error. Provider errors carry
// HTTP status and route, never the token (it travels in a header).
func wakeFailureDetail(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}
