package browserjob

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"mcpshka/internal/browser"
)

const WorkerExecutable = "/usr/local/bin/mcpshka"

// Keep an immutable start fence even if systemd's acknowledgement is lost.
// Stop admitting jobs rather than evict a fence and risk replay. Retention
// and collection belong to the controller's durable job integration.
const maxStartFences = 1024

var fenceMu sync.Mutex

// Transport is called only by the authenticated controller's root broker.
type Transport struct {
	StateDir  string
	Exec      func(context.Context, string, ...string) ([]byte, error)
	populated func(string) (bool, bool)
}

func (t Transport) Dispatch(ctx context.Context, args []string) (Status, error) {
	if len(args) < 2 || !browser.ValidID(args[1]) || t.Exec == nil {
		return Status{}, errors.New("invalid browser job request")
	}
	id := args[1]
	switch args[0] {
	case "start":
		if len(args) != 4 {
			return Status{}, errors.New("browser start requires id, digest and timeout")
		}
		seconds, err := strconv.Atoi(args[3])
		if err != nil || args[3] != strconv.Itoa(seconds) {
			return Status{}, errors.New("invalid browser timeout")
		}
		request := Request{ID: id, SHA256: args[2], TimeoutSeconds: seconds}
		argv, err := request.UnitArgs()
		if err != nil {
			return Status{}, err
		}
		replay, err := t.fenceStart(id, args[2]+" "+args[3]+"\n")
		if err != nil {
			return Status{}, err
		}
		if replay {
			return Status{State: "start_unverified"}, nil
		}
		if _, err := t.Exec(ctx, "/usr/bin/systemd-run", argv...); err != nil {
			// This request may have reached systemd. The fence is never
			// removed here; only status may reconcile it.
			return Status{State: "start_unverified"}, nil
		}
		return Status{State: "accepted"}, nil
	case "status", "cancel":
		if len(args) != 2 {
			return Status{}, errors.New("browser status/cancel requires only an id")
		}
	default:
		return Status{}, errors.New("unsupported browser job operation")
	}
	if err := t.ensurePrivateDir(); err != nil {
		return Status{}, err
	}
	if _, err := t.readFence(id); errors.Is(err, os.ErrNotExist) {
		return Status{State: "unknown"}, nil
	} else if err != nil {
		return Status{}, err
	}
	if receipt, found, err := t.terminalReceipt(id); err != nil || found {
		return receipt, err
	}
	raw, err := t.Exec(ctx, "/usr/bin/systemctl", "show",
		"--property=Id,Transient,InvocationID,LoadState,ActiveState,SubState,ControlGroup,Result,ExecMainCode,ExecMainStatus",
		unitFor(id))
	if err != nil {
		return Status{State: "unknown"}, nil
	}
	props, err := parseProperties(string(raw))
	if err != nil {
		return Status{}, err
	}
	group := props["ControlGroup"]
	invocation := props["InvocationID"]
	if props["LoadState"] != "loaded" || props["Id"] != unitFor(id) ||
		props["Transient"] != "yes" || !invocationPattern.MatchString(invocation) ||
		invocation == strings.Repeat("0", 32) || (group != "" && group != cgroupFor(id)) {
		return Status{State: "unknown"}, nil
	}
	if group == cgroupFor(id) {
		if err := t.storeOnce(id+".invocation", []byte(invocation)); err != nil {
			return Status{}, err
		}
	} else {
		// Once systemd has dropped the group, match a previously witnessed
		// invocation before trusting any remaining unit properties.
		witness, err := t.readRecord(id+".invocation", 32)
		if errors.Is(err, os.ErrNotExist) {
			return Status{State: "unknown"}, nil
		}
		if err != nil {
			return Status{}, err
		}
		if string(witness) != invocation {
			return Status{State: "unknown"}, nil
		}
		props["ControlGroup"] = cgroupFor(id)
	}
	if args[0] == "cancel" {
		if group == "" {
			return Status{State: "cancel_unverified"}, nil
		}
		if _, err := t.Exec(ctx, "/usr/bin/systemctl", "stop", "--no-block", unitFor(id)); err != nil {
			return Status{State: "cancel_unverified"}, nil
		}
		return Status{State: "cancelling"}, nil
	}
	observeGroup := t.populated
	if observeGroup == nil {
		observeGroup = groupPopulated
	}
	populated, known := observeGroup(id)
	if !known {
		return Status{State: "unknown"}, nil
	}
	status := classifyStatus(id, props, populated)
	if status.ResourcesReleased {
		if err := t.recordTerminal(id, status); err != nil {
			return Status{}, err
		}
	}
	return status, nil
}

func (t Transport) ensurePrivateDir() error {
	if err := os.Mkdir(t.StateDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(t.StateDir)
	if err != nil {
		return err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("unsafe browser transport state directory")
	}
	return nil
}

func (t Transport) readFence(id string) ([]byte, error) {
	path := filepath.Join(t.StateDir, id)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 80 {
		return nil, errors.New("unsafe browser start fence")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	contents, newline := strings.CutSuffix(string(raw), "\n")
	digest, budget, split := strings.Cut(contents, " ")
	seconds, parseErr := strconv.Atoi(budget)
	if !newline || !split || parseErr != nil || budget != strconv.Itoa(seconds) ||
		(Request{ID: id, SHA256: digest, TimeoutSeconds: seconds}).Validate() != nil {
		return nil, errors.New("invalid or incomplete browser start fence")
	}
	return raw, nil
}

func (t Transport) fenceStart(id, value string) (bool, error) {
	fenceMu.Lock()
	defer fenceMu.Unlock()
	if err := t.ensurePrivateDir(); err != nil {
		return false, err
	}
	if raw, err := t.readFence(id); err == nil {
		if string(raw) != value {
			return false, errors.New("browser job id already reserved for different input")
		}
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	dir, err := os.Open(t.StateDir)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	count := 0
	for {
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			if browser.ValidID(name) {
				count++
			}
		}
		if count >= maxStartFences {
			return false, errors.New("browser start fence capacity reached")
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false, err
		}
	}
	f, err := os.OpenFile(filepath.Join(t.StateDir, id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if _, err := f.WriteString(value); err != nil {
		return false, err
	}
	if err := f.Sync(); err != nil {
		return false, err
	}
	return false, dir.Sync()
}

func groupPopulated(id string) (bool, bool) {
	raw, err := os.ReadFile("/sys/fs/cgroup" + cgroupFor(id) + "/cgroup.events")
	if errors.Is(err, os.ErrNotExist) {
		// The kernel removed the exact cgroup. Only an independent,
		// explicit systemd terminal state may turn this into success.
		return false, true
	}
	if err != nil {
		return false, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		switch line {
		case "populated 0":
			return false, true
		case "populated 1":
			return true, true
		}
	}
	return false, false
}
