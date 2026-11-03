package remoterunner

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// MCP-109: offline laptop -> transparent H96 fallback; online -> ssh plan
// that runs vet+test on exactly the committed snapshot and cleans up.
func TestChooseFallsBackWhenLaptopOffline(t *testing.T) {
	old := Dial
	t.Cleanup(func() { Dial = old })
	commit := strings.Repeat("a", 40)

	Dial = func(context.Context, string) error { return errors.New("i/o timeout") }
	d, err := Choose(context.Background(), Laptop, commit)
	if err != nil || d.Target != TargetH96 || len(d.Args) != 0 || !strings.Contains(d.Reason, "offline") {
		t.Fatalf("offline: %+v %v", d, err)
	}
	Dial = func(_ context.Context, addr string) error {
		if addr != "100.122.117.16:2222" {
			t.Fatalf("addr %s", addr)
		}
		return nil
	}
	d, err = Choose(context.Background(), Laptop, commit)
	last := d.Args[len(d.Args)-1]
	if err != nil || d.Target != TargetLaptop || !strings.Contains(last, "~/r-aaaaaaaaaaaa") || !strings.Contains(last, "umask 022") || !strings.Contains(last, "rm -rf ~/r-aaaaaaaaaaaa; exit $rc") {
		t.Fatalf("online: %+v %v", d, err)
	}
	if _, err := Choose(context.Background(), Laptop, "HEAD"); err == nil {
		t.Fatal("symbolic ref accepted")
	}
}
