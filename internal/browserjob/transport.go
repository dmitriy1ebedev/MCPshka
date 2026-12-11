package browserjob

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"mcpshka/internal/browser"
	"mcpshka/internal/heavyqueue"
)

const WorkerExecutable = "/usr/local/bin/mcpshka"

// Keep an immutable start fence even if systemd's acknowledgement is lost.
// Stop admitting jobs rather than evict a fence and risk replay. Retention
// and collection belong to the controller's durable job integration.
const maxStartFences = 1024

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
	lock, err := t.lockTransport()
	if err != nil {
		return Status{}, err
	}
	defer lock.Close()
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
		state, err := t.reserveStart(id, args[2]+" "+args[3]+"\n")
		if err != nil {
			return Status{}, err
		}
		if state != "" {
			return Status{State: state}, nil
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
	if _, err := t.readRecord(id+".busy", 80); err == nil {
		return Status{State: "busy", ResourcesReleased: true}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Status{}, err
	}
	fence, err := t.readFence(id)
	if errors.Is(err, os.ErrNotExist) {
		return Status{State: "unknown"}, nil
	} else if err != nil {
		return Status{}, err
	}
	if receipt, found, err := t.terminalReceipt(id); err != nil || found {
		return receipt, err
	}
	observeGroup := t.populated
	if observeGroup == nil {
		observeGroup = groupPopulated
	}
	if _, err := t.readRecord(id+".stop-ack", 32); err == nil {
		if populated, known := observeGroup(id); !known || populated {
			return Status{State: "cancelling"}, nil
		}
		status := Status{State: "cancelled", ResourcesReleased: true}
		return status, t.recordTerminal(id, status)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Status{}, err
	}
	raw, err := t.Exec(ctx, "/usr/bin/systemctl", "show",
		"--property=Id,Description,Slice,Transient,InvocationID,LoadState,ActiveState,SubState,ControlGroup,Result,ExecMainCode,ExecMainStatus",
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
			// A fast worker may finish before the first status call. In
			// this case use the broker-pinned transient unit description
			// and systemd's explicit Slice as independent identity facts.
			digest, _, _ := strings.Cut(string(fence), " ")
			if props["Description"] != pinnedDescription(id, digest) || props["Slice"] != heavyqueue.HeavySlice {
				return Status{State: "unknown"}, nil
			}
		} else if err != nil {
			return Status{}, err
		} else if string(witness) != invocation {
			return Status{State: "unknown"}, nil
		}
		props["ControlGroup"] = cgroupFor(id)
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
		return status, nil
	}
	if args[0] == "cancel" {
		if group == "" || status.State != "running" {
			return Status{State: "cancel_unverified"}, nil
		}
		if err := t.storeOnce(id+".stop-intent", []byte(invocation)); err != nil {
			return Status{}, err
		}
		// Stop is synchronous: acknowledgement proves the exact stop job
		// settled. An empty cgroup must still be observed independently.
		if _, err := t.Exec(ctx, "/usr/bin/systemctl", "stop", unitFor(id)); err != nil {
			return Status{State: "cancel_unverified"}, nil
		}
		if err := t.storeOnce(id+".stop-ack", []byte(invocation)); err != nil {
			return Status{}, err
		}
		return Status{State: "cancelling"}, nil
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

func (t Transport) lockTransport() (*os.File, error) {
	if err := t.ensurePrivateDir(); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(filepath.Join(t.StateDir, ".dispatch.lock"), syscall.O_RDWR|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CREAT, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "browser-dispatch")
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		f.Close()
		return nil, errors.New("unsafe browser dispatch lock")
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("browser broker dispatch already in progress")
	}
	return f, nil
}

func (t Transport) reserveStart(id, value string) (string, error) {
	if raw, err := t.readFence(id); err == nil {
		if string(raw) != value {
			return "", errors.New("browser job id already reserved for different input")
		}
		return "start_unverified", nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if raw, err := t.readRecord(id+".busy", 80); err == nil {
		if string(raw) != value {
			return "", errors.New("browser job id already reserved for different input")
		}
		return "busy", nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	dir, err := os.Open(t.StateDir)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	count := 0
	occupied := false
	for {
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			if browser.ValidID(name) {
				count++
				_, found, readErr := t.terminalReceipt(name)
				if readErr != nil {
					return "", readErr
				}
				occupied = occupied || !found
			} else if base, ok := strings.CutSuffix(name, ".busy"); ok && browser.ValidID(base) {
				count++
			}
		}
		if count >= maxStartFences {
			return "", errors.New("browser start fence capacity reached")
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if occupied {
		return "busy", t.storeOnce(id+".busy", []byte(value))
	}
	return "", t.storeOnce(id, []byte(value))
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

func pinnedDescription(id, digest string) string {
	return "MCPshka browser " + id + " " + digest
}
