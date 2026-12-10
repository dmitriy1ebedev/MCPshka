package jobs

import "testing"

type fakeBrowserExternal struct{ *fakeExternal }

func (f fakeBrowserExternal) Match(command string, args []string, _ string) bool {
	return command == "echo" && len(args) == 1 && args[0] == "browser-fixture"
}

func TestExternalBrowserRequiresInternalOptInAndRestoresByName(t *testing.T) {
	m, w, existing := externalManager(t)
	backend := &fakeExternal{name: "browser-fixture/v1", result: ExternalObservation{State: Running}}
	m.SetBrowserRuntime(fakeBrowserExternal{backend})
	if m.ExternalRuntimeName() != existing.Name() {
		t.Fatal("legacy runtime was displaced")
	}
	args := []string{"browser-fixture"}
	if local, err := m.Start("echo", args, w); err != nil || local.External != nil || backend.starts != 0 {
		t.Fatalf("ordinary exec selected browser backend: %+v %v", local, err)
	}
	s, err := m.StartWithOptions("echo", args, w, StartOptions{UseBrowserRuntime: true})
	if err != nil || s.External == nil || s.External.Runtime != backend.Name() || backend.starts != 1 {
		t.Fatalf("browser dispatch: %+v %v", s, err)
	}
	backend.result = ExternalObservation{State: Done, ExitCode: externalCode(0), ResourcesReleased: true, Output: "private result"}
	got, err := m.Get(s.ID)
	if err != nil || got.State != Done || existing.starts != 0 {
		t.Fatalf("browser reconciliation chose wrong backend: %+v %v", got, err)
	}
}

func TestExternalBrowserNeverFallsBack(t *testing.T) {
	m, w, _ := externalManager(t)
	if s, err := m.StartWithOptions("echo", []string{"browser-fixture"}, w, StartOptions{UseBrowserRuntime: true}); err == nil || s.ID != "" {
		t.Fatalf("missing browser backend fell back: %+v %v", s, err)
	}
}
