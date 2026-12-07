package upgrader

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
)

// Main is "mcpshka-broker coordinated-upgrade --version V --check|--status|--rollback".
// --apply stays with the Python helper until 0.27.1 (it also checks the Face ID
// session); the Go check runs beside it on every release.
func Main(args []string) ([]byte, error) {
	fs := flag.NewFlagSet("coordinated-upgrade", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	version := fs.String("version", "", "")
	check := fs.Bool("check", false, "")
	status := fs.Bool("status", false, "")
	rollback := fs.Bool("rollback", false, "")
	previous := fs.String("expected-previous", "", "")
	helper := fs.String("helper", "", "staged coordinated-upgrade.py")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return nil, errors.New("usage: coordinated-upgrade --version V (--check --helper PATH | --status | --rollback [--expected-previous V])")
	}
	u := Upgrader{P: Host, S: HostSys(Host), Version: *version, HelperSource: *helper}
	var res Result
	var err error
	switch {
	case *check && !*status && !*rollback && *helper != "":
		res, err = u.Run(true)
	case *status && !*check && !*rollback:
		res, err = u.Status()
	case *rollback && !*check && !*status:
		res, err = u.Rollback(*previous)
	default:
		return nil, errors.New("choose exactly one of --check --helper PATH, --status, --rollback")
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}
