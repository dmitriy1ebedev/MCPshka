package webos

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeIPK writes an ar archive with control.tar.gz holding ./control.
func fakeIPK(t *testing.T, path, id, version string) {
	t.Helper()
	var ctl bytes.Buffer
	gz := gzip.NewWriter(&ctl)
	tw := tar.NewWriter(gz)
	body := fmt.Sprintf("Package: %s\nVersion: %s\n", id, version)
	tw.WriteHeader(&tar.Header{Name: "./control", Mode: 0o644, Size: int64(len(body))})
	tw.Write([]byte(body))
	tw.Close()
	gz.Close()
	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	for _, m := range []struct {
		name string
		data []byte
	}{{"debian-binary", []byte("2.0\n")}, {"control.tar.gz", ctl.Bytes()}} {
		fmt.Fprintf(&ar, "%-16s%-12s%-6s%-6s%-8s%-10d`\n", m.name, "0", "0", "0", "100644", len(m.data))
		ar.Write(m.data)
		if len(m.data)%2 == 1 {
			ar.WriteByte('\n')
		}
	}
	os.WriteFile(path, ar.Bytes(), 0o644)
}

func TestPlanFromAnyIPKAndConfirm(t *testing.T) {
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "webos"), 0o755)
	fakeIPK(t, filepath.Join(repo, "go2rtc-webos-pip.ipk"), "com.go2rtc.pip", "0.2.1")
	p, want, err := Plan(repo, "192.168.0.146", "go2rtc-webos-pip.ipk")
	if err != nil {
		t.Skip(err) // host without /usr/bin/python3
	}
	if want.ID != "com.go2rtc.pip" || want.Version != "0.2.1" || len(p.Inputs) != 2 || !strings.Contains(p.Args[2], "com.go2rtc.pip") {
		t.Fatalf("%+v %+v", p, want)
	}
	if strings.ContainsAny(p.Args[2], "\n") {
		t.Fatal("inline code must be one line")
	}
	if len(p.Reach) != 1 || p.Reach[0] != "192.168.0.146:9922" {
		t.Fatalf("Developer Mode must be a reach preflight before the approval is spent: %v", p.Reach)
	}
	for _, bad := range [][2]string{{"192.168.0.999", "go2rtc-webos-pip.ipk"}, {"192.168.0.146", "../x.ipk"}, {"192.168.0.146", "x.tar"}} {
		if _, _, err := Plan(repo, bad[0], bad[1]); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	out := "Installing ...\nTV_APPINFO {\"id\":\"com.go2rtc.pip\",\"version\":\"0.2.1\"}\n"
	if got, ok := Confirm(out, want); !ok || got.Version != "0.2.1" {
		t.Fatalf("%+v %v", got, ok)
	}
	if _, ok := Confirm("TV_APPINFO {\"id\":\"com.go2rtc.pip\",\"version\":\"0.2.0\"}", want); ok {
		t.Fatal("old version confirmed")
	}
}

func TestPlanFromPinnedExportDowngradeAndReceipt(t *testing.T) {
	repo, store := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(repo, "webos"), 0o755)
	pkg := filepath.Join(store, "out", "app-0.1.0.ipk")
	os.MkdirAll(filepath.Dir(pkg), 0o700)
	fakeIPK(t, pkg, "com.go2rtc.pip", "0.1.0")
	p, want, err := PlanFrom(repo, "192.168.0.146", "out/app-0.1.0.ipk", pkg, true)
	if err != nil {
		t.Skip(err) // host without /usr/bin/python3
	}
	if p.Inputs[1] != pkg || !strings.Contains(p.Args[2], `os.environ['MCPSHKA_WEBOS_ALLOW_DOWNGRADE']="0.1.0"`) || !strings.Contains(p.Args[2], `os.environ['MCPSHKA_WEBOS_IPK']="`+pkg+`"`) {
		t.Fatalf("export and downgrade must be pinned in the approved plan: %+v", p)
	}
	if p, _, _ := PlanFrom(repo, "192.168.0.146", "out/app-0.1.0.ipk", pkg, false); !strings.Contains(p.Args[2], `os.environ['MCPSHKA_WEBOS_ALLOW_DOWNGRADE']=""`) {
		t.Fatal("downgrade allowed without the owner's flag")
	}
	if _, _, err := PlanFrom(repo, "192.168.0.146", "out/other.ipk", pkg, false); err == nil {
		t.Fatal("file of another name accepted")
	}
	receipt := `{"app_id": "com.go2rtc.pip", "state": "VERIFIED_ON_TV", "version": "0.1.0"}` + "\n" + `{"state": "LAUNCH_ACKNOWLEDGED_NOT_VIDEO_VERIFIED"}`
	if got, ok := Confirm(receipt, want); !ok || got.Version != "0.1.0" {
		t.Fatalf("installer receipt not confirmed: %+v", got)
	}
	if _, ok := Confirm(`{"app_id": "com.go2rtc.pip", "state": "REFUSED", "version": "0.1.0"}`, want); ok {
		t.Fatal("refused receipt confirmed")
	}
}
