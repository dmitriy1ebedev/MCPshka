package laneprovider

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReaderRefusesNonReadOperations(t *testing.T) {
	r := &Reader{call: func(context.Context, string, map[string]any) (json.RawMessage, error) {
		t.Fatal("forbidden operation reached the socket")
		return nil, nil
	}}
	for _, op := range []string{"canary.action", "lane.router.apply", "lane.device.plan"} {
		if _, err := r.Read(context.Background(), op, nil); err == nil || !strings.Contains(err.Error(), "LANE_READ_FORBIDDEN") {
			t.Fatalf("%s: %v", op, err)
		}
	}
}

func TestReaderMissingSocketIsUnavailable(t *testing.T) {
	r := &Reader{call: boundedCaller(filepath.Join(t.TempDir(), "absent.sock"), maxReaderResponse, time.Second)}
	if _, err := r.Read(context.Background(), "lane.device.list", nil); !errors.Is(err, ErrReaderUnavailable) {
		t.Fatalf("want unavailable, got %v", err)
	}
}

// A diag export is larger than the 64 KiB writer-API limit.
func TestReaderAcceptsLargeExport(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "r.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	big := strings.Repeat("x", 300<<10)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = bufio.NewReader(c).ReadString('\n')
		_, _ = c.Write([]byte("{\"ok\":true,\"result\":{\"schema\":\"lane.diag-export/v1\",\"pad\":\"" + big + "\"}}\n"))
	}()
	out, err := (&Reader{call: boundedCaller(sock, maxReaderResponse, 5*time.Second)}).Read(context.Background(), "lane.diag.export", map[string]any{"since": "24h"})
	if err != nil || !strings.Contains(string(out), "lane.diag-export/v1") {
		t.Fatalf("%v %d", err, len(out))
	}
}
