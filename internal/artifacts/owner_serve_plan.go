package artifacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"path"
	"reflect"
	"strings"
)

const ownerServeMount = "/owner-artifacts"
const ownerServeBackend = "unix:" + ownerArtifactRun + "/owner-artifacts.sock"

type serveSnapshot map[string]any

func decodeOwnerServe(raw []byte, host string) (serveSnapshot, map[string]any, error) {
	name, port, err := net.SplitHostPort(host)
	if err != nil || port != "8448" || name != strings.ToLower(name) {
		return nil, nil, errors.New("owner Serve requires the registered HTTPS origin on 8448")
	}
	if _, err := NewPublicationVerifier("https://" + host); err != nil {
		return nil, nil, err
	}
	if len(raw) == 0 || len(raw) > 65536 {
		return nil, nil, errors.New("owner Serve snapshot missing or too large")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var snapshot serveSnapshot
	if err := dec.Decode(&snapshot); err != nil || snapshot == nil {
		return nil, nil, errors.New("invalid owner Serve snapshot")
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("unexpected owner Serve data")
	}
	for key, v := range snapshot {
		if v == nil {
			continue
		}
		switch key {
		case "Web", "TCP", "AllowFunnel", "Foreground", "Services":
			if _, ok := v.(map[string]any); !ok {
				return nil, nil, errors.New("unrecognized owner Serve configuration")
			}
		default:
			return nil, nil, errors.New("unrecognized owner Serve configuration")
		}
	}
	if foreground, _ := snapshot["Foreground"].(map[string]any); len(foreground) != 0 {
		return nil, nil, errors.New("foreground Serve makes the effective route uncertain")
	}
	funnels, _ := snapshot["AllowFunnel"].(map[string]any)
	for key, value := range funnels {
		on, ok := value.(bool)
		_, funnelPort, parse := net.SplitHostPort(key)
		if !ok || parse != nil || (on && funnelPort == port) {
			return nil, nil, errors.New("Funnel exclusion on owner Serve port not verified")
		}
	}
	if tcp, _ := snapshot["TCP"].(map[string]any); tcp[port] != nil {
		mode, ok := tcp[port].(map[string]any)
		if !ok || mode["HTTPS"] != true || len(mode) != 1 {
			return nil, nil, errors.New("owner Serve port is not a dedicated HTTPS listener")
		}
	}
	web, _ := snapshot["Web"].(map[string]any)
	for key := range web {
		_, webPort, parse := net.SplitHostPort(key)
		if parse != nil || (webPort == port && key != host) {
			return nil, nil, errors.New("owner Serve hostname on port is ambiguous")
		}
	}
	listener, _ := web[host].(map[string]any)
	handlers, ok := listener["Handlers"].(map[string]any)
	if !ok {
		return nil, nil, errors.New("registered owner Serve HTTPS listener does not exist")
	}
	return snapshot, handlers, nil
}

// ValidateOwnerServeBaseline is read-only. It does not attest the owner's
// identity or tailnet ACL. Those require independent runtime checks.
func ValidateOwnerServeBaseline(raw []byte, host string) error {
	_, mounts, err := decodeOwnerServe(raw, host)
	if err != nil {
		return err
	}
	for mount := range mounts {
		decoded, err := url.PathUnescape(mount)
		if err != nil || !strings.HasPrefix(decoded, "/") {
			return errors.New("unrecognized existing Serve mount")
		}
		canonical := path.Clean(decoded)
		if canonical == ownerServeMount || strings.HasPrefix(canonical, ownerServeMount+"/") {
			return errors.New("owner artifact route conflicts with an existing mount")
		}
	}
	return nil
}

// VerifyOwnerServeRouteDelta accepts exactly one added fixed Unix socket
// proxy. It rejects changes to existing mounts, ports, services or Funnel.
func VerifyOwnerServeRouteDelta(before, after []byte, host string) error {
	if err := ValidateOwnerServeBaseline(before, host); err != nil {
		return err
	}
	old, _, err := decodeOwnerServe(before, host)
	if err != nil {
		return err
	}
	current, mounts, err := decodeOwnerServe(after, host)
	if err != nil {
		return err
	}
	entry, ok := mounts[ownerServeMount].(map[string]any)
	if !ok || len(entry) != 1 || entry["Proxy"] != ownerServeBackend {
		return errors.New("expected fixed owner Serve Unix proxy not found")
	}
	delete(mounts, ownerServeMount)
	if !reflect.DeepEqual(old, current) {
		return errors.New("existing Serve configuration changed")
	}
	return nil
}


// PlanOwnerServeRoute produces the exact single-mount update without applying
// it. A caller must bind the original daemon ETag and both snapshots to its
// approved operation. It must not use this snapshot with an unconditional set.
func PlanOwnerServeRoute(before []byte, host string) ([]byte, error) {
	if err := ValidateOwnerServeBaseline(before, host); err != nil {
		return nil, err
	}
	config, mounts, err := decodeOwnerServe(before, host)
	if err != nil {
		return nil, err
	}
	mounts[ownerServeMount] = map[string]any{"Proxy": ownerServeBackend}
	after, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	if err := VerifyOwnerServeRouteDelta(before, after, host); err != nil {
		return nil, err
	}
	return after, nil
}

// PlanOwnerServeRollback only proposes removing the exact applied mount if
// the full live snapshot still matches the approved result. Drift requires
// reconciliation; it must never be overwritten by restoring an old snapshot.
func PlanOwnerServeRollback(before, live []byte, host string) ([]byte, error) {
	if err := VerifyOwnerServeRouteDelta(before, live, host); err != nil {
		return nil, err
	}
	return bytes.Clone(before), nil
}
