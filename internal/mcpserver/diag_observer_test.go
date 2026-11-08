package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDIAGObserverViews(t *testing.T) {
	status := []byte(`{"state":"OK"}`)
	read := func(context.Context) ([]byte, error) { return status, nil }
	out, err := diagObserver(context.Background(), DIAGObserverInput{}, read)
	if err != nil || out["view"] != "status" || out["status"].(map[string]any)["state"] != "OK" {
		t.Fatalf("%v %v", out, err)
	}
	for _, in := range []DIAGObserverInput{{View: "shell"}, {View: "baseline", Window: "45m; rm"}} {
		if _, err := diagObserver(context.Background(), in, read); err == nil {
			t.Fatalf("%+v must be refused", in)
		}
	}
	fake := filepath.Join(t.TempDir(), "diag")
	os.WriteFile(fake, []byte("#!/bin/sh\necho \"{\\\"argv\\\":\\\"$*\\\"}\"\nexit 3\n"), 0700)
	old := diagBin
	diagBin = fake
	defer func() { diagBin = old }()
	out, err = diagObserver(context.Background(), DIAGObserverInput{View: "incidents", Window: "30m"}, read)
	if err != nil {
		t.Fatal(err)
	}
	argv := out["result"].(map[string]any)["argv"].(string)
	if argv[:16] != "incidents --json" || out["window"] != "30m" {
		t.Fatalf("argv %q", argv)
	}
}
