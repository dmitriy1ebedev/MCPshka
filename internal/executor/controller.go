// Package executor records launch admission before any process is started.
// The database is a trusted-controller store, never worker-writable authority.
package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mcpshka/internal/heavyqueue"
	"mcpshka/internal/statestore"
	"os"
	"regexp"
	"time"
)

var ErrHold = errors.New("executor HOLD: admission or fencing unverified")
var idPattern = regexp.MustCompile("^[0-9a-f]{32}$")

type Pin struct {
	PermitID    string `json:"permit_id"`
	LeaseID     string `json:"lease_id"`
	Generation  uint64 `json:"generation"`
	ExecutionID string `json:"execution_id"`
}
type Identity struct {
	BootID       string `json:"boot_id"`
	InvocationID string `json:"invocation_id"`
	Cgroup       string `json:"cgroup"`
	CgroupDevice uint64 `json:"cgroup_device"`
	CgroupInode  uint64 `json:"cgroup_inode"`
	PID          int    `json:"pid"`
	StartTicks   uint64 `json:"start_ticks"`
}
type Launch struct {
	ID       string    `json:"id"`
	State    string    `json:"state"`
	Identity *Identity `json:"identity,omitempty"`
}
type Snapshot struct {
	Queue      *heavyqueue.Status `json:"queue,omitempty"`
	CreatedAt  time.Time          `json:"created_at,omitempty"`
	NextAction string             `json:"next_action,omitempty"`
	Pin        Pin                `json:"pin"`
	Revision   uint64             `json:"revision"`
	State      string             `json:"state"`
	Launches   []Launch           `json:"launches"`
	Result     *ExecutionResult   `json:"result,omitempty"`
	Source     *SourceSnapshot    `json:"source,omitempty"`
}
type Controller struct {
	db        *statestore.DB
	authority bool
}

func New(db *statestore.DB) *Controller { return &Controller{db: db} }
func validPin(p Pin) bool {
	return idPattern.MatchString(p.PermitID) && idPattern.MatchString(p.LeaseID) && p.Generation > 0 && idPattern.MatchString(p.ExecutionID)
}
func generationKey(p Pin) string {
	return fmt.Sprintf("executor/generations/%s-%d.json", p.LeaseID, p.Generation)
}
func key(p Pin) string { return "executor/permits/" + p.PermitID + ".json" }
func (c *Controller) Create(p Pin) error {
	if c.db == nil || !validPin(p) {
		return ErrHold
	}
	binding, _ := json.Marshal(p)
	ok, e := c.db.PutIfAbsent(generationKey(p), binding)
	if e != nil {
		return e
	}
	if !ok {
		return ErrHold
	}
	b, _ := json.Marshal(Snapshot{CreatedAt: time.Now().UTC(), Pin: p, Revision: 1, State: "ACTIVE", Launches: []Launch{}})
	ok, e = c.db.PutIfAbsent(key(p), b)
	if e != nil {
		return e
	}
	if !ok {
		return ErrHold
	}
	return nil
}
func (c *Controller) read(ctx context.Context, p Pin) (Snapshot, []byte, error) {
	if c.db == nil || !validPin(p) {
		return Snapshot{}, nil, ErrHold
	}
	binding, e := c.db.GetContext(ctx, generationKey(p))
	if errors.Is(e, os.ErrNotExist) {
		return Snapshot{}, nil, ErrHold
	}
	if e != nil {
		return Snapshot{}, nil, e
	}
	var bound Pin
	if json.Unmarshal(binding, &bound) != nil || bound != p {
		return Snapshot{}, nil, ErrHold
	}
	b, e := c.db.GetContext(ctx, key(p))
	if e != nil {
		return Snapshot{}, nil, e
	}
	var s Snapshot
	if json.Unmarshal(b, &s) != nil || s.Pin != p || s.Revision == 0 || len(s.Launches) > 1 {
		return Snapshot{}, nil, ErrHold
	}
	switch s.State {
	case "ACTIVE", "REVOKING", "FENCED":
	default:
		return Snapshot{}, nil, ErrHold
	}
	seen := map[string]bool{}
	for _, l := range s.Launches {
		if !idPattern.MatchString(l.ID) || seen[l.ID] {
			return Snapshot{}, nil, ErrHold
		}
		seen[l.ID] = true
		switch l.State {
		case "LAUNCH_INTENT":
			if l.Identity != nil {
				return Snapshot{}, nil, ErrHold
			}
		case "ABANDONED":
			if s.State != "FENCED" || l.Identity != nil {
				return Snapshot{}, nil, ErrHold
			}
		case "REGISTERED", "FENCED":
			if l.Identity == nil || !validIdentity(*l.Identity) || l.Identity.Cgroup != "/system.slice/mcpshka-executor-"+l.ID+".service" {
				return Snapshot{}, nil, ErrHold
			}
		default:
			return Snapshot{}, nil, ErrHold
		}
		if s.State == "FENCED" && l.State != "FENCED" && l.State != "ABANDONED" {
			return Snapshot{}, nil, ErrHold
		}
	}
	return s, b, nil
}
func (c *Controller) Inspect(ctx context.Context, p Pin) (Snapshot, error) {
	s, _, e := c.read(ctx, p)
	if e == nil {
		e = c.attachResult(ctx, &s)
	}
	return s, e
}
func (c *Controller) change(ctx context.Context, p Pin, f func(*Snapshot) error) error {
	for range 16 {
		if e := ctx.Err(); e != nil {
			return e
		}
		s, b, e := c.read(ctx, p)
		if e != nil {
			return e
		}
		if e = f(&s); e != nil {
			return e
		}
		if s.Revision == ^uint64(0) {
			return ErrHold
		}
		s.Revision++
		n, e := json.Marshal(s)
		if e != nil {
			return e
		}
		ok, e := c.db.Replace(key(p), b, n)
		if e != nil {
			return e
		}
		if ok {
			return nil
		}
	}
	return fmt.Errorf("%w: concurrent transition budget", ErrHold)
}

// Reserve is persisted BEFORE requesting systemd start. An ambiguous start must
// not be retried: its unresolved intent remains visible across restart.
func (c *Controller) Reserve(ctx context.Context, p Pin, id string) error {
	if c.db == nil || !validPin(p) || !idPattern.MatchString(id) {
		return ErrHold
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	binding, _ := json.Marshal(p)
	ok, e := c.db.PutIfAbsent("executor/launches/"+id+".json", binding)
	if e != nil {
		return e
	}
	if !ok {
		return ErrHold
	}
	return c.change(ctx, p, func(s *Snapshot) error {
		if s.State != "ACTIVE" || len(s.Launches) > 0 {
			return fmt.Errorf("%w: launch requires ACTIVE permit without prior launch", ErrHold)
		}
		for _, l := range s.Launches {
			if l.ID == id {
				return ErrHold
			}
		}
		s.Launches = append(s.Launches, Launch{ID: id, State: "LAUNCH_INTENT"})
		return nil
	})
}
func (c *Controller) Close(ctx context.Context, p Pin) error {
	return c.change(ctx, p, func(s *Snapshot) error {
		if s.State == "FENCED" {
			return fmt.Errorf("%w: permit already FENCED", ErrHold)
		}
		s.State = "REVOKING"
		return nil
	})
}

// CompleteFence cannot turn unresolved or registered launches into proof.
func (c *Controller) CompleteFence(ctx context.Context, p Pin) error {
	return c.change(ctx, p, func(s *Snapshot) error {
		if s.State != "REVOKING" {
			return fmt.Errorf("%w: fence requires REVOKING permit", ErrHold)
		}
		for _, l := range s.Launches {
			if l.State != "FENCED" {
				return fmt.Errorf("%w: fence: launch not fenced", ErrHold)
			}
		}
		s.State = "FENCED"
		return nil
	})
}
func validIdentity(i Identity) bool {
	return regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$").MatchString(i.BootID) && idPattern.MatchString(i.InvocationID) && i.PID > 0 && i.StartTicks > 0 && i.CgroupDevice > 0 && i.CgroupInode > 0 && regexp.MustCompile("^/system.slice/mcpshka-executor-[0-9a-f]{32}\\.service$").MatchString(i.Cgroup)
}

// Register is called only by the trusted launcher while worker execution is
// still gated. Late registration remains accounted for during revocation.
func (c *Controller) Register(ctx context.Context, p Pin, id string, i Identity) error {
	if !idPattern.MatchString(id) || !validIdentity(i) || i.Cgroup != "/system.slice/mcpshka-executor-"+id+".service" {
		return fmt.Errorf("%w: registration: invalid launch identity", ErrHold)
	}
	return c.change(ctx, p, func(s *Snapshot) error {
		if s.State == "FENCED" {
			return fmt.Errorf("%w: permit already FENCED", ErrHold)
		}
		for n, l := range s.Launches {
			if l.ID == id && l.State == "LAUNCH_INTENT" {
				s.Launches[n].State = "REGISTERED"
				copy := i
				s.Launches[n].Identity = &copy
				return nil
			}
		}
		return fmt.Errorf("%w: launch not registered: matching launch intent absent", ErrHold)
	})
}

// FenceBackend must match and stop the exact registered incarnation and verify
// an empty cgroup. An error, including absent/ambiguous identity, keeps HOLD.
type FenceBackend interface {
	StopAndVerify(context.Context, string, Identity) error
}

func (c *Controller) Fence(ctx context.Context, p Pin, b FenceBackend) error {
	if b == nil {
		return ErrHold
	}
	s, e := c.Inspect(ctx, p)
	if e != nil {
		return e
	}
	if s.State == "FENCED" {
		return nil
	}
	if e := c.Close(ctx, p); e != nil {
		return e
	}
	s, e = c.Inspect(ctx, p)
	if e != nil {
		return e
	}
	for _, l := range s.Launches {
		if l.State == "FENCED" {
			continue
		}
		if l.State != "REGISTERED" || l.Identity == nil {
			return fmt.Errorf("%w: fence: launch not registered; identity unverified", ErrHold)
		}
		if e = b.StopAndVerify(ctx, l.ID, *l.Identity); e != nil {
			return fmt.Errorf("%w: fence: stop or identity verification failed", ErrHold)
		}
		id := l.ID
		identity := *l.Identity
		if e = c.change(ctx, p, func(s *Snapshot) error {
			if s.State != "REVOKING" {
				return ErrHold
			}
			for n, x := range s.Launches {
				if x.ID == id && x.State == "REGISTERED" && x.Identity != nil && *x.Identity == identity {
					s.Launches[n].State = "FENCED"
					return nil
				}
			}
			return ErrHold
		}); e != nil {
			return e
		}
	}
	if e = c.CompleteFence(ctx, p); e != nil {
		return e
	}
	releaseFencedUnits(ctx, b, s.Launches)
	return nil
}
