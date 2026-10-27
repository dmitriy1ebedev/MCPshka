package agentguide

import (
	"strings"
	"testing"
)

func TestM1GuideRoutes(t *testing.T) {
	rules, _ := Read("rules")
	if !strings.HasPrefix(rules, DevelopmentInstructions) {
		t.Fatal("missing first instruction")
	}
	for _, topic := range []string{"rules", "agents"} {
		s, _ := Read(topic)
		for _, need := range []string{"roadmap_run", "roadmap_run_status", "ff-merge", "sealed"} {
			if !strings.Contains(s, need) {
				t.Fatalf("%s lacks %s", topic, need)
			}
		}
	}
	agents, _ := Read("agents")
	for _, need := range []string{"reset_at", "resume_of", "resumed_by", "8 ч", "3 продолжений"} {
		if !strings.Contains(agents, need) {
			t.Fatal("quota recovery guide missing", need)
		}
	}
	release, _ := Read("release")
	if !strings.Contains(release, "release_apply") || strings.Contains(release, "пока нет `release_apply`") || strings.Contains(release, "bootstrap-stage.py") {
		t.Fatal("obsolete release route")
	}
}
