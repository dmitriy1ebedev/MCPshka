package browserjob

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"mcpshka/internal/browser"
	"mcpshka/internal/trust"
)

// Keep a complete payload within the jobs log budget, including the envelope.
const MaxResultBytes = 60 << 10

type resultEnvelope struct {
	SpecSHA256 string         `json:"spec_sha256"`
	Result     browser.Result `json:"result"`
}

// WriteResult is for the pinned worker, after its cgroup and spec checks.
func WriteResult(id, pin string, res browser.Result) error {
	return writeResult(filepath.Join(browser.StateDir, "results"), id, pin, res)
}

// ReadResult reads untrusted page data, not proof of systemd completion.
func ReadResult(id, pin string) (browser.Result, error) {
	return readResult(filepath.Join(browser.StateDir, "results"), id, pin)
}

func verifyResult(id, pin string, res browser.Result) error {
	if !browser.ValidID(id) || !digestPattern.MatchString(pin) || res.ID != id || res.Trust != trust.Untrusted {
		return errors.New("invalid browser result identity or trust")
	}
	switch res.State {
	case "done", "blocked", "failed", "off_site":
		return nil
	default:
		return errors.New("invalid browser result state")
	}
}

func verifyResultsDir(dir string) error {
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || !st.IsDir() || st.Mode().Perm() != 0700 {
		return errors.New("unsafe browser results directory")
	}
	return nil
}

func writeResult(dir, id, pin string, res browser.Result) error {
	if err := verifyResult(id, pin, res); err != nil {
		return err
	}
	raw, err := json.Marshal(resultEnvelope{SpecSHA256: pin, Result: res})
	if err != nil || len(raw) > MaxResultBytes {
		return errors.New("browser result exceeded write budget")
	}
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := verifyResultsDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".browser-result-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(raw); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Unlike rename, link cannot overwrite an existing job result.
	if err := os.Link(tmp.Name(), filepath.Join(dir, id+".json")); err != nil {
		return err
	}
	fd, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer fd.Close()
	return fd.Sync()
}

func readResult(dir, id, pin string) (browser.Result, error) {
	if !browser.ValidID(id) || !digestPattern.MatchString(pin) {
		return browser.Result{}, errors.New("invalid browser result request")
	}
	if err := verifyResultsDir(dir); err != nil {
		return browser.Result{}, err
	}
	fd, err := syscall.Open(filepath.Join(dir, id+".json"), syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return browser.Result{}, err
	}
	f := os.NewFile(uintptr(fd), "browser-result")
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return browser.Result{}, err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() < 1 || st.Size() > MaxResultBytes {
		return browser.Result{}, errors.New("unsafe browser result file")
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxResultBytes+1))
	if err != nil || len(raw) > MaxResultBytes {
		return browser.Result{}, errors.New("browser result exceeded read budget")
	}
	var env resultEnvelope
	if json.Unmarshal(raw, &env) != nil || env.SpecSHA256 != pin {
		return browser.Result{}, errors.New("invalid or unbound browser result")
	}
	if err := verifyResult(id, pin, env.Result); err != nil {
		return browser.Result{}, err
	}
	return env.Result, nil
}
