package agentguide

import (
	"strings"
	"testing"
)

func TestGitHubGuideSeparatesCIFromPushAndRelease(t *testing.T) {
	rules, err := Read("rules")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Ограничение `forge_ci mirror` не доказывает", "mcpshka_guide topic=providers"} {
		if !strings.Contains(rules, want) {
			t.Errorf("rules lack %q", want)
		}
	}
	providers, err := Read("providers")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Запустить или проверить CI",
		"tool_resolve(goal=\"git_provider_push\")",
		"собственный `lease_token`",
		"action=publish_release",
		"полный проверенный SHA удалённого `main`",
		"проверь тег и опубликованный Release",
		"Не подменяй GitHub приватным GitVerse-зеркалом",
	} {
		if !strings.Contains(providers, want) {
			t.Errorf("providers lack %q", want)
		}
	}
}
