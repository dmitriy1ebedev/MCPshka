package ownerautomation

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"mcpshka/internal/browser"
	"mcpshka/internal/browserjob"
	"mcpshka/internal/forgeci"
)

func TestBrowserLaunchIsolatesOnlyExactGitHubHost(t *testing.T) {
	file := browser.StateDir + "/specs/0123456789abcdef.json"
	body := []byte("{\"id\":\"0123456789abcdef\"}")
	digest := sha256.Sum256(body)
	for _, site := range []string{"github.com", "github.com.example.net", "192.0.2.10:8123", "gigaide.example.net", "moshub.ru"} {
		command, args, opts := browserLaunch(browser.Spec{Site: site}, file, body)
		if site == "github.com" {
			if command != browserjob.WorkerExecutable || !opts.UseBrowserRuntime || len(args) != 3 || args[2] != hex.EncodeToString(digest[:]) {
				t.Fatalf("GitHub launched without its pinned runtime: %s %q %+v", command, args, opts)
			}
		} else if command != forgeci.Command || opts.UseBrowserRuntime || len(args) != 2 {
			t.Fatalf("unexpected runtime change for %s", site)
		}
		if args[0] != "browser-run" || args[1] != file {
			t.Fatalf("wrong worker spec: %q", args)
		}
	}
}
