package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestExternalProviderCIRejectsCrossRepositoryEvidenceBeforeAnyToolCall(t *testing.T) {
	for _, provider := range []string{"ci", "gitverse", "auto", "distributed"} {
		t.Run(provider, func(t *testing.T) {
			called := 0
			out, err := Step(context.Background(), Env{},
				IntegrationShipInput{
					Path:           "/root/repos/venta-aw730-homeassistant",
					Branch:         "feat/v120-release-20261123",
					Commit:         strings.Repeat("a", 40),
					AdminSessionID: strings.Repeat("b", 32),
					Evidence:       provider,
				},
				func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
					called++
					return nil, errors.New("forbidden external lookup")
				},
			)
			if err != nil || called != 0 || out.Done ||
				out.Stage != "CI_PROVENANCE_UNSUPPORTED" ||
				!strings.Contains(out.Detail, "MCP-269") ||
				out.ItemID == "" {
				t.Fatalf("unsafe cross-repo result: out=%+v, err=%v, calls=%d", out, err, called)
			}
		})
	}
}

func TestExternalModuleModeStillReachesItsOwnToolGate(t *testing.T) {
	invoked := 0
	_, err := Step(context.Background(), Env{},
		IntegrationShipInput{
			Path:           "/root/repos/other-go-project",
			Branch:         "feat/test",
			Commit:         strings.Repeat("a", 40),
			AdminSessionID: strings.Repeat("b", 32),
			Evidence:       "module",
		},
		func(_ context.Context, tool string, _ map[string]any) (map[string]any, error) {
			invoked++
			if tool != "integration_status" {
				t.Fatalf("unexpected tool called: %s", tool)
			}
			return nil, errors.New("independent module gate")
		},
	)
	if invoked != 1 || err == nil || !strings.Contains(err.Error(), "independent module gate") {
		t.Fatalf("module path must reach its own root admission, invoked=%d err=%v", invoked, err)
	}
}
