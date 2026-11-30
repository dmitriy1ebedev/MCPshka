package rootbroker

import (
	"errors"
	"strconv"
)

const (
	totpSeedFile   = "/etc/mcpshka/totp.secret"
	totpLedgerFile = "/var/lib/mcpshka-executor/totp-ledger.json"
)

func validHex(v string, length int) bool {
	if len(v) != length {
		return false
	}
	for _, c := range v {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
func validHash(v string) bool { return validHex(v, 64) }

func validateTaskFields(id, scope, liveHash, stageHash string) error {
	if !validHex(id, 32) {
		return errors.New("invalid task id")
	}
	if scope != "homeassistant_automations" {
		return errors.New("unsupported root task scope")
	}
	if !validHash(liveHash) || !validHash(stageHash) {
		return errors.New("SHA-256 plan digests required")
	}
	return nil
}

func parseRootTaskArgs(args []string) (string, string, string, string, string, error) {
	if len(args) != 6 || args[0] != "authorize" {
		return "", "", "", "", "", errors.New("invalid authorization request")
	}
	if e := validateTaskFields(args[1], args[2], args[3], args[4]); e != nil {
		return "", "", "", "", "", e
	}
	if _, e := strconv.Atoi(args[5]); e != nil {
		return "", "", "", "", "", errors.New("six-digit verification code required")
	}
	return args[1], args[2], args[3], args[4], args[5], nil
}
