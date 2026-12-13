package artifacts

// This store stages exact, pre-authorized bytes. It never accepts a source path
// or establishes the identity of an HTTP peer. Only an authenticated publisher
// and a separately verified private ingress may call these interfaces.
import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrPublicationNotFound  = errors.New("publication not found")
	ErrPublicationConflict  = errors.New("publication retry key refers to different inputs")
	ErrPublicationIntegrity = errors.New("publication bytes do not match expected size and SHA-256")
	ErrPublicationQuota     = errors.New("publication quota exceeded")
	publicationDigest       = regexp.MustCompile("^[0-9a-f]{64}$")
)

const (
	maxPublicationFiles       = 16
	maxPublicationTTL         = 24 * time.Hour
	publicationDownloadPrefix = "/owner-artifacts/"
	maxPublicationRecord      = 16 << 10
)

type PublicationLimits struct {
	MaxBytes   int64
	MaxRecords int
}
type PublicationInput struct {
	Name   string
	Size   int64
	SHA256 string
	// Open reopens a source already checked by the registered-project policy.
	// The returned descriptor must refer to the approved, regular source file.
	Open func() (io.ReadCloser, error) `json:"-"`
}
type PublicationRequest struct {
	Principal, Audience, Key string
	TTL                      time.Duration
	Files                    []PublicationInput
	ZIPName                  string
	ScopePin                 string
}
type PublishedFile struct {
	Name         string `json:"name"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	MIME         string `json:"mime_type"`
	DownloadPath string `json:"download_path"`
}
type Publication struct {
	ID        string          `json:"operation_id"`
	Status    string          `json:"status"`
	ExpiresAt time.Time       `json:"expires_at"`
	Files     []PublishedFile `json:"files"`
}
type publicationRecord struct {
	Publication
	Principal   string
	Audience    string
	Fingerprint string
	CreatedAt   time.Time
	Revoked     bool
}
type PublicationStore struct {
	root     *os.Root
	lockFile *os.File
	mu       sync.Mutex
	limits   PublicationLimits
	now      func() time.Time
}

// OpenPublicationStore takes an existing service-owned, mode-0700 directory on
// persistent storage. Never point it at a shared directory or a served tree.
func OpenPublicationStore(dir string, limits PublicationLimits) (*PublicationStore, error) {
	if limits.MaxBytes <= 0 || limits.MaxBytes > 1<<40 || limits.MaxRecords < 1 || limits.MaxRecords > 32768 {
		return nil, ErrPublicationQuota
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != 0700 || !ok || owner.Uid != uint32(os.Geteuid()) {
		return nil, errors.New("publication root must be private and service-owned")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*PublicationStore, error) { root.Close(); return nil, err }
	lf, err := root.OpenFile(".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return fail(err)
	}
	s := &PublicationStore{root: root, lockFile: lf, limits: limits, now: time.Now}
	if err = s.lock(); err != nil {
		s.Close()
		return nil, err
	}
	_, _, err = s.reapLocked(true)
	s.unlock()
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Close is called only after request handlers and publisher jobs have stopped.
func (s *PublicationStore) Close() error { return errors.Join(s.lockFile.Close(), s.root.Close()) }
func (s *PublicationStore) lock() error {
	s.mu.Lock()
	if err := syscall.Flock(int(s.lockFile.Fd()), syscall.LOCK_EX); err != nil {
		s.mu.Unlock()
		return err
	}
	return nil
}
func (s *PublicationStore) unlock() {
	_ = syscall.Flock(int(s.lockFile.Fd()), syscall.LOCK_UN)
	s.mu.Unlock()
}
func (s *PublicationStore) syncDir(path string) error {
	f, err := s.root.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func pubHash(value []byte) string { h := sha256.Sum256(value); return hex.EncodeToString(h[:]) }
func pubName(name string) bool {
	return name != "" && len(name) <= 180 && utf8.ValidString(name) && name == strings.TrimSpace(name) && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\:") && strings.IndexFunc(name, unicode.IsControl) < 0
}
func validPublicationIdentity(value string) bool {
	return value != "" && len(value) <= 256 && utf8.ValidString(value) && value == strings.TrimSpace(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}
func (s *PublicationStore) validate(in PublicationRequest) (string, string, int64, error) {
	if !validPublicationIdentity(in.Principal) || !validPublicationIdentity(in.Audience) || !validPublicationIdentity(in.Key) || in.TTL < time.Minute || in.TTL > maxPublicationTTL || len(in.Files) < 1 || len(in.Files) > maxPublicationFiles {
		return "", "", 0, errors.New("invalid publication scope, time, or file count")
	}
	if in.ZIPName != "" && (!pubName(in.ZIPName) || !strings.EqualFold(filepath.Ext(in.ZIPName), ".zip")) {
		return "", "", 0, errors.New("invalid ZIP name")
	}
	var total int64
	names := make(map[string]bool, len(in.Files))
	for _, f := range in.Files {
		if !pubName(f.Name) || names[strings.ToLower(f.Name)] || !publicationDigest.MatchString(f.SHA256) || f.Open == nil || f.Size < 0 {
			return "", "", 0, errors.New("invalid publication file metadata")
		}
		if f.Size > s.limits.MaxBytes-total {
			return "", "", 0, ErrPublicationQuota
		}
		names[strings.ToLower(f.Name)] = true
		total += f.Size
	}
	identity, _ := json.Marshal([2]string{in.Principal, in.Key})
	payload, _ := json.Marshal(in)
	return pubHash(identity), pubHash(payload), total, nil
}
func (s *PublicationStore) read(id string) (publicationRecord, error) {
	var r publicationRecord
	if !publicationDigest.MatchString(id) {
		return r, ErrPublicationNotFound
	}
	file, err := s.root.OpenFile(id+"/record.json", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return r, ErrPublicationNotFound
	}
	if err != nil {
		return r, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPublicationRecord {
		return r, ErrPublicationIntegrity
	}
	b, err := io.ReadAll(io.LimitReader(file, maxPublicationRecord+1))
	if err != nil {
		return r, err
	}
	if len(b) > maxPublicationRecord || json.Unmarshal(b, &r) != nil || r.ID != id || len(r.Files) == 0 || len(r.Files) > maxPublicationFiles || !validPublicationIdentity(r.Principal) || !validPublicationIdentity(r.Audience) || !publicationDigest.MatchString(r.Fingerprint) {
		return r, ErrPublicationIntegrity
	}
	for i, v := range r.Files {
		if !pubName(v.Name) || v.Size < 0 || v.Size > s.limits.MaxBytes || !publicationDigest.MatchString(v.SHA256) || v.MIME != publicationMIME(v.Name) || v.DownloadPath != publicationDownloadPrefix+id+"/"+strconv.Itoa(i) {
			return r, ErrPublicationIntegrity
		}
	}
	return r, nil
}
func (s *PublicationStore) state(r publicationRecord) Publication {
	p := r.Publication
	switch {
	case r.Revoked:
		p.Status = "REVOKED"
	case !s.now().Before(r.ExpiresAt):
		p.Status = "EXPIRED"
	default:
		p.Status = "STAGED" // the private HTTPS probe is a separate boundary.
	}
	return p
}
func (s *PublicationStore) writeRecord(dest string, r publicationRecord) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(data) > maxPublicationRecord {
		return ErrPublicationIntegrity
	}
	f, err := s.root.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err = errors.Join(writeErr, syncErr, closeErr); err != nil {
		_ = s.root.Remove(dest)
	}
	return err
}
func pubRandom() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}
func publicationMIME(name string) string {
	mimeType := mime.TypeByExtension(filepath.Ext(name))
	if mimeType == "" {
		return "application/octet-stream"
	}
	return mimeType
}

type publicationReader struct {
	ctx context.Context
	r   io.Reader
}

func (r publicationReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}
func (s *PublicationStore) stageFile(ctx context.Context, dest string, in PublicationInput) error {
	out, err := s.root.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	if err = copyPublicationInput(ctx, out, in); err != nil {
		return err
	}
	if err = out.Chmod(0400); err != nil {
		return err
	}
	return out.Sync()
}

// Publish stores the entire file set or none of it. An already committed
// (including expired/revoked) result is observed by the same caller and key;
// it never reopens source files or renews the lease.
func (s *PublicationStore) Publish(ctx context.Context, in PublicationRequest) (Publication, error) {
	id, fp, total, err := s.validate(in)
	if err != nil {
		return Publication{}, err
	}
	if err = ctx.Err(); err != nil {
		return Publication{}, err
	}
	if err = s.lock(); err != nil {
		return Publication{}, err
	}
	defer s.unlock()
	if r, e := s.read(id); e == nil {
		if r.Fingerprint != fp {
			return Publication{}, ErrPublicationConflict
		}
		return s.state(r), nil
	} else if !errors.Is(e, ErrPublicationNotFound) {
		return Publication{}, e
	}
	// No network access or caller-supplied paths under this lock.
	records, used, err := s.reapLocked(false)
	if err != nil {
		return Publication{}, err
	}
	if records >= s.limits.MaxRecords || total > s.limits.MaxBytes-used {
		return Publication{}, ErrPublicationQuota
	}
	nonce, err := pubRandom()
	if err != nil {
		return Publication{}, err
	}
	stage := ".stage-" + nonce
	if err = s.root.Mkdir(stage, 0700); err != nil {
		return Publication{}, err
	}
	defer s.root.RemoveAll(stage)
	files := make([]PublishedFile, 0, len(in.Files))
	if in.ZIPName != "" {
		file, e := s.stageZIP(ctx, stage+"/data-0", id, in, s.limits.MaxBytes-used)
		if e != nil {
			return Publication{}, e
		}
		files = append(files, file)
	} else {
		for i, f := range in.Files {
			if err = s.stageFile(ctx, stage+"/data-"+strconv.Itoa(i), f); err != nil {
				return Publication{}, err
			}
			files = append(files, PublishedFile{Name: f.Name, Size: f.Size, SHA256: f.SHA256, MIME: publicationMIME(f.Name), DownloadPath: publicationDownloadPrefix + id + "/" + strconv.Itoa(i)})
		}
	}
	now := s.now().UTC()
	r := publicationRecord{Publication: Publication{ID: id, ExpiresAt: now.Add(in.TTL), Files: files}, Principal: in.Principal, Audience: in.Audience, Fingerprint: fp, CreatedAt: now}
	if err = s.writeRecord(stage+"/record.json", r); err != nil {
		return Publication{}, err
	}
	if err = s.syncDir(stage); err != nil {
		return Publication{}, err
	}
	if err = ctx.Err(); err != nil {
		return Publication{}, err
	}
	if err = s.root.Rename(stage, id); err != nil {
		return Publication{}, err
	}
	if err = s.syncDir("."); err != nil {
		return Publication{}, fmt.Errorf("publication outcome needs reconciliation with the same key: %w", err)
	}
	return s.state(r), nil
}

func (s *PublicationStore) Status(principal, id string) (Publication, error) {
	r, err := s.read(id)
	if err != nil {
		return Publication{}, err
	}
	if r.Principal != principal {
		return Publication{}, ErrPublicationNotFound
	}
	return s.state(r), nil
}
func (s *PublicationStore) Revoke(principal, id string) error {
	if err := s.lock(); err != nil {
		return err
	}
	defer s.unlock()
	r, err := s.read(id)
	if err != nil {
		return err
	}
	if r.Principal != principal {
		return ErrPublicationNotFound
	}
	if r.Revoked {
		return nil
	}
	nonce, err := pubRandom()
	if err != nil {
		return err
	}
	r.Revoked = true
	tmp := id + "/.record-" + nonce
	if err = s.writeRecord(tmp, r); err != nil {
		return err
	}
	defer s.root.Remove(tmp)
	if err = s.root.Rename(tmp, id+"/record.json"); err != nil {
		return err
	}
	if err = s.syncDir(id); err != nil {
		return fmt.Errorf("revocation outcome needs status reconciliation: %w", err)
	}
	return nil
}

// Sweep removes stale staging and expired or revoked bytes. Small receipts
// remain to prevent replay; when the receipt count is full it fails closed.
func (s *PublicationStore) Sweep() error {
	if err := s.lock(); err != nil {
		return err
	}
	defer s.unlock()
	_, _, err := s.reapLocked(false)
	return err
}
func (s *PublicationStore) reapLocked(verify bool) (records int, used int64, err error) {
	f, err := s.root.Open(".")
	if err != nil {
		return 0, 0, err
	}
	entries, err := f.ReadDir(s.limits.MaxRecords*2 + 32)
	f.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, 0, err
	}
	if len(entries) >= s.limits.MaxRecords*2+32 {
		return 0, 0, ErrPublicationQuota
	}
	for _, e := range entries {
		id := e.Name()
		if strings.HasPrefix(id, ".stage-") && len(id) == 39 {
			if err = s.root.RemoveAll(id); err != nil {
				return
			}
			continue
		}
		if !publicationDigest.MatchString(id) {
			continue
		}
		records++
		r, e := s.read(id)
		if e != nil {
			return 0, 0, e
		}
		expired := s.state(r).Status != "STAGED"
		for i, item := range r.Files {
			if expired {
				p := id + "/data-" + strconv.Itoa(i)
				if e = s.root.Remove(p); e != nil && !errors.Is(e, os.ErrNotExist) {
					return 0, 0, e
				}
			} else {
				if item.Size > s.limits.MaxBytes-used {
					return 0, 0, ErrPublicationQuota
				}
				used += item.Size
				if verify {
					data, e := s.root.OpenFile(id+"/data-"+strconv.Itoa(i), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
					if e != nil {
						return 0, 0, e
					}
					info, e := data.Stat()
					if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0400 || info.Size() != item.Size {
						data.Close()
						return 0, 0, ErrPublicationIntegrity
					}
					h := sha256.New()
					n, e := io.Copy(h, io.LimitReader(data, item.Size+1))
					data.Close()
					if e != nil || n != item.Size || hex.EncodeToString(h.Sum(nil)) != item.SHA256 {
						return 0, 0, ErrPublicationIntegrity
					}
				}
			}
		}
	}
	return records, used, nil
}

// DownloadHandler must be mounted only behind the dedicated private ingress.
// audience must come from trusted ingress context, never a request header
// supplied by a caller or a public reverse-proxy connection.
func (s *PublicationStore) DownloadHandler(identity func(*http.Request) (string, bool)) http.Handler {
	return s.downloadHandler(identity, publicationDownloadPrefix)
}

// Serve strips the registered mount before forwarding to the Unix socket.
// Select exactly one path convention per listener, never a fallback.
func (s *PublicationStore) downloadHandler(identity func(*http.Request) (string, bool), prefix string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if identity == nil {
			http.NotFound(w, r)
			return
		}
		aud, ok := identity(r)
		if !ok || !validPublicationIdentity(aud) {
			http.NotFound(w, r)
			return
		}
		if r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		route, ok := strings.CutPrefix(r.URL.Path, prefix)
		id, index, split := strings.Cut(route, "/")
		n, err := strconv.Atoi(index)
		if !ok || !split || err != nil || n < 0 || n >= maxPublicationFiles || index != strconv.Itoa(n) {
			http.NotFound(w, r)
			return
		}
		rec, err := s.read(id)
		if err != nil || rec.Audience != aud || n >= len(rec.Files) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if s.state(rec).Status != "STAGED" {
			w.WriteHeader(http.StatusGone)
			return
		}
		item := rec.Files[n]
		f, err := s.root.OpenFile(id+"/data-"+index, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0400 || info.Size() != item.Size {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", item.MIME)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": item.Name}))
		w.Header().Set("ETag", `"sha256-`+item.SHA256+`"`)
		w.Header().Set("X-Content-SHA256", item.SHA256)
		http.ServeContent(w, r, item.Name, rec.CreatedAt, f)
	})
}
