package executor

import "testing"

func TestPreparablePackageAdmitsGitVerseEvidence(t *testing.T) {
	for _, pkg := range []string{ciEvidencePackage, ciGitVersePackage, moduleTestPackage} {
		if !preparablePackage(pkg) {
			t.Fatalf("%s refused (BUG-20261023-73)", pkg)
		}
	}
	if preparablePackage("ci:unknown") {
		t.Fatal("unknown evidence label admitted")
	}
}
