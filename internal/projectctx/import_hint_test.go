package projectctx

import (
	"errors"
	"strings"
	"testing"
)

func TestImportHintNamesNextStep(t *testing.T) {
	err := importHint("/root/work/opis2026", errors.New(`path "/root/work/opis2026" is outside allowed roots`))
	if !strings.Contains(err.Error(), "project_repo_preview path=/root/repos/opis2026") {
		t.Fatal(err)
	}
	other := errors.New("permission denied")
	if importHint("/x", other) != other {
		t.Fatal("unrelated error rewritten")
	}
}
