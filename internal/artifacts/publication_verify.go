package artifacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PublicationVerifier observes bytes through a configured HTTPS origin. It
// does not start Serve, establish ACLs, or stand in for the owner's download.
type PublicationVerifier struct {
	origin url.URL
	client *http.Client
}
type VerifiedPublicationFile struct {
	PublishedFile
	URL            string `json:"url"`
	Head           int    `json:"head_status"`
	Range          int    `json:"range_status,omitempty"`
	Get            int    `json:"get_status"`
	SHA256Verified bool   `json:"sha256_verified"`
}

var publicationTailnetHost = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,62}\\.[a-z0-9][a-z0-9-]{0,62}\\.ts\\.net$")

func NewPublicationVerifier(registeredOrigin string) (*PublicationVerifier, error) {
	u, err := url.Parse(registeredOrigin)
	if err != nil || u == nil || u.Scheme != "https" || !publicationTailnetHost.MatchString(u.Hostname()) || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("artifact verifier requires the registered HTTPS tailnet origin")
	}
	if p := u.Port(); p != "" {
		n, e := strconv.ParseUint(p, 10, 16)
		if e != nil || n == 0 || u.Host != net.JoinHostPort(u.Hostname(), p) {
			return nil, errors.New("invalid artifact origin port")
		}
	} else if u.Host != u.Hostname() {
		return nil, errors.New("invalid artifact origin host")
	}
	return &PublicationVerifier{origin: *u, client: &http.Client{
		Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second, DisableCompression: true, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 2, IdleConnTimeout: 15 * time.Second},
		Timeout:   2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Verify returns no links unless the whole batch passes. The URL is formed
// only from the registered origin and the store-issued route. No credentials,
// caller query fields, extra headers, alternate TLS or redirects are allowed.
func (v *PublicationVerifier) Verify(ctx context.Context, p Publication) ([]VerifiedPublicationFile, error) {
	if p.Status != "STAGED" || !publicationDigest.MatchString(p.ID) || len(p.Files) == 0 || len(p.Files) > maxPublicationFiles {
		return nil, errors.New("artifact not staged")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var out []VerifiedPublicationFile
	for i, f := range p.Files {
		if f.DownloadPath != publicationDownloadPrefix+p.ID+"/"+strconv.Itoa(i) || !publicationDigest.MatchString(f.SHA256) || !pubName(f.Name) || f.Size < 0 || f.Size > 1<<40 {
			return nil, errors.New("invalid artifact receipt")
		}
		u := v.origin
		u.Path = f.DownloadPath
		proof := VerifiedPublicationFile{PublishedFile: f, URL: u.String()}
		fail := func(stage string) ([]VerifiedPublicationFile, error) {
			return nil, fmt.Errorf("private HTTPS artifact check failed at %s (file %d, no links issued)", stage, i+1)
		}
		head, e := v.request(ctx, http.MethodHead, u, "")
		if e != nil {
			return fail("HEAD request")
		}
		proof.Head = head.StatusCode
		validHead := proof.Head == http.StatusOK && v.headers(head, f) && publicationLength(head, f.Size)
		head.Body.Close()
		if !validHead {
			return fail("HEAD metadata")
		}
		if f.Size > 0 {
			part, e := v.request(ctx, http.MethodGet, u, "bytes=0-0")
			if e != nil {
				return fail("Range request")
			}
			proof.Range = part.StatusCode
			valid := proof.Range == http.StatusPartialContent && v.headers(part, f) && publicationLength(part, 1) && part.Header.Get("Content-Range") == "bytes 0-0/"+strconv.FormatInt(f.Size, 10)
			if valid {
				data, e := io.ReadAll(io.LimitReader(part.Body, 2))
				valid = e == nil && len(data) == 1
			}
			part.Body.Close()
			if !valid {
				return fail("Range response")
			}
		}
		full, e := v.request(ctx, http.MethodGet, u, "")
		if e != nil {
			return fail("GET request")
		}
		proof.Get = full.StatusCode
		if proof.Get != http.StatusOK || !v.headers(full, f) || !publicationLength(full, f.Size) {
			full.Body.Close()
			return fail("GET metadata")
		}
		hash := sha256.New()
		n, e := io.Copy(hash, io.LimitReader(full.Body, f.Size+1))
		full.Body.Close()
		if e != nil || n != f.Size || hex.EncodeToString(hash.Sum(nil)) != f.SHA256 {
			return fail("GET digest")
		}
		proof.SHA256Verified = true
		out = append(out, proof)
	}
	return out, nil
}
func (v *PublicationVerifier) request(ctx context.Context, method string, u url.URL, rg string) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Accept-Encoding", "identity")
	if rg != "" {
		r.Header.Set("Range", rg)
	}
	return v.client.Do(r)
}
func (v *PublicationVerifier) headers(r *http.Response, f PublishedFile) bool {
	d, params, e := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
	return e == nil && d == "attachment" && params["filename"] == f.Name && strings.EqualFold(r.Header.Get("Content-Type"), f.MIME) && r.Header.Get("X-Content-SHA256") == f.SHA256 && r.Header.Get("ETag") == `"sha256-`+f.SHA256+`"`
}
func publicationLength(r *http.Response, n int64) bool {
	length, err := strconv.ParseInt(r.Header.Get("Content-Length"), 10, 64)
	return err == nil && length == n
}
