package brokerclient

import (
	"errors"
	"math/rand/v2"
	"net"
	"os"
	"sync"
	"time"
)

// Circuit breaker per broker socket (MCP-070). Only transport failures
// (cannot dial, no response before the deadline) count; a policy/security
// refusal is a healthy broker answering. Requests are never retried: a
// mutation whose response was lost is reported as UNKNOWN, not repeated.
// While OPEN, calls fail fast instead of piling up 35 s waits; after the
// cooldown a HALF_OPEN dial-only probe (no request sent) closes the circuit.

const (
	breakerThreshold = 3
	breakerBase      = 15 * time.Second
	breakerMax       = 2 * time.Minute
)

// ErrCircuitOpen is the typed fast refusal while the broker is unreachable.
var ErrCircuitOpen = errors.New("BROKER_CIRCUIT_OPEN")

// BreakerState is the readiness view of one broker dependency.
type BreakerState struct {
	State     string    `json:"state"` // CLOSED, OPEN, HALF_OPEN
	Failures  int       `json:"consecutive_failures"`
	OpenUntil time.Time `json:"open_until,omitempty"`
	Reason    string    `json:"reason,omitempty"`
}

type breaker struct {
	mu        sync.Mutex
	failures  int
	opens     int
	openUntil time.Time
	reason    string
}

var (
	breakersMu  sync.Mutex
	breakers    = map[string]*breaker{}
	breakerNow  = time.Now
	breakerDial = func(path string) error {
		c, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			c.Close()
		}
		return err
	}
)

func breakerFor(path string) *breaker {
	breakersMu.Lock()
	defer breakersMu.Unlock()
	b := breakers[path]
	if b == nil {
		b = &breaker{}
		breakers[path] = b
	}
	return b
}

// Breaker reports the circuit of the production broker socket.
func Breaker() BreakerState { return breakerFor(brokerSocketPath).state() }

func (b *breaker) state() BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := BreakerState{State: "CLOSED", Failures: b.failures, Reason: b.reason}
	if b.failures >= breakerThreshold {
		s.State, s.OpenUntil = "OPEN", b.openUntil
		if !breakerNow().Before(b.openUntil) {
			s.State = "HALF_OPEN"
		}
	}
	return s
}

// admit fails fast while OPEN; in HALF_OPEN it probes the socket by dialing
// only, which can never cause an effect.
func (b *breaker) admit(path string) error {
	s := b.state()
	switch s.State {
	case "OPEN":
		return errors.Join(ErrCircuitOpen, errors.New("privileged broker unreachable ("+s.Reason+"); retry after "+s.OpenUntil.UTC().Format(time.RFC3339)+"; mutations are not retried automatically"))
	case "HALF_OPEN":
		if err := breakerDial(path); err != nil {
			b.fail("half-open probe: " + err.Error())
			return errors.Join(ErrCircuitOpen, err)
		}
		b.ok()
	}
	return nil
}

func (b *breaker) ok() {
	b.mu.Lock()
	b.failures, b.opens, b.reason = 0, 0, ""
	b.mu.Unlock()
}

func (b *breaker) fail(reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures++
	b.reason = reason
	if b.failures >= breakerThreshold {
		d := breakerBase << min(b.opens, 3)
		if d > breakerMax {
			d = breakerMax
		}
		d += time.Duration(rand.Int64N(int64(d / 5))) // jitter spreads reconnects
		b.openUntil = breakerNow().Add(d)
		b.opens++
	}
}

// transportFailure tells a broken transport from an answering broker.
func transportFailure(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrDeadlineExceeded)
}
