// Package webpush sends Web Push (RFC 8291 aes128gcm + RFC 8292 VAPID) to the
// owner's installed MCPshka PWA. Standard library only.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxSubscriptions = 8

// Push services that a browser may hand out; anything else is refused (no SSRF).
var pushHosts = []string{"web.push.apple.com", "fcm.googleapis.com", "updates.push.services.mozilla.com", "push.services.mozilla.com", "notify.windows.com"}

type Keys struct {
	P256dh string `json:"p256dh"`
	Auth   string `json:"auth"`
}

type Subscription struct {
	Endpoint  string    `json:"endpoint"`
	Keys      Keys      `json:"keys"`
	CreatedAt time.Time `json:"created_at"`
}

// Store keeps the VAPID key and subscriptions in one private directory.
type Store struct {
	dir    string
	mu     sync.Mutex
	client *http.Client
	now    func() time.Time
}

var (
	sharedOnce sync.Once
	shared     *Store
)

// Shared returns the process-wide store (portal and notifier use the same one).
func Shared(dir string) *Store {
	sharedOnce.Do(func() { shared = Open(dir) })
	return shared
}

// Dir is the private directory next to the server state.
func Dir(stateDir string) string { return filepath.Join(filepath.Dir(stateDir), "webpush") }

func Open(dir string) *Store {
	return &Store{dir: dir, client: &http.Client{Timeout: 10 * time.Second}, now: time.Now}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
func unb64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func (s *Store) key() (*ecdsa.PrivateKey, error) {
	path := filepath.Join(s.dir, "vapid.pem")
	if raw, err := os.ReadFile(path); err == nil {
		blk, _ := pem.Decode(raw)
		if blk == nil {
			return nil, errors.New("WEBPUSH_KEY_CORRUPTED")
		}
		return x509.ParseECPrivateKey(blk.Bytes)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	if err := writeFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})); err != nil {
		return nil, err
	}
	return k, nil
}

func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func rawPublic(k *ecdsa.PrivateKey) ([]byte, error) {
	pub, err := k.PublicKey.ECDH()
	if err != nil {
		return nil, err
	}
	return pub.Bytes(), nil
}

// PublicKey is the applicationServerKey for pushManager.subscribe.
func (s *Store) PublicKey() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, err := s.key()
	if err != nil {
		return "", err
	}
	raw, err := rawPublic(k)
	return b64(raw), err
}

func (s *Store) list() ([]Subscription, error) {
	raw, err := os.ReadFile(filepath.Join(s.dir, "subscriptions.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Subscription
	if json.Unmarshal(raw, &out) != nil {
		return nil, errors.New("WEBPUSH_STATE_CORRUPTED")
	}
	return out, nil
}

func (s *Store) save(subs []Subscription) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	raw, _ := json.Marshal(subs)
	return writeFile(filepath.Join(s.dir, "subscriptions.json"), raw)
}

func (s *Store) List() ([]Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list()
}

// Validate refuses endpoints outside known push services and malformed keys.
func Validate(sub Subscription) error {
	u, err := url.Parse(sub.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || len(sub.Endpoint) > 1024 {
		return errors.New("WEBPUSH_ENDPOINT_INVALID")
	}
	host := strings.ToLower(u.Hostname())
	ok := false
	for _, h := range pushHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			ok = true
		}
	}
	if !ok {
		return errors.New("WEBPUSH_ENDPOINT_NOT_ALLOWED")
	}
	if p, err := unb64(sub.Keys.P256dh); err != nil || len(p) != 65 {
		return errors.New("WEBPUSH_KEY_INVALID")
	}
	if a, err := unb64(sub.Keys.Auth); err != nil || len(a) != 16 {
		return errors.New("WEBPUSH_AUTH_INVALID")
	}
	return nil
}

// Add stores a subscription (same endpoint replaces; oldest dropped past the cap).
func (s *Store) Add(sub Subscription) error {
	if err := Validate(sub); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	subs, err := s.list()
	if err != nil {
		return err
	}
	sub.CreatedAt = s.now().UTC()
	out := []Subscription{}
	for _, x := range subs {
		if x.Endpoint != sub.Endpoint {
			out = append(out, x)
		}
	}
	out = append(out, sub)
	if len(out) > maxSubscriptions {
		out = out[len(out)-maxSubscriptions:]
	}
	return s.save(out)
}

func (s *Store) Remove(endpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	subs, err := s.list()
	if err != nil {
		return err
	}
	out := []Subscription{}
	for _, x := range subs {
		if x.Endpoint != endpoint {
			out = append(out, x)
		}
	}
	return s.save(out)
}

// MaxPayload is the largest plaintext one aes128gcm record carries in a
// 4096-byte push message (RFC 8291 §4: 4096 − 86 header − 16 tag − 1 pad).
const MaxPayload = 3993

// Encrypt builds an RFC 8291 aes128gcm body for one subscription.
func Encrypt(sub Subscription, payload []byte, random io.Reader) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, errors.New("WEBPUSH_PAYLOAD_TOO_LARGE")
	}
	uaRaw, err := unb64(sub.Keys.P256dh)
	if err != nil {
		return nil, err
	}
	auth, err := unb64(sub.Keys.Auth)
	if err != nil {
		return nil, err
	}
	ua, err := ecdh.P256().NewPublicKey(uaRaw)
	if err != nil {
		return nil, err
	}
	as, err := ecdh.P256().GenerateKey(random)
	if err != nil {
		return nil, err
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(random, salt); err != nil {
		return nil, err
	}
	asRaw := as.PublicKey().Bytes()
	prkKey, err := hkdf.Extract(sha256.New, shared, auth)
	if err != nil {
		return nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(uaRaw)+string(asRaw), 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	body.Write(salt)
	_ = binary.Write(&body, binary.BigEndian, uint32(4096))
	body.WriteByte(byte(len(asRaw)))
	body.Write(asRaw)
	body.Write(gcm.Seal(nil, nonce, append(append([]byte{}, payload...), 2), nil))
	return body.Bytes(), nil
}

// vapid signs the RFC 8292 JWT for the push service origin.
func vapid(k *ecdsa.PrivateKey, endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	head := b64([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": subject})
	signing := head + "." + b64(claims)
	sum := sha256.Sum256([]byte(signing))
	r, sv, err := ecdsa.Sign(rand.Reader, k, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return signing + "." + b64(sig), nil
}

// Message is what the service worker shows.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Tag   string `json:"tag,omitempty"`
}

// Send pushes to every subscription; gone ones (404/410) are dropped.
// It returns how many push services accepted the message.
func (s *Store) Send(ctx context.Context, subject string, m Message) (int, error) {
	for r := []rune(m.Body); ; r = r[:len(r)*3/4] {
		m.Body = string(r)
		if b, _ := json.Marshal(m); len(b) <= MaxPayload || len(r) == 0 {
			break
		}
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	k, err := s.key()
	var subs []Subscription
	if err == nil {
		subs, err = s.list()
	}
	s.mu.Unlock()
	if err != nil {
		return 0, err
	}
	raw, err := rawPublic(k)
	if err != nil {
		return 0, err
	}
	sent := 0
	var lastErr error
	for _, sub := range subs {
		body, err := Encrypt(sub, payload, rand.Reader)
		if err != nil {
			lastErr = err
			continue
		}
		jwt, err := vapid(k, sub.Endpoint, subject, s.now())
		if err != nil {
			lastErr = err
			continue
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
		req.Header.Set("Authorization", "vapid t="+jwt+", k="+b64(raw))
		req.Header.Set("Content-Encoding", "aes128gcm")
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("TTL", "3600")
		req.Header.Set("Urgency", "high")
		if m.Tag != "" {
			req.Header.Set("Topic", topic(m.Tag))
		}
		resp, err := s.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		switch {
		case resp.StatusCode/100 == 2:
			sent++
		case resp.StatusCode == 404 || resp.StatusCode == 410:
			_ = s.Remove(sub.Endpoint)
		default:
			lastErr = fmt.Errorf("WEBPUSH_HTTP_%d", resp.StatusCode)
		}
	}
	if sent == 0 && lastErr != nil {
		return 0, lastErr
	}
	return sent, nil
}

// topic folds a tag into the 32-char URL-safe Topic header (same tag replaces
// an undelivered older push).
func topic(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return b64(sum[:])[:32]
}
