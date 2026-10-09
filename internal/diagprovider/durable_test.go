package diagprovider

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type uncertain struct {
	fake
	fail bool
}

func (u *uncertain) Start(ctx context.Context, key string, s Scope) (string, error) {
	u.starts++
	if u.fail {
		return "", errors.New("transport lost")
	}
	return "run", nil
}
func TestDurableReplayAndUnknown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.json")
	f := &uncertain{fake: fake{cap: Capabilities{Protocol: 1, ReadOnly: true}}}
	p, e := NewDurable(f, path)
	if e != nil {
		t.Fatal(e)
	}
	id, e := p.Start(context.Background(), "key", scope())
	if e != nil || id != "run" {
		t.Fatalf("%s %v", id, e)
	}
	p, e = NewDurable(f, path)
	if e != nil {
		t.Fatal(e)
	}
	id, e = p.Start(context.Background(), "key", scope())
	if e != nil || id != "run" || f.starts != 1 {
		t.Fatalf("%s %v %d", id, e, f.starts)
	}
	f.fail = true
	_, e = p.Start(context.Background(), "unknown", scope())
	if !errors.Is(e, ErrUnknown) {
		t.Fatal(e)
	}
	p, e = NewDurable(f, path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = p.Start(context.Background(), "unknown", scope())
	if !errors.Is(e, ErrUnknown) || f.starts != 2 {
		t.Fatalf("%v %d", e, f.starts)
	}
}
func TestStrictScope(t *testing.T) {
	s := scope()
	s.Duration = 11 * time.Minute
	if e := validate(s); !errors.Is(e, ErrUnsafe) {
		t.Fatal(e)
	}
}
