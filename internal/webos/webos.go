// Package webos deploys a project's IPK to an LG TV in Developer Mode and
// confirms the installed version from the TV itself. The TV key belongs to
// root, so the install runs as one approved_task: the owner's Face ID covers
// exactly this interpreter, inline code and pinned script/appinfo/IPK.
package webos

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mcpshka/internal/rootbroker"
)

var ipRe = regexp.MustCompile(`^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$`)

// marker precedes the TV's appinfo.json in the task output.
const marker = "TV_APPINFO "

type AppInfo struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

func readAppInfo(path string) (AppInfo, error) {
	var a AppInfo
	raw, err := os.ReadFile(path)
	if err != nil {
		return a, err
	}
	if json.Unmarshal(raw, &a) != nil || a.ID == "" || a.Version == "" {
		return a, errors.New("appinfo.json lacks id or version")
	}
	return a, nil
}

// Plan pins the project's own installer (webos/install.py, appinfo.json and
// the built IPK) and returns the version the TV must report afterwards.
func Plan(repo, ip string) (rootbroker.ApprovedPlan, AppInfo, error) {
	if !ipRe.MatchString(ip) || !filepath.IsAbs(repo) {
		return rootbroker.ApprovedPlan{}, AppInfo{}, errors.New("need an absolute repo path and the TV's IPv4 address")
	}
	webosDir := filepath.Join(repo, "webos")
	want, err := readAppInfo(filepath.Join(webosDir, "appinfo.json"))
	if err != nil {
		return rootbroker.ApprovedPlan{}, want, err
	}
	py, err := filepath.EvalSymlinks("/usr/bin/python3")
	if err != nil {
		return rootbroker.ApprovedPlan{}, want, err
	}
	// One line: approved_task args carry no newlines.
	code := fmt.Sprintf(`import sys,subprocess;D=%q;IP=%q;sys.path.insert(0,D);rc=subprocess.run([sys.executable,'-I',D+'/install.py',IP]).returncode;rc and sys.exit(rc);import install as m;r=m.ssh(IP,m.key_path(IP),'cat /media/developer/apps/usr/palm/applications/'+m.APP_ID+'/appinfo.json');print(%q+' '.join((r.stdout or '').split()))`, webosDir, ip, marker)
	return rootbroker.ApprovedPlan{
		Executable: py,
		Args:       []string{"-I", "-c", code},
		Workdir:    repo,
		Network:    true,
		TimeoutSec: 300,
		Inputs:     []string{filepath.Join(webosDir, "install.py"), filepath.Join(webosDir, "appinfo.json"), filepath.Join(repo, "FreeMyTV-webos.ipk")},
	}, want, nil
}

// Confirm reads the TV's appinfo from the task output.
func Confirm(output string, want AppInfo) (AppInfo, bool) {
	var got AppInfo
	i := strings.LastIndex(output, marker)
	if i < 0 {
		return got, false
	}
	line, _, _ := strings.Cut(output[i+len(marker):], "\n")
	if json.Unmarshal([]byte(line), &got) != nil {
		return got, false
	}
	return got, got.ID == want.ID && got.Version == want.Version
}
