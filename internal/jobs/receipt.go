package jobs

import (
	"encoding/json"
	"errors"
	"time"
)

// Receipt is what a reaped job leaves behind for acceptance evidence. MCP-296:
// the reaper deleted metadata with the scratch, so phase checkpoints citing
// jobs of 28.10 could never be re-examined.
type Receipt struct {
	ID         string    `json:"id"`
	Workdir    string    `json:"workdir"`
	Command    string    `json:"command"`
	Args       []string  `json:"args,omitempty"`
	State      State     `json:"state"`
	ExitCode   *int      `json:"exit_code,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Commit     string    `json:"commit,omitempty"`
}

const receiptPrefix = "job-receipts/"

// ErrNoReceipt: neither the job nor its receipt is kept.
var ErrNoReceipt = errors.New("EVIDENCE_UNAVAILABLE: job and its receipt are gone")

func receiptOf(j *Job) Receipt {
	r := Receipt{ID: j.ID, Workdir: j.Workdir, Command: j.Command, State: j.State, ExitCode: j.ExitCode, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt}
	for i, a := range j.Args {
		if i == 16 {
			break
		}
		if len(a) > 256 {
			a = a[:256]
		}
		r.Args = append(r.Args, a)
	}
	if j.External != nil {
		var b struct {
			Commit string `json:"commit"`
		}
		if json.Unmarshal(j.External.Binding, &b) == nil {
			r.Commit = b.Commit
		}
	}
	return r
}

func (m *Manager) keepReceipt(j *Job) error {
	if m.database == nil {
		return nil
	}
	raw, err := json.Marshal(receiptOf(j))
	if err != nil {
		return err
	}
	return m.database.Put(receiptPrefix+j.ID, raw)
}

// JobReceipt returns the receipt of a live or reaped job.
func (m *Manager) JobReceipt(id string) (Receipt, error) {
	m.mu.RLock()
	j, ok := m.jobs[id]
	var live Receipt
	if ok && isTerminal(j.State) {
		live = receiptOf(j)
	}
	m.mu.RUnlock()
	if ok {
		if live.ID == "" {
			return Receipt{}, errors.New("job " + id + " is not finished")
		}
		return live, nil
	}
	if m.database == nil {
		return Receipt{}, ErrNoReceipt
	}
	raw, err := m.database.Get(receiptPrefix + id)
	if err != nil || len(raw) == 0 {
		return Receipt{}, ErrNoReceipt
	}
	var r Receipt
	if json.Unmarshal(raw, &r) != nil || r.ID != id {
		return Receipt{}, ErrNoReceipt
	}
	return r, nil
}
