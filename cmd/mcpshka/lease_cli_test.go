package main

import (
	"path/filepath"
	"testing"
	"time"

	"mcpshka/internal/policy"
	"mcpshka/internal/projectlease"
)

func TestLeaseResetHoldsWithoutStaleLease(t *testing.T) {
	root := t.TempDir()
	s := projectlease.New(filepath.Join(root, "leases"), policy.Default())
	called := false
	out, code := leaseReset(s, filepath.Join(root, "project"), time.Now(), func(string) string { called = true; return "" })
	if code != 1 || out["state"] != "HOLD" || out["reason"] == "" || called {
		t.Fatalf("code=%d out=%v lostChecked=%v", code, out, called)
	}
}
