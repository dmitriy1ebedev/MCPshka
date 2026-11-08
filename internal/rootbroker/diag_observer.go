package rootbroker

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
)

// DIAG keeps its live observer status root-only (/run/diag 0700) and that must
// not be weakened. The service UID got exit 3 observer_status_unavailable from
// `diag baseline status` and `diag incidents` (MCP-140). Root reads only this
// one fixed file — regular, root-owned, bounded, valid JSON — and returns it.
var diagObserverPath = "/run/diag/observer-status.json"

const diagObserverMax = 64 << 10

func runDiagObserver(args []string) ([]byte, error) {
	if len(args) != 0 {
		return nil, errors.New("diag observer takes no arguments")
	}
	f, err := os.OpenFile(diagObserverPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("diag observer status unavailable: " + err.Error())
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("diag observer status is not a regular file")
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || sys.Uid != 0 {
		return nil, errors.New("diag observer status is not root-owned")
	}
	raw, err := io.ReadAll(io.LimitReader(f, diagObserverMax+1))
	if err != nil || len(raw) > diagObserverMax || !json.Valid(raw) {
		return nil, errors.New("diag observer status is unreadable, oversized or not JSON")
	}
	return raw, nil
}
