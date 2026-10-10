package brokerclient

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"mcpshka/internal/rootbroker"
)

func TestUnixSocketBrokerAllowsSystemdRunFamily(t *testing.T) {
	socket := fmt.Sprintf("@mcpshka-broker-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	addr := &net.UnixAddr{Name: socket, Net: "unix"}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	old := brokerSocketPath
	brokerSocketPath = socket
	t.Cleanup(func() { brokerSocketPath = old })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &rootbroker.Server{
		Config:        rootbroker.Config{},
		AllowedUID:    uint32(os.Getuid()),
		AllowedPID:    func() (int32, error) { return int32(os.Getpid()), nil },
		MaxConcurrent: 1,
		Run: func(_ context.Context, _ rootbroker.Config, family string, args []string) ([]byte, error) {
			if family != "systemd-run" || len(args) != 1 || args[0] != "sentinel" {
				t.Fatalf("unexpected request family=%q args=%v", family, args)
			}
			return []byte("accepted\n"), nil
		},
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	callCtx, callCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer callCancel()
	out, err := Run(callCtx, "systemd-run", "sentinel")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "accepted\n" {
		t.Fatalf("unexpected broker output %q", out)
	}

	cancel()
	_ = ln.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("broker server did not stop")
	}
}

func TestUnixSocketBrokerRoundTrip(t *testing.T) {
	socket := fmt.Sprintf("@mcpshka-broker-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	addr := &net.UnixAddr{Name: socket, Net: "unix"}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	old := brokerSocketPath
	brokerSocketPath = socket
	t.Cleanup(func() { brokerSocketPath = old })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &rootbroker.Server{
		Config:        rootbroker.Config{},
		AllowedUID:    uint32(os.Getuid()),
		AllowedPID:    func() (int32, error) { return int32(os.Getpid()), nil },
		MaxConcurrent: 2,
		Run: func(_ context.Context, _ rootbroker.Config, family string, args []string) ([]byte, error) {
			if family != "systemctl" || len(args) != 2 || args[0] != "is-active" || args[1] != "mcpshka.service" {
				t.Fatalf("unexpected request family=%q args=%v", family, args)
			}
			return []byte("active\n"), nil
		},
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	callCtx, callCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer callCancel()
	out, err := Run(callCtx, "systemctl", "is-active", "mcpshka.service")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "active\n" {
		t.Fatalf("unexpected broker output %q", out)
	}

	cancel()
	_ = ln.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("broker server did not stop")
	}
}
