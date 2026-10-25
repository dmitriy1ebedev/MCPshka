package rootbroker

import (
	"strings"
	"testing"
)

func TestValidateApprovedPlan(t *testing.T) {
	ok := ApprovedPlan{Executable: "/usr/bin/true", Args: []string{"x"}, Workdir: "/", TimeoutSec: 30}
	if err := validateApproved(ok); err != nil {
		t.Skipf("host lacks a root-owned /usr/bin/true: %v", err)
	}
	bad := map[string]func(*ApprovedPlan){
		"relative exe":    func(p *ApprovedPlan) { p.Executable = "true" },
		"timeout":         func(p *ApprovedPlan) { p.TimeoutSec = 5 },
		"multiline arg":   func(p *ApprovedPlan) { p.Args = []string{"a\nb"} },
		"write root":      func(p *ApprovedPlan) { p.Write = []string{"/"} },
		"write shadow":    func(p *ApprovedPlan) { p.Write = []string{"/etc/shadow"} },
		"write parent":    func(p *ApprovedPlan) { p.Write = []string{"/etc"} },
		"write authority": func(p *ApprovedPlan) { p.Write = []string{"/var/lib/mcpshka-executor/approved"} },
		"device":          func(p *ApprovedPlan) { p.Devices = []string{"/tmp/x"} },
		"unclean path":    func(p *ApprovedPlan) { p.Write = []string{"/opt/../etc"} },
	}
	for name, mutate := range bad {
		p := ok
		mutate(&p)
		if validateApproved(p) == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestApprovedPurposeShowsCommandAndBinding(t *testing.T) {
	p := ApprovedPlan{Executable: "/usr/bin/ares-install", Args: []string{"app.ipk"}, Write: []string{"/opt/x"}, Network: true, TimeoutSec: 60}
	h := approvedHash(p)
	s := approvedPurpose(p, h)
	for _, want := range []string{"/usr/bin/ares-install app.ipk", "/opt/x", "сеть: да", h[:12]} {
		if !strings.Contains(s, want) {
			t.Errorf("purpose %q lacks %q", s, want)
		}
	}
	p.SHA256 = "different"
	if approvedHash(p) == h {
		t.Error("plan hash ignores the executable SHA")
	}
}
