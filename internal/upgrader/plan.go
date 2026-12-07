// Package upgrader is the Go port of packaging/native/coordinated-upgrade.py
// (0.27.0 R-7): the one-shot paired controller+broker install with durable
// journal, backups and verified rollback. It reads the same plan and writes
// the same journal (mcpshka.paired-upgrade-audit/v1), so status, Python and
// Go recover each other's operations during the switch-over.
package upgrader

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

// Paths are the fixed host locations; tests point them at a temp tree.
type Paths struct {
	Bin, Root, Lock                         string
	Controller, Broker                      string
	Helper, Gate, Guarded                   string
	GateSource, GuardedSource               string
	BrokerResources, TunnelDropIn, HeavyDir string
	Session                                 string
}

// Host is production.
var Host = Paths{
	Bin:             "/root/repos/mcpshka/bin",
	Root:            "/var/lib/mcpshka-executor",
	Lock:            "/run/mcpshka-self-deploy.lock",
	Controller:      "/usr/local/bin/mcpshka",
	Broker:          "/usr/local/libexec/mcpshka-broker",
	Helper:          "/usr/local/libexec/mcpshka-coordinated-upgrade",
	Gate:            "/usr/local/libexec/mcpshka-self-deploy",
	Guarded:         "/usr/local/libexec/mcpshka-self-deploy-guarded",
	GateSource:      "/root/repos/mcpshka/packaging/native/release-gate.py",
	GuardedSource:   "/root/repos/mcpshka/packaging/native/self-deploy.sh",
	BrokerResources: "/etc/systemd/system/mcpshka-broker.service.d/90-mcpshka-release-resources.conf",
	TunnelDropIn:    "/etc/systemd/system/mcpshka-tunnel.service.d/50-mcpshka-independent.conf",
	HeavyDir:        "/var/lib/mcpshka/heavy-queue",
	Session:         "/var/lib/mcpshka-executor/admin-session-current.json",
}

func (p Paths) Audit() string { return filepath.Join(p.Root, "coordinated-upgrades") }
func (p Paths) PlanFile(version string) string {
	return filepath.Join(p.Bin, "mcpshka-coordinated-release-"+version+".json")
}
func (p Paths) RollbackReference() string { return p.Controller + ".previous" }

const (
	Tunnel        = "mcpshka-tunnel.service"
	PlanSchema    = "mcpshka.coordinated-upgrade/v1"
	JournalSchema = "mcpshka.paired-upgrade-audit/v1"
)

// Writers stop before the swap; Services must all run afterwards.
var (
	Writers  = []string{"mcpshka-broker.service", "mcpshka.service"}
	Services = []string{"mcpshka-broker.service", "mcpshka.service", Tunnel}
)

var (
	BrokerResourceText = []byte("[Service]\nCPUQuota=100%\nCPUWeight=400\nIOWeight=400\nTasksMax=96\nReadWritePaths=-/var/lib/mcpshka-ci-scratch\n")
	brokerResourceShow = map[string]string{"CPUQuotaPerSecUSec": "1s", "CPUWeight": "400", "IOWeight": "400", "TasksMax": "96"}
	TunnelDropInText   = []byte("# Written by the coordinated upgrade (0.27.0 R-3): a release restarts the\n# writers, the owner's tunnel must survive it.\n[Unit]\nRequires=\nBindsTo=\nPartOf=\nWants=mcpshka.service network-online.target\n")
)

var (
	VersionRE = regexp.MustCompile(`^0\.[0-9]{1,3}\.[0-9]{1,6}$`)
	hex32     = regexp.MustCompile(`^[a-f0-9]{32}$`)
	hex40     = regexp.MustCompile(`^[a-f0-9]{40}$`)
	hex64     = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// Hold marks a refusal that needs inspection, like the Python ": HOLD".
func Hold(format string, a ...any) error { return fmt.Errorf(format+": HOLD", a...) }

// Plan is the fixed release plan written by releaseapply.Stage.
type Plan struct {
	Schema              string `json:"schema"`
	OperationID         string `json:"operation_id"`
	Version             string `json:"version"`
	CurrentVersion      string `json:"current_version"`
	CIRun               int64  `json:"ci_run"`
	SourceTree          string `json:"source_tree"`
	Controller          string `json:"controller_sha256"`
	Broker              string `json:"broker_sha256"`
	CurrentController   string `json:"current_controller_sha256"`
	CurrentBroker       string `json:"current_broker_sha256"`
	ControllerCandidate string `json:"controller_candidate"`
	BrokerCandidate     string `json:"broker_candidate"`
	HelperSHA           string `json:"helper_sha256"`
	GateSHA             string `json:"gate_sha256"`
	GuardedSHA          string `json:"guarded_helper_sha256"`
	CurrentGateSHA      string `json:"current_gate_sha256"`
	CurrentGuardedSHA   string `json:"current_guarded_sha256"`
}

var planFields = []string{"schema", "operation_id", "version", "current_version", "ci_run", "source_tree",
	"controller_sha256", "broker_sha256", "current_controller_sha256", "current_broker_sha256",
	"controller_candidate", "broker_candidate", "helper_sha256", "gate_sha256", "guarded_helper_sha256",
	"current_gate_sha256", "current_guarded_sha256"}

func SHA(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// ParsePlan refuses duplicate, missing or extra fields and every unpinned value.
func (p Paths) ParsePlan(raw []byte) (Plan, error) {
	var fields map[string]json.RawMessage
	if err := strictObject(raw, &fields); err != nil {
		return Plan{}, err
	}
	if len(fields) != len(planFields) {
		return Plan{}, errors.New("invalid fixed plan")
	}
	for _, f := range planFields {
		if _, ok := fields[f]; !ok {
			return Plan{}, errors.New("invalid fixed plan")
		}
	}
	var pl Plan
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pl); err != nil || pl.Schema != PlanSchema {
		return Plan{}, errors.New("invalid fixed plan")
	}
	if ci := string(fields["ci_run"]); ci != strconv.FormatInt(pl.CIRun, 10) || pl.CIRun < 0 {
		return Plan{}, errors.New("unverified source")
	}
	if !hex32.MatchString(pl.OperationID) || !VersionRE.MatchString(pl.Version) || !VersionRE.MatchString(pl.CurrentVersion) || pl.Version == pl.CurrentVersion {
		return Plan{}, errors.New("invalid operation/version")
	}
	if !hex40.MatchString(pl.SourceTree) {
		return Plan{}, errors.New("unverified source")
	}
	for _, v := range []string{pl.Controller, pl.Broker, pl.CurrentController, pl.CurrentBroker} {
		if !hex64.MatchString(v) {
			return Plan{}, errors.New("invalid binary pin")
		}
	}
	for _, v := range []string{pl.HelperSHA, pl.GateSHA, pl.GuardedSHA, pl.CurrentGateSHA, pl.CurrentGuardedSHA} {
		if !hex64.MatchString(v) {
			return Plan{}, errors.New("untrusted root helper pin")
		}
	}
	if pl.ControllerCandidate != filepath.Join(p.Bin, "mcpshka-"+pl.Version+"."+pl.Controller[:12]+".candidate") ||
		pl.BrokerCandidate != filepath.Join(p.Bin, "mcpshka-broker-"+pl.Version+"."+pl.Broker[:12]+".candidate") {
		return Plan{}, errors.New("unpinned image path")
	}
	return pl, nil
}

// strictObject decodes one JSON object and refuses duplicate keys.
func strictObject(raw []byte, out *map[string]json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return errors.New("invalid fixed plan")
	}
	m := map[string]json.RawMessage{}
	for dec.More() {
		k, err := dec.Token()
		key, ok := k.(string)
		if err != nil || !ok {
			return errors.New("invalid fixed plan")
		}
		if _, dup := m[key]; dup {
			return Hold("duplicate field")
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return errors.New("invalid fixed plan")
		}
		m[key] = v
	}
	if _, err := dec.Token(); err != nil {
		return errors.New("invalid fixed plan")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("invalid fixed plan")
	}
	*out = m
	return nil
}

// owner < 0 means any owner (still not world-writable).
const anyOwner = -1

// Read is the Python read(): a regular, single-link, bounded file whose
// identity did not change while it was read; with owner set, also owned by it
// and not group/world-writable.
func Read(path string, owner int, limit int64) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var a, c syscall.Stat_t
	if err := syscall.Fstat(fd, &a); err != nil {
		return nil, err
	}
	if a.Mode&syscall.S_IFMT != syscall.S_IFREG || a.Nlink != 1 || a.Size <= 0 || a.Size > limit || a.Mode&0o002 != 0 ||
		(owner >= 0 && (a.Uid != uint32(owner) || a.Mode&0o022 != 0)) {
		return nil, Hold("unsafe binary/manifest")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if err := syscall.Fstat(fd, &c); err != nil {
		return nil, err
	}
	if int64(len(b)) != a.Size || a.Dev != c.Dev || a.Ino != c.Ino || a.Mtim != c.Mtim || a.Ctim != c.Ctim {
		return nil, Hold("changed input")
	}
	return b, nil
}
