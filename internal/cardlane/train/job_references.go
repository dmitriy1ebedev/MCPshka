package train

import (
	"context"
	"encoding/json"
	"strings"
)

func (j Journal) KeepJobReferences(ctx context.Context, refs map[string]bool) error {
	return j.DB.ScanContext(ctx, prefix, func(_ string, raw []byte) error {
		var r Run
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if r.ProbeJob != "" {
			refs[r.ProbeJob] = true
		}
		if id, ok := strings.CutPrefix(r.Evidence, "job:"); ok && id != "" {
			refs[id] = true
		}
		for _, e := range r.Events {
			for _, word := range strings.Fields(e.Detail) {
				if id, ok := strings.CutPrefix(word, "job:"); ok && id != "" {
					refs[id] = true
				}
			}
		}
		return nil
	})
}
