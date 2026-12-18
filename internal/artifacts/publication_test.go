package artifacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func scope(limit int64) PublicationLimits {
	return PublicationLimits{MaxBytes: limit, MaxRecords: 20}
}
func fixture(name, value string, opened *int) PublicationInput {
	hash := sha256.Sum256([]byte(value))
	return PublicationInput{Name: name, Size: int64(len(value)), SHA256: hex.EncodeToString(hash[:]), Open: func() (io.ReadCloser, error) {
		(*opened)++
		return io.NopCloser(strings.NewReader(value)), nil
	}}
}
func TestPublicationResumeRestartAndAuthorization(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	store, err := OpenPublicationStore(dir, scope(1<<28))
	if err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time { return now }
	opens := 0
	files := []PublicationInput{fixture("аудит.txt", "sample text", &opens), fixture("firmware.elf", "0123456789", &opens)}
	req := PublicationRequest{Principal: "bridge-owner", Audience: "owner@example.test", Key: "work-1", TTL: time.Hour, Files: files}
	pub, err := store.Publish(context.Background(), req)
	if err != nil || len(pub.Files) != 2 || opens != 2 {
		t.Fatalf("publish: %+v %v %d", pub, err, opens)
	}
	store.Close()
	store, err = OpenPublicationStore(dir, scope(1<<28))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.now = func() time.Time { return now }
	same, err := store.Publish(context.Background(), req)
	if err != nil || same.ID != pub.ID || opens != 2 {
		t.Fatalf("replayed: %+v %v %d", same, err, opens)
	}
	different := req
	different.Files = []PublicationInput{fixture("firmware.elf", "replacement", &opens)}
	if _, err := store.Publish(context.Background(), different); !errors.Is(err, ErrPublicationConflict) {
		t.Fatalf("conflict: %v", err)
	}
	type identityKey struct{}
	handler := store.DownloadHandler(func(r *http.Request) (string, bool) { v, ok := r.Context().Value(identityKey{}).(string); return v, ok })
	call := func(method, path, audience, rangeValue string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Range", rangeValue)
		r.Header.Set("Tailscale-User-Login", req.Audience)
		if audience != "" {
			r = r.WithContext(context.WithValue(r.Context(), identityKey{}, audience))
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	path := pub.Files[1].DownloadPath
	for _, aud := range []string{"", "other@example.test"} {
		if w := call("GET", path, aud, ""); w.Code != 404 {
			t.Fatalf("auth: %d", w.Code)
		}
	}
	if w := call("HEAD", path, req.Audience, ""); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "10" || w.Header().Get("X-Content-SHA256") != files[1].SHA256 {
		t.Fatalf("HEAD: %+v", w)
	}
	if w := call("GET", path, req.Audience, "bytes=3-5"); w.Code != 206 || w.Body.String() != "345" || w.Header().Get("Content-Range") != "bytes 3-5/10" {
		t.Fatalf("Range: %+v", w)
	}
	if w := call("GET", pub.Files[0].DownloadPath, req.Audience, ""); w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "filename*=") {
		t.Fatalf("TXT disposition: %+v", w)
	}
	if err := store.Revoke("other", pub.ID); !errors.Is(err, ErrPublicationNotFound) {
		t.Fatalf("unauthorized revoke: %v", err)
	}
	if err := store.Revoke(req.Principal, pub.ID); err != nil {
		t.Fatal(err)
	}
	if w := call("GET", path, req.Audience, ""); w.Code != 410 {
		t.Fatalf("revoked: %d", w.Code)
	}
	again, err := store.Publish(context.Background(), req)
	if err != nil || again.ID != pub.ID || again.Status != "REVOKED" || opens != 2 {
		t.Fatalf("revoked replay: %+v %v", again, err)
	}
}

func TestPublicationRejectsPartialOrUnpinnedAndEnforcesQuota(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := OpenPublicationStore(dir, scope(16))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	opens := 0
	good := fixture("notes.txt", "hello", &opens)
	bad := fixture("bundle.zip", "bad", &opens)
	bad.SHA256 = good.SHA256
	req := PublicationRequest{Principal: "owner", Audience: "tailnet-user", Key: "retry", TTL: time.Minute, Files: []PublicationInput{good, bad}}
	if _, err := s.Publish(context.Background(), req); !errors.Is(err, ErrPublicationIntegrity) {
		t.Fatalf("wrong digest: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			t.Fatalf("partial folder persisted: %s", e.Name())
		}
	}
	req.Files = []PublicationInput{good}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Publish(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := s.Publish(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	req.Key = "overflow"
	req.Files = []PublicationInput{fixture("big.zip", strings.Repeat("a", 12), &opens)}
	if _, err := s.Publish(context.Background(), req); !errors.Is(err, ErrPublicationQuota) {
		t.Fatalf("quota: %v", err)
	}
	req.Key = "path"
	req.Files = []PublicationInput{fixture("../secret", "x", &opens)}
	if _, err := s.Publish(context.Background(), req); err == nil {
		t.Fatal("accepted traversal")
	}
}

func TestPublicationLargeRangeAndCleanup(t *testing.T) {
	const size = 101 << 20
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := OpenPublicationStore(dir, scope(110<<20))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	p := filepath.Join(t.TempDir(), "synthetic.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	f, err = os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	req := PublicationRequest{Principal: "owner", Audience: "tailnet", Key: "large", TTL: time.Minute, Files: []PublicationInput{{Name: "synthetic.zip", Size: size, SHA256: hex.EncodeToString(h.Sum(nil)), Open: func() (io.ReadCloser, error) { return os.Open(p) }}}}
	pub, err := s.Publish(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.DownloadHandler(func(*http.Request) (string, bool) { return "tailnet", true })
	r := httptest.NewRequest("GET", pub.Files[0].DownloadPath, nil)
	r.Header.Set("Range", fmt.Sprintf("bytes=%d-", size-16))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), make([]byte, 16)) {
		t.Fatalf("large range: %d %d", w.Code, w.Body.Len())
	}
	now = now.Add(2 * time.Minute)
	if err = s.Sweep(); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 410 {
		t.Fatalf("expired: %d", w.Code)
	}
	result, err := s.Publish(context.Background(), req)
	if err != nil || result.ID != pub.ID || result.Status != "EXPIRED" {
		t.Fatalf("expired replay: %+v %v", result, err)
	}
}

func TestPublicationRejectsSameSizeDiskDriftAtRestart(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := OpenPublicationStore(dir, scope(1024))
	if err != nil {
		t.Fatal(err)
	}
	opens := 0
	pub, err := s.Publish(context.Background(), PublicationRequest{Principal: "owner", Audience: "tailnet", Key: "drift", TTL: time.Minute, Files: []PublicationInput{fixture("notes.txt", "hello", &opens)}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, pub.ID, "data-0")
	if err = os.Chmod(p, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, []byte("alter"), 0400); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(p, 0400); err != nil {
		t.Fatal(err)
	}
	if reopened, err := OpenPublicationStore(dir, scope(1024)); !errors.Is(err, ErrPublicationIntegrity) {
		if reopened != nil {
			reopened.Close()
		}
		t.Fatalf("tamper: %v", err)
	}
}
