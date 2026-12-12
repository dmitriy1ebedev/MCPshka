package upgrader

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
)

func Main(args []string) ([]byte, error) {
	fs := flag.NewFlagSet("coordinated-upgrade", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	version := fs.String("version", "", "")
	check := fs.Bool("check", false, "")
	apply := fs.Bool("apply", false, "")
	status := fs.Bool("status", false, "")
	rollback := fs.Bool("rollback", false, "")
	reconcile := fs.Bool("reconcile-restored", false, "")
	previous := fs.String("expected-previous", "", "")
	planSHA := fs.String("plan-sha256", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || (*planSHA != "" && !hex64.MatchString(*planSHA)) {
		return nil, errors.New("usage: coordinated-upgrade --version V (--check | --apply | --status | --rollback [--expected-previous V])")
	}
	u := Upgrader{P: Host, S: HostSys(Host), Version: *version, PlanSHA: *planSHA}
	var res Result
	var err error
	switch {
	case (*check != *apply) && !*status && !*rollback && *previous == "":
		res, err = u.Run(*check)
	case *status && !*check && !*apply && !*rollback && *previous == "":
		res, err = u.Status()
	case *rollback && !*check && !*apply && !*status && !*reconcile:
		res, err = u.Rollback(*previous)
	case *reconcile && !*check && !*apply && !*status && !*rollback && *previous == "":
		res, err = u.ReconcileRollback()
	default:
		return nil, errors.New("choose exactly one of --check, --apply, --status, --rollback")
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}
