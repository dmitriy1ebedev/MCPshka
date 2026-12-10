package policy

import "testing"

func TestInterpreterStillHonorsExplicitDeny(t *testing.T) {
	p := Default()
	p.DeniedCommands["node"] = struct{}{}
	d, err := p.DecideCommand("node", []string{"build.js"})
	if err == nil || d.Allowed || d.Reason != "explicit denylist" || d.Route != "" {
		t.Fatalf("decision %+v err %v", d, err)
	}
}
