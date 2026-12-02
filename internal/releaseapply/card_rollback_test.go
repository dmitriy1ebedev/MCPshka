package releaseapply

import "testing"

func TestCardRollbackTargetsImmediatePredecessor(t *testing.T) {
	for version, want := range map[string]string{"0.20.3": "0.20.2", "0.20.1": "0.20.0", "0.20.0": "", "0.20.03": "", "nonsense": ""} {
		got, err := CardRollbackTarget(version)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%s: target=%q error=%v", version, got, err)
		}
	}
}
