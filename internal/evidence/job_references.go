package evidence

import (
	"encoding/json"
	"io/fs"
	"os"
	"strings"
)

func KeepJobReferences(refs map[string]bool) error {
	if _, err := os.Stat(Dir); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	f := os.DirFS(Dir)
	return fs.WalkDir(f, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".json") {
			return nil
		}
		raw, err := fs.ReadFile(f, path)
		if err != nil {
			return err
		}
		var r Record
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if r.Ref != "" {
			refs[strings.TrimPrefix(r.Ref, "job:")] = true
		}
		return nil
	})
}
