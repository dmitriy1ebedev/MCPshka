package cardproof

import (
	"reflect"
	"strings"
	"testing"

	"mcpshka/internal/cardlane/candidate"
)

func TestProtectedCardReleaseRechecksKindAndPaths(t *testing.T) {
	base, code, head := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	for _, tc := range []struct{ name, message, path, main, want string }{
		{"ordinary release", "release train", "", head, "kind=card"},
		{"protected addition", cardcandidate.BumpMessage("MCP-293", base), "internal/rootbroker/health.go", head, "internal/rootbroker/health.go"},
		{"protected deletion or rename", cardcandidate.BumpMessage("MCP-293", base), "docs/new.md\x00packaging/native/helper.py", head, "packaging/native/helper.py"},
		{"stale head", "", "", base, "HOLD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof := Proof{Commit: head, Candidate: cardcandidate.Candidate{Base: base, Code: code}}
			git := func(args ...string) ([]byte, error) {
				switch args[0] {
				case "rev-parse":
					return []byte(tc.main), nil
				case "show":
					return []byte(code + "\n" + tc.message), nil
				case "merge-base":
					if !reflect.DeepEqual(args[1:], []string{"--is-ancestor", base, code}) {
						t.Fatalf("wrong protected base or code: %v", args)
					}
					return nil, nil
				case "diff":
					return []byte(tc.path + "\x00"), nil
				default:
					t.Fatalf("unexpected Git call: %v", args)
					return nil, nil
				}
			}
			err := verifyProtectedCandidate(git, proof)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
