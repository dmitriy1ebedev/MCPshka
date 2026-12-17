package gitprovider

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type logTransport func(*http.Request) (*http.Response, error)

func (f logTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestJobLogRedirectDropsAPICredentials(t *testing.T) {
	for site, host := range map[Site]string{GitHub: "fixture.blob.core.windows.net", GitVerse: "receipt.storage.yandexcloud.net"} {
		t.Run(string(site), func(t *testing.T) {
			calls := 0
			c := &Client{site: site, base: "https://api.example.invalid", token: func(Site) (string, error) { return "fixture", nil }}
			c.http = &http.Client{
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
				Transport: logTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					if calls == 1 {
						if r.URL.Path != "/repos/owner/project/actions/jobs/42/logs" || r.Header.Get("Authorization") != "Bearer fixture" {
							t.Errorf("unexpected API request: %s", r.URL)
						}
						return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://" + host + "/job.log"}}, Body: http.NoBody}, nil
					}
					if r.URL.Host != host || r.Header.Get("Authorization") != "" {
						t.Errorf("unexpected blob request: %s", r.URL)
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("test log"))}, nil
				}),
			}
			body, err := c.ciRequest(context.Background(), "GET", "/repos/owner/project/actions/jobs/42/logs", nil)
			if err != nil || string(body) != "test log" || calls != 2 {
				t.Fatal(string(body), err, calls)
			}
		})
	}
}
