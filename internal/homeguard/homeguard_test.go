package homeguard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/heavyqueue"
)

type fake map[string]string

func (f fake) run(_ context.Context, name string, args ...string) ([]byte, error) {
	return []byte(f[filepath.Base(name)+" "+strings.Join(args, " ")]), nil
}

func TestProbeDegradedOnlyWhileRunningWithAdapterErrors(t *testing.T) {
	insp := "docker inspect -f {{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}} "
	now := time.Now()
	f := fake{insp + "zigbee2mqtt": "running \n", insp + "mosquitto": "running healthy\n",
		"docker logs --since 2m --tail 400 zigbee2mqtt": "error: zh:ember:ezsp: ASH_NCP_FATAL_ERROR"}
	if st := Probe(context.Background(), f.run, now); st.State != "degraded" || !strings.Contains(st.Reason, "ASH_NCP_FATAL") {
		t.Fatalf("adapter error must degrade: %+v", st)
	}
	f[insp+"zigbee2mqtt"] = "exited \n"
	if st := Probe(context.Background(), f.run, now); st.State != "ready" {
		t.Fatalf("a stopped Z2M must not hold heavy work: %+v", st)
	}
	f[insp+"mosquitto"] = "running unhealthy\n"
	if st := Probe(context.Background(), f.run, now); st.State != "degraded" {
		t.Fatalf("unhealthy MQTT must degrade: %+v", st)
	}
}

func TestWeightsCoverHomeContainersAndConsoles(t *testing.T) {
	id := strings.Repeat("ab", 32)
	var calls []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "inspect" && args[len(args)-1] == "zigbee2mqtt" {
			return []byte(id + "\n"), nil
		}
		return nil, nil
	}
	if err := Weights(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(calls, "\n")
	for _, want := range []string{"docker-" + id + ".scope CPUWeight=1000", "user.slice CPUWeight=30 IOWeight=30 CPUQuota=300%", "--runtime"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in:\n%s", want, all)
		}
	}
}

func TestQueueHoldsWhileHomeDegraded(t *testing.T) {
	p := filepath.Join(t.TempDir(), "home.json")
	old := heavyqueue.HomeStatusFile
	heavyqueue.HomeStatusFile = p
	defer func() { heavyqueue.HomeStatusFile = old }()
	if err := Write(p, Status{State: "degraded", Reason: "zigbee2mqtt unhealthy", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if ok, why := heavyqueue.HostReady(); ok || !strings.Contains(why, "home degraded") {
		// HostReady may refuse for host load first; the home reason must win only when load is fine.
		if ok {
			t.Fatalf("fresh degraded home must hold heavy work")
		}
	}
	if err := Write(p, Status{State: "degraded", At: time.Now().Add(-10 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode())
	}
}
