package opencore

import (
	"errors"
	"strings"
	"testing"
)

func TestNewIdentifiersCountsNetAndNamesFile(t *testing.T) {
	rules := normalize([]Rule{{From: "10.20.30.40", To: "192.0.2.10"}})
	rewrite := "diff --git a/snap.json b/snap.json\n@@ -1 +1 @@\n-[{\"d\":\"10.20.30.40 old\"}]\n+[{\"d\":\"10.20.30.40 new\"}]\n"
	if err := newIdentifiers(rewrite, rules); err != nil {
		t.Fatalf("rewritten line keeps its old identifier: %v", err)
	}
	added := "diff --git a/x.go b/x.go\n@@ -0,0 +1 @@\n+const host = \"10.20.30.40\"\n"
	err := newIdentifiers(added, rules)
	if !errors.Is(err, ErrBlocked) || !strings.Contains(err.Error(), "x.go") || strings.Contains(err.Error(), "10.20.30.40") {
		t.Fatalf("new identifier must block, name the file and stay masked: %v", err)
	}
	secret := "diff --git a/y.go b/y.go\n@@ -0,0 +1 @@\n+t := \"" + "gh" + "p_abcdefghijklmnopqrstuvwxyz0123\"\n"
	if err := newIdentifiers(secret, rules); !errors.Is(err, ErrBlocked) || !strings.Contains(err.Error(), "y.go") {
		t.Fatalf("secret must block with file: %v", err)
	}
}
