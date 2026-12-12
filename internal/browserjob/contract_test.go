package browserjob

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testID = "0123456789abcdef"

func testPin(body []byte) string {
	x := sha256.Sum256(body)
	return hex.EncodeToString(x[:])
}

func TestBrowserBrokerUnitUsesFixedSiblingAndServiceIdentity(t *testing.T) {
	s := Request{ID: testID, SHA256: testPin([]byte("test")), TimeoutSeconds: 30}
	args, err := s.UnitArgs()
	if err != nil {
		t.Fatal(err)
	}
	for _, must := range []string{
		"--property=Slice=mcpshka-heavy.slice",
		"--unit=mcpshka-browser-" + testID + ".service",
		"--property=User=mcpshka",
		"--property=Group=mcpshka",
		"--property=KillMode=control-group",
		"--property=TasksMax=256",
		"--property=MemoryMax=1G",
		"--property=CPUQuota=150%",
		"--property=RuntimeMaxSec=40s",
	} {
		if !slices.Contains(args, must) {
			t.Fatalf("missing fixed boundary %q: %v", must, args)
		}
	}
	exec := []string{"/usr/local/bin/mcpshka", "browser-run", "/var/lib/mcpshka/browser/specs/" + testID + ".json", s.SHA256}
	if !slices.Equal(args[len(args)-len(exec):], exec) {
		t.Fatalf("unexpected worker argv: %v", args)
	}
}

func TestBrowserBrokerRejectsUnboundIdentityAndTime(t *testing.T) {
	pin := testPin(nil)
	for _, s := range []Request{
		{ID: "../" + testID, SHA256: pin, TimeoutSeconds: 50},
		{ID: testID, SHA256: "-not-a-hash", TimeoutSeconds: 50},
		{ID: testID, SHA256: pin, TimeoutSeconds: 1},
		{ID: testID, SHA256: pin, TimeoutSeconds: 301},
	} {
		if _, err := s.UnitArgs(); err == nil {
			t.Errorf("unsafe request accepted: %+v", s)
		}
	}
}

func TestPinnedBrowserSpecRefusesReplacementSymlinkAndOversize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, testID+".json")
	spec := []byte("{\"id\":\"" + testID + "\"}")
	pin := testPin(spec)
	if err := os.WriteFile(path, spec, 0600); err != nil {
		t.Fatal(err)
	}
	if raw, err := ReadPinnedSpec(path, pin); err != nil || string(raw) != string(spec) {
		t.Fatalf("failed to read sealed spec: %v", err)
	}
	if _, err := ReadPinnedSpec(path, testPin([]byte("updated"))); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("digest substitution not rejected: %v", err)
	}
	target := filepath.Join(dir, "replacement.json")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPinnedSpec(path, pin); err == nil {
		t.Fatal("symlink was read")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, MaxSpecBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPinnedSpec(path, pin); err == nil {
		t.Fatal("oversized spec was read")
	}
}
