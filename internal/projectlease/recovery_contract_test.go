package projectlease

import (
 "encoding/json"
 "testing"
)

func TestRecoveryPreviewNamesMissingEvidence(t *testing.T) {
 for _, reason := range []string{"source must be root-owned and sealed 0500", "live process references: HOLD", "deployment authority unavailable", "source tree is dirty; preserve work"} {
  p := (RootSealedRecoveryPreview{Reason: reason}).WithState()
  raw, _ := json.Marshal(p)
  var fields map[string]any
  json.Unmarshal(raw, &fields)
  if fields["next_action"] == nil || fields["blockers"] == nil || fields["disposition"] != "blocker" { t.Errorf("missing machine-readable recovery contract: %s", raw) }
 }
}
