package hosttriage

import (
	"strings"
	"testing"

	"mcpshka/internal/hostboot"
)

func TestBootTriageReportsRestartLoopAndTargetWait(t *testing.T) {
	const route = "lane-native-host-route.service"
	view := hostboot.Boot{WindowMinutes: 5, TargetWaiting: true, Blockers: []string{route}, Loops: []hostboot.Loop{
		{Unit: route, Starts: 30, Failures: 30, LastError: "Failed with result 'exit-code'"},
		{Unit: "unknown.service", Starts: 3, Failures: 3},
	}}
	problems, looping := bootProblems(view)
	if len(problems) != 3 || !looping[route] || problems[0].Subject != route ||
		!strings.Contains(problems[0].Evidence, "30 starts, 30 failures") ||
		!strings.Contains(problems[0].Evidence, "Failed with result 'exit-code'") ||
		!strings.Contains(problems[0].Evidence, "Holds multi-user.target") {
		t.Fatalf("problems = %+v, looping = %v", problems, looping)
	}
	action := problems[0].Action
	if action == nil || action.Tool != "systemd_recovery" || action.Approval != "face_id" || action.Args["action"] != "apply" ||
		action.Args["recipe"] != hostboot.LaneRecipe || problems[1].Action != nil ||
		problems[2].Subject != "multi-user.target" || !strings.Contains(problems[2].Evidence, route) {
		t.Fatalf("problems = %+v", problems)
	}
}
