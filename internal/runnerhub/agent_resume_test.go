package runnerhub

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRunnerStartResumesInterruptedDownload(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl unavailable")
	}
	setup, err := os.ReadFile("setup.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, start, ok := strings.Cut(string(setup), "<<'START'\n")
	if !ok {
		t.Fatal("start script missing")
	}
	start, _, ok = strings.Cut(start, "\nSTART\n")
	if !ok {
		t.Fatal("start terminator missing")
	}
	const binary = "#!/bin/sh\nexit 0\n"
	const old = "previous runner"
	const etag = `"test-runner"`
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail=%t", fail), func(t *testing.T) {
			dir := t.TempDir()
			runner := filepath.Join(dir, "runner")
			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := attempts.Add(1)
				if raw, err := os.ReadFile(runner); err != nil || string(raw) != old {
					t.Errorf("runner replaced during download: %q %v", raw, err)
				}
				if fail {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.Header().Set("ETag", etag)
				if attempt == 1 {
					w.Header().Set("Content-Length", fmt.Sprint(len(binary)))
					fmt.Fprint(w, binary[:6])
					return
				}
				if r.Header.Get("Range") != "bytes=6-" || r.Header.Get("If-Range") != etag {
					t.Errorf("resume headers: %v", r.Header)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 6-%d/%d", len(binary)-1, len(binary)))
				w.WriteHeader(http.StatusPartialContent)
				fmt.Fprint(w, binary[6:])
			}))
			defer srv.Close()
			for name, content := range map[string]string{"runner": old, "start": start, "origin": srv.URL, "sleep": "#!/bin/sh\nexit 0\n"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", filepath.Join(dir, "start"))
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "NO_PROXY=*")
			out, err := cmd.CombinedOutput()
			want, tries := binary, int32(2)
			if fail {
				want, tries = old, 5
			}
			if (err != nil) != fail || attempts.Load() != tries {
				t.Fatalf("attempts=%d, err=%v, output=%s", attempts.Load(), err, out)
			}
			got, err := os.ReadFile(runner)
			if err != nil || string(got) != want {
				t.Fatalf("installed %q, expected %q: %v", got, want, err)
			}
		})
	}
}
