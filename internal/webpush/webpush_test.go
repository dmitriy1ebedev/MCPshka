package webpush

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/notify"
)

// decrypt is the user-agent side of RFC 8291, written independently.
func decrypt(t *testing.T, ua *ecdh.PrivateKey, auth, body []byte) []byte {
	t.Helper()
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != 4096 || idlen != 65 {
		t.Fatalf("header rs=%d idlen=%d", rs, idlen)
	}
	asRaw := body[21 : 21+idlen]
	as, err := ecdh.P256().NewPublicKey(asRaw)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := ua.ECDH(as)
	prkKey, _ := hkdf.Extract(sha256.New, shared, auth)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(ua.PublicKey().Bytes())+string(asRaw), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	blk, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(blk)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatal("missing last-record delimiter")
	}
	return plain[:len(plain)-1]
}

func newSub(endpoint string) (Subscription, *ecdh.PrivateKey, []byte) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = io.ReadFull(rand.Reader, auth)
	return Subscription{Endpoint: endpoint, Keys: Keys{P256dh: b64(ua.PublicKey().Bytes()), Auth: b64(auth)}}, ua, auth
}

func TestEncryptRoundTrip(t *testing.T) {
	sub, ua, auth := newSub("https://web.push.apple.com/x")
	body, err := Encrypt(sub, []byte("привет"), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(decrypt(t, ua, auth, body)); got != "привет" {
		t.Fatalf("got %q", got)
	}
}

func TestValidateRefusesForeignEndpoints(t *testing.T) {
	sub, _, _ := newSub("https://web.push.apple.com/abc")
	if err := Validate(sub); err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"http://web.push.apple.com/a", "https://evil.example/a", "https://web.push.apple.com.evil.example/a", "https://127.0.0.1/a"} {
		sub.Endpoint = e
		if Validate(sub) == nil {
			t.Fatalf("accepted %s", e)
		}
	}
}

func TestSendSignsAndDropsGone(t *testing.T) {
	var auths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		if r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" {
			w.WriteHeader(400)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/gone") {
			w.WriteHeader(410)
			return
		}
		w.WriteHeader(201)
	}))
	defer srv.Close()
	s := Open(t.TempDir())
	s.client = srv.Client()
	a, _, _ := newSub(srv.URL + "/ok")
	g, _, _ := newSub(srv.URL + "/gone")
	if err := s.save([]Subscription{a, g}); err != nil { // Validate would refuse the test host
		t.Fatal(err)
	}
	n, err := s.Send(context.Background(), "https://owner.example", Message{Title: "t", Body: "b", URL: "/x", Tag: "k"})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	left, _ := s.List()
	if len(left) != 1 || left[0].Endpoint != a.Endpoint {
		t.Fatalf("gone subscription kept: %+v", left)
	}
	if len(auths) != 2 || !strings.HasPrefix(auths[0], "vapid t=") || !strings.Contains(auths[0], ", k=") {
		t.Fatalf("auth %v", auths)
	}
	jwt := strings.TrimPrefix(strings.SplitN(auths[0], ",", 2)[0], "vapid t=")
	claims, _ := unb64(strings.Split(jwt, ".")[1])
	var c map[string]any
	_ = json.Unmarshal(claims, &c)
	if c["aud"] != srv.URL || c["sub"] != "https://owner.example" {
		t.Fatalf("claims %v", c)
	}
}

func TestKeyPersists(t *testing.T) {
	dir := t.TempDir()
	k1, err := Open(dir).PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	k2, _ := Open(dir).PublicKey()
	if k1 != k2 || len(k1) < 80 {
		t.Fatalf("key not stable: %q %q", k1, k2)
	}
}

func TestSenderLinksAndSkipsOld(t *testing.T) {
	e := notify.Event{Ref: &notify.Reference{Kind: "challenge", ID: "fc7cc86404466b5090e028f09676952b"}}
	if Link(e) != "/approval/fc7cc864" {
		t.Fatal(Link(e))
	}
	if Link(notify.Event{Ref: &notify.Reference{Kind: "challenge", ID: "approval/abc/def"}}) != "/connections" {
		t.Fatal("nested id must not become a link")
	}
	st, err := Sender{Store: Open(t.TempDir())}.Send(context.Background(), notify.Event{ObservedAt: time.Now().Add(-3 * time.Hour), Message: "old"}, "k")
	if err != nil || st != "not_delivered" {
		t.Fatal(st, err)
	}
}

func TestLinkAcceptsPrefixedIDAndCapsPayload(t *testing.T) {
	if got := Link(notify.Event{Ref: &notify.Reference{Kind: "face-id-renewal", ID: "fc7cc86404466b50"}}); got != "/connections#face-id" {
		t.Fatalf("Face ID renewal link = %q", got)
	}
	if got := Link(notify.Event{Ref: &notify.Reference{Kind: "challenge", ID: "approval/fc7cc86404466b50"}}); got != "/approval/fc7cc864" {
		t.Fatalf("prefixed challenge id: %s", got)
	}
	if _, err := Encrypt(Subscription{}, make([]byte, MaxPayload+1), nil); err == nil {
		t.Fatal("oversized payload must be refused")
	}
}
