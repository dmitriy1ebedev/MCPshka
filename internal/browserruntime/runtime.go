// Package browserruntime adapts the pinned root-broker worker to durable jobs.
// Registration is separate from this adapter: an ordinary exec request must
// never select a privileged dispatch path merely by supplying a matching argv.
package browserruntime

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mcpshka/internal/brokerclient"
	"mcpshka/internal/browser"
	"mcpshka/internal/browserjob"
	"mcpshka/internal/jobs"
	"mcpshka/internal/trust"
)

const runtimeName = "mcpshka-browser/v1"

type binding struct {
	Kind    string             `json:"kind"`
	Request browserjob.Request `json:"request"`
}

type Runtime struct {
	call func(context.Context, string, ...string) ([]byte, error)
	read func(string, string) (browser.Result, error)
}

var _ jobs.ExternalRuntime = (*Runtime)(nil)

func New() *Runtime {
	return &Runtime{call: brokerclient.Run, read: browserjob.ReadResult}
}

func (r *Runtime) Name() string { return runtimeName }

func (r *Runtime) Match(command string, args []string, _ string) bool {
	_, ok := requestFor(command, args)
	return ok
}

func requestFor(command string, args []string) (browserjob.Request, bool) {
	if command != browserjob.WorkerExecutable || len(args) != 3 || args[0] != "browser-run" {
		return browserjob.Request{}, false
	}
	id := strings.TrimSuffix(filepath.Base(args[1]), ".json")
	path := filepath.Join(browser.StateDir, "specs", id+".json")
	q := browserjob.Request{ID: id, SHA256: args[2], TimeoutSeconds: 10}
	return q, args[1] == path && q.Validate() == nil
}

func (r *Runtime) Plan(_ string, command string, args []string, _ string, _ jobs.StartOptions) (json.RawMessage, error) {
	q, ok := requestFor(command, args)
	if !ok {
		return nil, errors.New("invalid isolated browser launch")
	}
	raw, err := browserjob.ReadPinnedSpec(args[1], q.SHA256)
	if err != nil {
		return nil, err
	}
	var spec browser.Spec
	if json.Unmarshal(raw, &spec) != nil || spec.ID != q.ID {
		return nil, errors.New("browser job spec identity mismatch")
	}
	q.TimeoutSeconds = int(spec.ProcessTimeout() / time.Second)
	if err := q.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(binding{Kind: runtimeName, Request: q})
}

func decode(raw json.RawMessage) (browserjob.Request, error) {
	var b binding
	if json.Unmarshal(raw, &b) != nil || b.Kind != runtimeName || b.Request.Validate() != nil {
		return browserjob.Request{}, errors.New("invalid durable browser binding")
	}
	return b.Request, nil
}

func (r *Runtime) broker(args ...string) (browserjob.Status, error) {
	budget := 5 * time.Second
	if len(args) > 0 && args[0] == "cancel" {
		budget = 9 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	raw, err := r.call(ctx, "browser-job", args...)
	if err != nil {
		return browserjob.Status{}, err
	}
	var s browserjob.Status
	if len(raw) > 2048 || json.Unmarshal(raw, &s) != nil || s.State == "" {
		return browserjob.Status{}, errors.New("invalid browser broker response")
	}
	return s, nil
}

func (r *Runtime) Start(raw json.RawMessage) error {
	q, err := decode(raw)
	if err != nil {
		return err
	}
	status, err := r.broker("start", q.ID, q.SHA256, strconv.Itoa(q.TimeoutSeconds))
	if err != nil {
		return err
	}
	if status.State != "accepted" && status.State != "busy" {
		return errors.New("browser launch unverified; do not resubmit")
	}
	return nil
}

func (r *Runtime) Observe(raw json.RawMessage, cancel bool) (jobs.ExternalObservation, error) {
	q, err := decode(raw)
	if err != nil {
		return jobs.ExternalObservation{}, err
	}
	s, err := r.broker("status", q.ID)
	if err != nil {
		return jobs.ExternalObservation{}, err
	}
	if s.State == "running" {
		if !cancel {
			return jobs.ExternalObservation{State: jobs.Running}, nil
		}
		stopped, err := r.broker("cancel", q.ID)
		if err != nil {
			return jobs.ExternalObservation{}, err
		}
		if stopped.State == "cancelling" {
			return jobs.ExternalObservation{State: jobs.Cancelling}, nil
		}
	}
	if s.State == "cancelling" && !s.ResourcesReleased {
		return jobs.ExternalObservation{State: jobs.Cancelling}, nil
	}
	if !s.ResourcesReleased {
		return jobs.ExternalObservation{State: jobs.Unknown, Error: "browser service completion not proven"}, nil
	}
	if s.State == "cancelled" {
		code := 130
		return jobs.ExternalObservation{State: jobs.Cancelled, ExitCode: &code, ResourcesReleased: true}, nil
	}
	if s.State == "busy" {
		code := 75
		return jobs.ExternalObservation{State: jobs.Failed, ExitCode: &code, ResourcesReleased: true, Error: "browser already running; retry with a new request after it completes"}, nil
	}
	if s.State == "timed_out" {
		// This denotes a verified systemd deadline, not an observed exit code.
		code := 124
		return jobs.ExternalObservation{State: jobs.TimedOut, ExitCode: &code, ResourcesReleased: true}, nil
	}
	if s.ExitCode == nil || (*s.ExitCode == 0 && s.State != "done") || (*s.ExitCode != 0 && s.State != "failed") {
		return jobs.ExternalObservation{}, errors.New("invalid terminal browser broker response")
	}
	final := jobs.ExternalObservation{State: jobs.Failed, ExitCode: s.ExitCode, ResourcesReleased: true}
	res, err := r.read(q.ID, q.SHA256)
	if err != nil {
		if *s.ExitCode == 0 {
			return jobs.ExternalObservation{}, errors.New("browser exit zero without pinned result")
		}
		final.Error = "browser failed without publishing a pinned result"
		return final, nil
	}
	if res.ID != q.ID || res.Trust != trust.Untrusted ||
		(*s.ExitCode == 0) != (res.State == "done") ||
		(*s.ExitCode == 3) != (res.State == "blocked") {
		return jobs.ExternalObservation{}, errors.New("browser result conflicts with broker exit")
	}
	payload, err := json.Marshal(res)
	if err != nil || len(payload) > browserjob.MaxResultBytes {
		return jobs.ExternalObservation{}, errors.New("invalid browser result output")
	}
	if *s.ExitCode == 0 {
		final.State = jobs.Done
	}
	final.Output = string(payload) + "\n"
	return final, nil
}
