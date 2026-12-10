package distributedci

import (
	"os"
	"testing"
)

func TestMaterializeNamesScratchFirst(t *testing.T) {
	src, err := os.ReadFile("source.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"MCPSHKA_SCRATCH", "\"/var/tmp\"", "syscall.Access(c, 2)"} {
		if !contains(string(src), want) {
			t.Fatalf("materialize scratch fallback lost %s", want)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
