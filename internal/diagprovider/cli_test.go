package diagprovider

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCLIProbeReadOnlyBounded(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "diag")
	script := "#!/bin/sh\ncase \"$1\" in\n capabilities) echo '{\"schema_version\":\"diag.capabilities/v1alpha1\",\"deployment\":{\"mode\":\"native\"}}';;\n agent) echo '{\"evidence\":\"untrusted\"}';;\n *) exit 3;;\nesac\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	p := CLIProbe{Binary: bin, Timeout: time.Second}
	cap, err := p.Capabilities(context.Background())
	if err != nil || cap.Protocol != 0 {
		t.Fatalf("%+v %v", cap, err)
	}
	ev, err := p.AgentEvidence(context.Background(), 1024)
	if err != nil || !ev.Untrusted || len(ev.Data) == 0 {
		t.Fatalf("%+v %v", ev, err)
	}
	if _, err = p.AgentEvidence(context.Background(), 1); !errors.Is(err, ErrUnsafe) {
		t.Fatal(err)
	}
}
func TestCLIProbeOutputOverflow(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "diag")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nhead -c 100000 /dev/zero\n"), 0700); err != nil {
		t.Fatal(err)
	}
	p := CLIProbe{Binary: bin, Timeout: time.Second}
	if _, err := p.Capabilities(context.Background()); !errors.Is(err, ErrUnsafe) {
		t.Fatal(err)
	}
}
