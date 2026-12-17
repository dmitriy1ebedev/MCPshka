package artifacts

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestPublicationZIPBatchDigestAndEntries(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := OpenPublicationStore(dir, scope(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	count := 0
	req := PublicationRequest{Principal: "owner", Audience: "tailnet", Key: "archive", TTL: time.Hour, ZIPName: "audit.zip", Files: []PublicationInput{fixture("аудит.txt", "read me", &count), fixture("firmware.elf", "synthetic", &count)}}
	p, err := s.Publish(context.Background(), req)
	if err != nil || len(p.Files) != 1 {
		t.Fatalf("publish ZIP: %+v %v", p, err)
	}
	item := p.Files[0]
	if item.Name != "audit.zip" || item.MIME != "application/zip" {
		t.Fatalf("wrong archive: %+v", item)
	}
	h := s.DownloadHandler(func(*http.Request) (string, bool) { return "tailnet", true })
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", item.DownloadPath, nil))
	data := w.Body.Bytes()
	sha := sha256.Sum256(data)
	if w.Code != 200 || int64(len(data)) != item.Size || item.SHA256 != hex.EncodeToString(sha[:]) {
		t.Fatalf("HTTP verification: %d %d", w.Code, len(data))
	}
	ar, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(ar.File) != 2 {
		t.Fatalf("archive entries: %v", err)
	}
	for i, f := range ar.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		d := sha256.Sum256(b)
		if err != nil || f.Name != req.Files[i].Name || hex.EncodeToString(d[:]) != req.Files[i].SHA256 {
			t.Fatalf("entry %q: %v", f.Name, err)
		}
	}
	same := req
	same.ZIPName = ""
	if _, err = s.Publish(context.Background(), same); !errors.Is(err, ErrPublicationConflict) {
		t.Fatalf("format replay: %v", err)
	}
	req.Key = "corrupt"
	req.Files[0].SHA256 = req.Files[1].SHA256
	if _, err = s.Publish(context.Background(), req); !errors.Is(err, ErrPublicationIntegrity) {
		t.Fatalf("wrong input hash: %v", err)
	}
}
func TestPublicationZIPQuotaAccountsForOverhead(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := OpenPublicationStore(dir, scope(16))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	count := 0
	req := PublicationRequest{Principal: "owner", Audience: "tailnet", Key: "small", TTL: time.Hour, ZIPName: "limit.zip", Files: []PublicationInput{fixture("test.txt", "123", &count)}}
	if _, err = s.Publish(context.Background(), req); !errors.Is(err, ErrPublicationQuota) {
		t.Fatalf("ZIP overhead quota: %v", err)
	}
}
