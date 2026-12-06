package rootbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"mcpshka/internal/failure"
	"mcpshka/internal/storagefabric"
)

func runStorage(ctx context.Context, args []string) ([]byte, error) {
	if _, err := storagefabric.ParseRequest(args); err != nil {
		return nil, err
	}
	if err := validateRootOwnedExecutable(storagefabric.Worker); err != nil {
		return nil, err
	}
	if err := validateRootOwnedTool(storagefabric.Rclone); err != nil {
		return nil, err
	}
	id := storagefabric.RandomID()
	argv := storagefabric.UnitArgs(id, false)
	// systemd creates private state directories before exposing them writable.
	pos := len(argv) - 2
	argv = append(argv[:pos], append([]string{"--property=StateDirectory=mcpshka-vault mcpshka-vault/storage mcpshka-storage mcpshka-storage/staging mcpshka-storage/backups", "--property=StateDirectoryMode=0700"}, argv[pos:]...)...)
	cmd := brokerCommand(ctx, "/usr/bin/systemd-run", argv...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/nonexistent", "LANG=C.UTF-8"}
	cmd.Stdin = strings.NewReader(args[0])
	var out limitedBuffer
	out.limit = 60000
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil || out.truncated {
		if failure.Details(err) != nil {
			return nil, err
		}
		msg, ok := bytes.CutPrefix(bytes.TrimSpace(out.Bytes()), []byte("storage-error: "))
		if !ok || out.truncated || len(msg) > 300 || bytes.ContainsAny(msg, "\n\r") {
			msg = []byte("or UNKNOWN; reconcile status")
		}
		return nil, errors.New("storage request failed: " + string(msg))
	}
	if !json.Valid(out.Bytes()) {
		return nil, errors.New("storage worker returned invalid response")
	}
	return out.Bytes(), nil
}
