package releaseapply

import (
	"errors"
	"os"
	"time"
)

// RotateHelper keeps a differing installed helper aside, as
// apply-release.sh does: the helper seals itself only where none is
// installed and holds when the installed copy differs.
func RotateHelper(target string, helper []byte) error {
	installed, err := os.ReadFile(target)
	if errors.Is(err, os.ErrNotExist) || err == nil && HexSHA(installed) == HexSHA(helper) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Rename(target, target+".previous-"+time.Now().UTC().Format("200601021504"))
}
