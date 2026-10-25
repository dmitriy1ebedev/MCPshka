package webos

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanPinsInstallerAndConfirm(t *testing.T) {
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "webos"), 0o755)
	os.WriteFile(filepath.Join(repo, "webos", "appinfo.json"), []byte(`{"id":"io.freemytv.app","version":"0.4.0"}`), 0o644)
	p, want, err := Plan(repo, "192.168.0.146")
	if err != nil {
		t.Skip(err) // host without /usr/bin/python3
	}
	if want.Version != "0.4.0" || len(p.Inputs) != 3 || !p.Network || !strings.Contains(p.Args[2], "192.168.0.146") {
		t.Fatalf("%+v %+v", p, want)
	}
	if _, _, err := Plan(repo, "192.168.0.999"); err == nil {
		t.Fatal("invalid IP accepted")
	}
	out := "Installing ...\nTV_APPINFO {\"id\":\"io.freemytv.app\",\"version\":\"0.4.0\",\"title\":\"x\"}\n"
	if got, ok := Confirm(out, want); !ok || got.Version != "0.4.0" {
		t.Fatalf("%+v %v", got, ok)
	}
	if _, ok := Confirm("TV_APPINFO {\"id\":\"io.freemytv.app\",\"version\":\"0.3.9\"}", want); ok {
		t.Fatal("old version confirmed")
	}
}
