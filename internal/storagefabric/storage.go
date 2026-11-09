// Package storagefabric is the fixed root-broker storage capability.
// Remote bytes are UNTRUSTED; credentials never cross its response boundary.
package storagefabric

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const VaultDir = "/var/lib/mcpshka-vault/storage"
const StateDir = "/var/lib/mcpshka-storage"
const Worker = "/usr/local/libexec/mcpshka-broker"
const Rclone = "/usr/local/bin/rclone"
const MaxFileBytes = int64(256 << 20)

var ErrUnsupported = errors.New("UNSUPPORTED: official iCloud Drive host access not established; Apple web sessions disabled")
var ErrUnknown = errors.New("storage effect UNKNOWN; reconcile before retry")
var ErrInvalid = errors.New("invalid storage request")
var idPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

type Request struct {
	ArtifactSHA256 string   `json:"artifact_sha256,omitempty"`
	ArtifactSize   int64    `json:"artifact_size,omitempty"`
	Action         string   `json:"action"`
	Provider       string   `json:"provider,omitempty"`
	Path           string   `json:"path,omitempty"`
	Destination    string   `json:"destination,omitempty"`
	ArtifactPath   string   `json:"artifact_path,omitempty"`
	ID             string   `json:"id,omitempty"`
	Key            string   `json:"key,omitempty"`
	Owner          string   `json:"owner"`
	Token          string   `json:"token,omitempty"`
	Repositories   []string `json:"repositories,omitempty"`
}
type Provider struct {
	ID            string   `json:"id"`
	Backend       string   `json:"backend"`
	State         string   `json:"state"`
	Authenticated string   `json:"authenticated"`
	Namespace     string   `json:"namespace"`
	Authorize     string   `json:"authorize,omitempty"`
	Capabilities  []string `json:"capabilities"`
}
type Result struct {
	Workflow  *Workflow       `json:"workflow,omitempty"`
	Trust     string          `json:"trust"`
	ID        string          `json:"id,omitempty"`
	State     string          `json:"state"`
	Providers []Provider      `json:"providers,omitempty"`
	Entries   json.RawMessage `json:"entries,omitempty"`
	SHA256    string          `json:"sha256,omitempty"`
	Size      int64           `json:"size,omitempty"`
	LocalPath string          `json:"local_path,omitempty"`
	Message   string          `json:"message,omitempty"`
	// Format of a repository backup: "tar" (plain manifest + git bundles,
	// owner decision 26.10: code must be easy to open) or empty for the
	// older AEAD-encrypted ".enc" archives.
	Format string `json:"format,omitempty"`
}
type StorageProvider interface {
	Do(context.Context, Request) (Result, error)
}

func supported(p string) error {
	switch p {
	case "drive", "yandex", "dropbox", "onedrive":
		return nil
	case "iclouddrive":
		return ErrUnsupported
	}
	return ErrInvalid
}
func relative(p string, empty bool) bool {
	if p == "" {
		return empty
	}
	return len(p) <= 1024 && path.Clean(p) == p && !path.IsAbs(p) && p != "." && p != ".." && !strings.HasPrefix(p, "../") && !strings.ContainsAny(p, ":\\") && !strings.ContainsFunc(p, unicode.IsControl) && !strings.HasPrefix(p, "-") && !strings.HasPrefix(p, "MCPshka/.trash") && !strings.HasPrefix(p, "MCPshka/backups")
}
func Remote(provider, p string, empty bool) (string, error) {
	if e := supported(provider); e != nil {
		return "", e
	}
	if !relative(p, empty) {
		return "", ErrInvalid
	}
	// The whole cloud, as the owner asked (09.11): any file or folder. Still
	// no overwrite (--immutable), no purge — trash moves into MCPshka/.trash.
	return provider + ":" + p, nil
}
func Command(r Request, local string) ([]string, error) {
	src, e := Remote(r.Provider, r.Path, r.Action == "list" || r.Action == "mkdir")
	if e != nil {
		return nil, e
	}
	if (r.Action == "move" || r.Action == "rename" || r.Action == "trash") && r.Path == "MCPshka" {
		return nil, ErrInvalid // the folder holding .trash and backups stays put
	}
	var args []string
	switch r.Action {
	case "list":
		args = []string{"lsjson", src, "--max-depth=1"}
	case "stat":
		args = []string{"lsjson", src, "--stat"}
	case "mkdir":
		args = []string{"mkdir", src}
	case "move", "rename":
		dst, e := Remote(r.Provider, r.Destination, false)
		if e != nil {
			return nil, e
		}
		if r.Path == r.Destination {
			return nil, ErrInvalid
		}
		args = []string{"moveto", src, dst, "--immutable"}
	case "trash":
		if !idPattern.MatchString(r.ID) {
			return nil, ErrInvalid
		}
		args = []string{"moveto", src, r.Provider + ":MCPshka/.trash/" + r.ID + "/" + path.Base(r.Path), "--immutable"}
	case "upload":
		args = []string{"copyto", local, src, "--immutable"}
	case "download":
		args = []string{"copyto", src, local, "--immutable", "--max-transfer=256Mi"}
	default:
		return nil, ErrInvalid
	}
	return args, nil
}
func privateDir(dir string) error {
	st, e := os.Lstat(dir)
	if e != nil {
		return errors.New("storage private directory unavailable")
	}
	u, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm()&0077 != 0 || !ok || u.Uid != uint32(os.Geteuid()) {
		return errors.New("storage directory must be private and owned")
	}
	return nil
}
func privateFile(p string) ([]byte, error) {
	st, e := os.Lstat(p)
	if e != nil {
		return nil, e
	}
	u, ok := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || !ok || u.Nlink != 1 || u.Uid != uint32(os.Geteuid()) || st.Size() > 65536 {
		return nil, errors.New("unsafe storage file")
	}
	return os.ReadFile(p)
}
func atomicFile(p string, b []byte) error {
	dir := filepath.Dir(p)
	if e := privateDir(dir); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".write-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if e = os.Rename(name, p); e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

type Vault struct{ Dir string }

func (v Vault) Config(provider string) (string, error) {
	if e := supported(provider); e != nil {
		return "", e
	}
	if e := privateDir(v.Dir); e != nil {
		return "", e
	}
	p := filepath.Join(v.Dir, provider+".conf")
	if _, e := privateFile(p); e != nil {
		return "", errors.New("cloud credential unavailable")
	}
	return p, nil
}

// oauthAppValue bounds OAuth app identifiers written into rclone config lines.
var oauthAppValue = regexp.MustCompile(`^[A-Za-z0-9._~-]{8,256}$`)

// oneDriveValue bounds the OneDrive drive id and type written into config.
var oneDriveValue = regexp.MustCompile(`^[A-Za-z0-9!._-]{1,128}$`)

func (v Vault) Accept(provider, token string) error {
	if e := supported(provider); e != nil {
		return e
	}
	if e := privateDir(v.Dir); e != nil {
		return e
	}
	lock, err := providerLock(v.Dir, provider)
	if err != nil {
		return err
	}
	defer lock.Close()
	if len(token) > 3072 {
		return ErrInvalid
	}
	var t struct {
		Access    string `json:"access_token"`
		Refresh   string `json:"refresh_token"`
		Type      string `json:"token_type"`
		Expiry    string `json:"expiry"`
		ExpiresIn int64  `json:"expires_in"`
	}
	if json.Unmarshal([]byte(token), &t) != nil || t.Access == "" || t.ExpiresIn < 0 || strings.ContainsFunc(t.Access+t.Refresh+t.Type, unicode.IsControl) || strings.ContainsAny(t.Access+t.Refresh, "\\[]") {
		return ErrInvalid
	}
	// Preserve rclone's canonical OAuth field names, never caller-supplied config.
	var obj map[string]any
	if json.Unmarshal([]byte(token), &obj) != nil {
		return ErrInvalid
	}
	// A token issued to MCPshka's own OAuth app (web connect) refreshes only
	// with that app's client id and secret; they become rclone options.
	app := map[string]string{}
	for _, k := range []string{"client_id", "client_secret"} {
		if v, ok := obj[k]; ok {
			s, isString := v.(string)
			if !isString || !oauthAppValue.MatchString(s) {
				return ErrInvalid
			}
			app[k] = s
			delete(obj, k)
		}
	}
	if len(app) == 1 {
		return ErrInvalid
	}
	// OneDrive also needs the drive rclone talks to (Graph /me/drive).
	drive := map[string]string{}
	if provider == "onedrive" {
		for _, k := range []string{"drive_id", "drive_type"} {
			s, ok := obj[k].(string)
			if !ok || !oneDriveValue.MatchString(s) {
				return ErrInvalid
			}
			drive[k] = s
			delete(obj, k)
		}
	}
	for k := range obj {
		if k != "access_token" && k != "refresh_token" && k != "token_type" && k != "expiry" && k != "expires_in" {
			return ErrInvalid
		}
	}
	raw, e := json.Marshal(obj)
	if e != nil {
		return ErrInvalid
	}
	cfg := "[" + provider + "]\ntype = " + provider + "\ntoken = " + string(raw) + "\n"
	if len(app) == 2 {
		cfg += "client_id = " + app["client_id"] + "\nclient_secret = " + app["client_secret"] + "\n"
	}
	if provider == "drive" {
		cfg += "scope = drive\nuse_trash = true\n"
	}
	if provider == "onedrive" {
		cfg += "drive_id = " + drive["drive_id"] + "\ndrive_type = " + drive["drive_type"] + "\n"
	}
	return atomicFile(filepath.Join(v.Dir, provider+".conf"), []byte(cfg))
}

type Engine struct {
	Vault Vault
	Dir   string
}

func providerLock(dir, provider string) (*os.File, error) {
	if e := supported(provider); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filepath.Join(dir, provider+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errors.New("cloud busy; credential refresh serialized")
	}
	return f, nil
}
func (e Engine) providers() Result {
	out := Result{Trust: "UNTRUSTED", State: "observed"}
	for _, p := range []string{"drive", "yandex", "dropbox", "onedrive", "iclouddrive"} {
		v := Provider{ID: p, Backend: p, State: "needs_owner_auth", Authenticated: "unknown", Namespace: "", Authorize: "rclone authorize \"" + p + "\"", Capabilities: []string{"list", "stat", "mkdir", "upload", "download", "move", "rename", "trash"}}
		if p == "iclouddrive" {
			v.State = "UNSUPPORTED"
			v.Authorize = ""
			v.Capabilities = []string{}
		} else if _, err := e.Vault.Config(p); err == nil {
			v.State = "credential_present"
			v.Authenticated = "unverified"
		}
		out.Providers = append(out.Providers, v)
	}
	return out
}
func diskOK(dir string, need int64) error {
	var st syscall.Statfs_t
	if need < 0 || syscall.Statfs(dir, &st) != nil {
		return errors.New("storage disk probe failed")
	}
	total := st.Blocks * uint64(st.Bsize)
	free := st.Bavail * uint64(st.Bsize)
	reserve := max(uint64(3<<30), total/10)
	if free < reserve || uint64(need) > free-reserve {
		return errors.New("storage disk reserve insufficient")
	}
	return nil
}

type capBuffer struct {
	bytes.Buffer
	max int
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if len(p) > b.max-b.Len() {
		return 0, errors.New("storage output budget exceeded")
	}
	return b.Buffer.Write(p)
}
func command(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/nonexistent", "LANG=C.UTF-8"}
	var buf, errBuf capBuffer
	buf.max, errBuf.max = 60000, 4096
	cmd.Stdout = &buf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, &commandError{reason: rcloneReason(errBuf.String())}
	}
	return buf.Bytes(), nil
}

// commandError keeps why rclone failed: a swallowed stderr turned every
// failed read into "UNKNOWN, reconcile" with nothing to act on.
type commandError struct{ reason string }

func (e *commandError) Error() string { return "storage command failed: " + e.reason }

var (
	secretLike = regexp.MustCompile(`[A-Za-z0-9_\-./+=]{40,}`)
	authFail   = regexp.MustCompile(`(?i)invalid_grant|token (has been )?(expired|revoked)|couldn't fetch token|failed to (get|refresh) token|unauthori[sz]ed|\b401\b|invalid_client|access_denied`)
	notFound   = regexp.MustCompile(`(?i)directory not found|object not found|file not found|not found`)
	quotaFail  = regexp.MustCompile(`(?i)quota|rate ?limit|\b429\b|storageQuotaExceeded`)
	netFail    = regexp.MustCompile(`(?i)no such host|i/o timeout|connection (refused|reset)|TLS handshake|network is unreachable|context deadline`)
)

// rcloneReason names the failure class plus the last error line with anything
// token-like masked; credentials never appear in rclone's ERROR lines, the
// mask is a second fence.
func rcloneReason(stderr string) string {
	line := ""
	for _, l := range strings.Split(strings.TrimSpace(stderr), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
		}
	}
	line = secretLike.ReplaceAllString(line, "***")
	if len(line) > 240 {
		line = line[:240]
	}
	class := "ERROR"
	switch {
	case authFail.MatchString(stderr):
		class = "AUTH_REQUIRED (owner re-runs rclone authorize and storage_auth_accept)"
	case quotaFail.MatchString(stderr):
		class = "QUOTA_OR_RATE_LIMIT"
	case netFail.MatchString(stderr):
		class = "NETWORK"
	case notFound.MatchString(stderr):
		class = "NOT_FOUND"
	}
	if line == "" {
		return class
	}
	return class + ": " + line
}

func failureReason(err error) string {
	var ce *commandError
	if errors.As(err, &ce) {
		return ce.reason
	}
	return err.Error()
}

func (e Engine) rclone(ctx context.Context, provider string, args ...string) ([]byte, error) {
	lock, err := providerLock(e.Vault.Dir, provider)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	cfg, err := e.Vault.Config(provider)
	if err != nil {
		return nil, err
	}
	flags := []string{"--config=" + cfg, "--checkers=1", "--transfers=1", "--buffer-size=1Mi", "--multi-thread-streams=0", "--bwlimit=8Mi", "--retries=1", "--low-level-retries=1", "--contimeout=10s", "--timeout=60s", "--log-level=ERROR", "--stats=0", "--max-backlog=1000", "--max-transfer=256Mi", "--drive-skip-shortcuts=true"}
	out, err := command(ctx, Rclone, append(flags, args...)...)
	if err != nil {
		return nil, &rcloneFailure{reason: failureReason(err)}
	}
	return out, nil
}

// rcloneFailure is ErrUnknown for effects (errors.Is) and carries the reason.
type rcloneFailure struct{ reason string }

func (f *rcloneFailure) Error() string { return ErrUnknown.Error() + ": " + f.reason }
func (f *rcloneFailure) Unwrap() error { return ErrUnknown }

func reasonOf(err error) string {
	var f *rcloneFailure
	if errors.As(err, &f) {
		return f.reason
	}
	return err.Error()
}

type operation struct {
	Request     Request `json:"request"`
	Result      Result  `json:"result"`
	Fingerprint string  `json:"fingerprint"`
}

func (e Engine) opPath(id string) string { return filepath.Join(e.Dir, id+".json") }
func (e Engine) load(id, owner string) (operation, error) {
	if !idPattern.MatchString(id) {
		return operation{}, ErrInvalid
	}
	raw, err := privateFile(e.opPath(id))
	if err != nil {
		return operation{}, errors.New("storage operation unavailable")
	}
	var op operation
	if json.Unmarshal(raw, &op) != nil || op.Request.Owner != owner {
		return operation{}, errors.New("storage operation unavailable")
	}
	return op, nil
}
func (e Engine) save(op operation) error {
	raw, err := json.Marshal(op)
	if err != nil {
		return err
	}
	return atomicFile(e.opPath(op.Result.ID), raw)
}
func UnitArgs(id string, worker bool) []string {
	name := "mcpshka-storage-" + id
	args := []string{"--unit=" + name, "--quiet", "--property=Type=exec", "--property=User=root", "--property=Group=root", "--property=UMask=0077", "--property=RuntimeMaxSec=1800", "--property=MemoryMax=256M", "--property=CPUQuota=50%", "--property=TasksMax=24", "--property=NoNewPrivileges=yes", "--property=PrivateTmp=yes", "--property=PrivateDevices=yes", "--property=ProtectSystem=strict", "--property=ProtectHome=read-only", "--property=ReadWritePaths=" + VaultDir + " " + StateDir, "--property=CapabilityBoundingSet=CAP_DAC_READ_SEARCH", "--property=RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6", "--property=ProtectKernelTunables=yes", "--property=ProtectKernelModules=yes", "--property=ProtectControlGroups=yes", "--property=RestrictNamespaces=yes", "--property=StandardError=null"}
	if worker {
		return append(args, "--no-block", Worker, "storage-job", id)
	}
	// Short broker calls get their request on stdin, never in argv/journal.
	return append(args, "--collect", "--wait", "--pipe", Worker, "storage-request")
}
func (e Engine) Do(ctx context.Context, r Request) (Result, error) {
	empty := Result{Trust: "UNTRUSTED"}
	if r.Owner == "" || len(r.Owner) > 256 {
		return empty, ErrInvalid
	}
	switch r.Action {
	case "health":
		h, err := e.Health(ctx, time.Now().UTC())
		raw, _ := json.Marshal(h)
		return Result{Trust: "UNTRUSTED", State: h.State, Entries: raw}, err
	case "providers", "auth_status":
		return e.providers(), nil
	case "auth_accept":
		err := e.Vault.Accept(r.Provider, r.Token)
		return Result{Trust: "UNTRUSTED", State: "credential_present_unverified"}, err
	case "status", "backup_status":
		op, err := e.load(r.ID, r.Owner)
		if err != nil {
			return empty, err
		}
		if op.Result.State == "running" || op.Result.State == "pending" {
			raw, err := command(ctx, "/usr/bin/systemctl", "show", "--property=ActiveState", "--value", "mcpshka-storage-"+r.ID+".service")
			if err != nil || strings.TrimSpace(string(raw)) != "active" {
				op.Result.State = "UNKNOWN"
				op.Result.Message = "worker not confirmed active; do not replay with a new key"
			}
		}
		return op.Result, nil
	case "list", "stat":
		args, err := Command(r, "")
		if err != nil {
			return empty, err
		}
		raw, err := e.rclone(ctx, r.Provider, args...)
		if err != nil {
			// A read has no effect to reconcile: say why it failed.
			return empty, fmt.Errorf("storage %s failed: %s", r.Action, reasonOf(err))
		}
		if !json.Valid(raw) {
			return empty, errors.New("invalid remote metadata")
		}
		return Result{Trust: "UNTRUSTED", State: "observed", Entries: raw}, nil
	case "backup_plan":
		return e.backupPlan(ctx, r)
	case "restore_plan":
		return e.restorePlan(ctx, r)
	}
	if r.Action != "backup_create" && r.Action != "backup_verify" {
		if _, err := Command(Request{Action: r.Action, Provider: r.Provider, Path: r.Path, Destination: r.Destination, ID: strings.Repeat("a", 32)}, "staging"); err != nil {
			return empty, err
		}
	}
	if r.Key == "" || len(r.Key) > 256 || r.Token != "" {
		return empty, ErrInvalid
	}
	// Owner and retry key select an immutable durable operation identity.
	sum := sha256.Sum256([]byte(r.Owner + "\x00" + r.Key))
	r.ID = hex.EncodeToString(sum[:16])
	raw, _ := json.Marshal(r)
	fp := sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(fp[:])
	if old, err := e.load(r.ID, r.Owner); err == nil {
		if old.Fingerprint != fingerprint {
			return empty, errors.New("storage retry key conflict")
		}
		return old.Result, nil
	}
	if _, err := os.Lstat(e.opPath(r.ID)); !os.IsNotExist(err) {
		return empty, errors.New("storage operation requires reconciliation")
	}
	entries, err := os.ReadDir(e.Dir)
	if err != nil {
		return empty, err
	}
	if len(entries) > 1000 {
		return empty, errors.New("storage journal capacity reached; owner review required")
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := privateFile(filepath.Join(e.Dir, entry.Name()))
		if err != nil {
			return empty, err
		}
		var active operation
		if json.Unmarshal(raw, &active) != nil {
			return empty, ErrInvalid
		}
		if r.Action == "backup_verify" && active.Result.ID == r.Destination && active.Request.Action == "backup_create" && active.Result.State == "UNKNOWN" && active.Result.SHA256 != "" {
			continue
		}
		if active.Result.State == "pending" || active.Result.State == "running" || active.Result.State == "UNKNOWN" {
			return empty, errors.New("storage worker busy or UNKNOWN; reconcile its status first")
		}
	}
	if err := diskOK(e.Dir, 3*MaxFileBytes); err != nil {
		return empty, err
	}
	op := operation{Request: r, Fingerprint: fingerprint, Result: Result{Trust: "UNTRUSTED", ID: r.ID, State: "pending"}}
	if r.Action == "backup_create" || r.Action == "backup_verify" {
		if err := e.checkpoint(&op, "admitted", nil); err != nil {
			return empty, err
		}
	} else if err := e.save(op); err != nil {
		return empty, err
	}
	if _, err := command(ctx, "/usr/bin/systemd-run", UnitArgs(r.ID, true)...); err != nil {
		op.Result.State = "UNKNOWN"
		op.Result.Message = "launch outcome unknown; probe status"
		_ = e.save(op)
	}
	return op.Result, nil
}
func (e Engine) RunJob(ctx context.Context, id string) error {
	if !idPattern.MatchString(id) {
		return ErrInvalid
	}
	raw, err := privateFile(e.opPath(id))
	if err != nil {
		return err
	}
	var op operation
	if json.Unmarshal(raw, &op) != nil || op.Result.ID != id || op.Result.State != "pending" {
		return ErrInvalid
	}
	if op.Result.Workflow != nil && op.Result.Workflow.Schema != BackupSchema {
		return errors.New("backup workflow schema incompatible: HOLD")
	}
	op.Result.State = "running"
	if err = e.save(op); err != nil {
		return err
	}
	switch op.Request.Action {
	case "backup_create":
		err = e.createBackup(ctx, &op)
	case "backup_verify":
		err = e.verifyBackup(ctx, &op)
	default:
		err = e.transfer(ctx, &op)
	}
	if err != nil {
		op.Result.State = "failed"
		if errors.Is(err, ErrUnknown) {
			op.Result.State = "UNKNOWN"
		}
		op.Result.Message = "operation failed; inspect source/destination before retry: " + reasonOf(err)
	} else {
		op.Result.State = "done"
	}
	return e.save(op)
}
func (e Engine) transfer(ctx context.Context, op *operation) error {
	r := op.Request
	local := ""
	if r.Action == "upload" {
		p := r.ArtifactPath
		if filepath.Dir(p) != "/var/lib/mcpshka/artifact-inbox" || !strings.HasSuffix(p, ".blob") {
			return ErrInvalid
		}
		source, err := openUploadSource(p)
		if err != nil {
			return err
		}
		defer source.Close()
		local = filepath.Join(e.Dir, "staging", r.ID+".upload")
		if err = stageUpload(source, local, r.ArtifactSHA256, r.ArtifactSize); err != nil {
			return err
		}
		defer os.Remove(local)
	}
	if r.Action == "download" {
		local = filepath.Join(e.Dir, "staging", r.ID+".blob")
		if _, err := os.Lstat(local); !os.IsNotExist(err) {
			return ErrInvalid
		}
	}
	args, err := Command(r, local)
	if err != nil {
		return err
	}
	if _, err = e.rclone(ctx, r.Provider, args...); err != nil {
		return err
	}
	if r.Action == "download" {
		digest, size, err := hashFile(local)
		if err != nil {
			return err
		}
		op.Result.SHA256 = digest
		op.Result.Size = size
		op.Result.LocalPath = local
	}
	if r.Action == "trash" {
		op.Result.Message = "moved into MCPshka/.trash/" + r.ID + "; no provider purge"
	}
	return nil
}
func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, MaxFileBytes+1))
	if err != nil || n > MaxFileBytes {
		return "", 0, errors.New("file budget exceeded")
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
func RandomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", b)
}
