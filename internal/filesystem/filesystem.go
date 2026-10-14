package filesystem

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mcpshka/internal/audit"
	"mcpshka/internal/policy"
	"mcpshka/internal/trust"
)

var errResultLimit = errors.New("result limit reached")

const (
	DefaultReadLimit  = 16 * 1024
	MaxReadLimit      = 64 * 1024
	DefaultListLimit  = 200
	MaxListLimit      = 1000
	DefaultFindLimit  = 50
	MaxFindLimit      = 200
	MaxSearchFileSize = 4 * 1024 * 1024
	MaxPatchFileSize  = 4 * 1024 * 1024
	MaxHashFileSize   = 16 * 1024 * 1024
)

type Service struct {
	policy *policy.Policy
	audit  *audit.Logger
	rgPath string
}

func New(p *policy.Policy) *Service {
	return NewWithAudit(p, nil)
}

func NewWithAudit(p *policy.Policy, logger *audit.Logger) *Service {
	if p == nil {
		p = policy.Default()
	}
	rgPath, _ := exec.LookPath("rg")
	return &Service{policy: p, audit: logger, rgPath: rgPath}
}

type Entry struct {
	Path    string    "json:\"path\""
	Type    string    "json:\"type\""
	Size    int64     "json:\"size,omitempty\""
	Mode    string    "json:\"mode,omitempty\""
	ModTime time.Time "json:\"mod_time,omitempty\""
}

type ListResult struct {
	Trust     trust.Label `json:"trust"`
	Root      string      "json:\"root\""
	Entries   []Entry     "json:\"entries\""
	Truncated bool        "json:\"truncated\""
}

func (s *Service) List(path string, depth, maxEntries int) (ListResult, error) {
	root, err := s.policy.ResolveExisting(path)
	if err != nil {
		return ListResult{}, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return ListResult{}, err
	}
	if !info.IsDir() {
		return ListResult{}, fmt.Errorf("not a directory: %s", root)
	}
	if depth <= 0 {
		depth = 1
	}
	if depth > 4 {
		depth = 4
	}
	if maxEntries <= 0 {
		maxEntries = DefaultListLimit
	}
	if maxEntries > MaxListLimit {
		maxEntries = MaxListLimit
	}

	result := ListResult{Trust: trust.Untrusted, Root: root}
	var walk func(string, int) error
	walk = func(dir string, level int) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, de := range entries {
			if len(result.Entries) >= maxEntries {
				result.Truncated = true
				return nil
			}
			full := filepath.Join(dir, de.Name())
			info, err := os.Lstat(full)
			if err != nil {
				return err
			}
			typ := "file"
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				typ = "symlink"
			case info.IsDir():
				typ = "directory"
			case !info.Mode().IsRegular():
				typ = "other"
			}
			result.Entries = append(result.Entries, Entry{
				Path: full, Type: typ, Size: info.Size(),
				Mode: info.Mode().String(), ModTime: info.ModTime().UTC(),
			})
			if typ == "directory" && level < depth {
				if err := walk(full, level+1); err != nil {
					return err
				}
				if result.Truncated {
					return nil
				}
			}
		}
		return nil
	}
	if err := walk(root, 1); err != nil {
		return ListResult{}, err
	}
	return result, nil
}

type ReadResult struct {
	Trust         trust.Label `json:"trust"`
	Path          string      "json:\"path\""
	Encoding      string      "json:\"encoding\""
	Text          string      "json:\"text,omitempty\""
	Base64        string      "json:\"base64,omitempty\""
	Cursor        int64       "json:\"cursor\""
	NextCursor    int64       "json:\"next_cursor\""
	TotalBytes    int64       "json:\"total_bytes\""
	Truncated     bool        "json:\"truncated\""
	HasEarlier    bool        "json:\"has_earlier\""
	SHA256        string      "json:\"sha256,omitempty\""
	HashAvailable bool        "json:\"hash_available\""
}

func (s *Service) Read(path string, cursor int64, limit int, tail bool) (ReadResult, error) {
	real, err := s.policy.ResolveExisting(path)
	if err != nil {
		return ReadResult{}, err
	}
	f, err := os.Open(real)
	if err != nil {
		return ReadResult{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ReadResult{}, err
	}
	if !info.Mode().IsRegular() {
		return ReadResult{}, fmt.Errorf("not a regular file: %s", real)
	}
	if limit <= 0 {
		limit = DefaultReadLimit
	}
	if limit > MaxReadLimit {
		limit = MaxReadLimit
	}
	total := info.Size()
	if tail {
		cursor = total - int64(limit)
		if cursor < 0 {
			cursor = 0
		}
	}
	if cursor < 0 {
		return ReadResult{}, errors.New("cursor must be >= 0")
	}
	if cursor > total {
		cursor = total
	}
	if _, err := f.Seek(cursor, io.SeekStart); err != nil {
		return ReadResult{}, err
	}
	buf := make([]byte, limit)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return ReadResult{}, err
	}
	buf = buf[:n]
	next := cursor + int64(n)
	out := ReadResult{
		Trust: trust.Untrusted, Path: real, Cursor: cursor, NextCursor: next, TotalBytes: total,
		Truncated: next < total, HasEarlier: cursor > 0,
	}
	if utf8.Valid(buf) {
		out.Encoding = "utf-8"
		out.Text = string(buf)
	} else {
		out.Encoding = "base64"
		out.Base64 = base64.StdEncoding.EncodeToString(buf)
	}
	if total <= MaxHashFileSize {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return ReadResult{}, err
		}
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return ReadResult{}, err
		}
		out.SHA256 = hex.EncodeToString(h.Sum(nil))
		out.HashAvailable = true
	}
	return out, nil
}

type Match struct {
	Path string "json:\"path\""
	Line int    "json:\"line,omitempty\""
	Text string "json:\"text,omitempty\""
}

type FindResult struct {
	Trust     trust.Label `json:"trust"`
	Root      string      "json:\"root\""
	Mode      string      "json:\"mode\""
	Pattern   string      "json:\"pattern\""
	Engine    string      "json:\"engine\""
	Matches   []Match     "json:\"matches\""
	Truncated bool        "json:\"truncated\""
}

func (s *Service) Find(path, pattern, mode string, maxResults int) (FindResult, error) {
	if pattern == "" {
		return FindResult{}, errors.New("pattern is empty")
	}
	root, err := s.policy.ResolveExisting(path)
	if err != nil {
		return FindResult{}, err
	}
	if mode == "" {
		mode = "content"
	}
	if mode != "content" && mode != "name" {
		return FindResult{}, errors.New("mode must be content or name")
	}
	if maxResults <= 0 {
		maxResults = DefaultFindLimit
	}
	if maxResults > MaxFindLimit {
		maxResults = MaxFindLimit
	}

	if mode == "content" && s.rgPath != "" {
		result, err := s.findWithRipgrep(root, pattern, maxResults)
		if err == nil {
			return result, nil
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return FindResult{}, fmt.Errorf("ripgrep search timed out: %w", err)
		}
	}
	return findPureGo(root, pattern, mode, maxResults)
}

func findPureGo(root, pattern, mode string, maxResults int) (FindResult, error) {
	result := FindResult{Trust: trust.Untrusted, Root: root, Mode: mode, Pattern: pattern, Engine: "pure-go"}
	err := filepath.WalkDir(root, func(path string, de fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path != root && de.IsDir() && shouldSkipDir(de.Name()) {
			return filepath.SkipDir
		}
		if de.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if len(result.Matches) >= maxResults {
			result.Truncated = true
			return errResultLimit
		}
		if mode == "name" {
			if strings.Contains(de.Name(), pattern) {
				result.Matches = append(result.Matches, Match{Path: path})
			}
			return nil
		}
		if de.IsDir() {
			return nil
		}
		info, err := de.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > MaxSearchFileSize {
			return nil
		}
		return searchFile(path, pattern, maxResults, &result)
	})
	if err != nil && !errors.Is(err, errResultLimit) {
		return FindResult{}, err
	}
	if errors.Is(err, errResultLimit) {
		result.Truncated = true
	}
	return result, nil
}

type rgEvent struct {
	Type string `json:"type"`
	Data struct {
		Path struct {
			Text string `json:"text"`
		} `json:"path"`
		Lines struct {
			Text string `json:"text"`
		} `json:"lines"`
		LineNumber int `json:"line_number"`
	} `json:"data"`
}

func (s *Service) findWithRipgrep(root, pattern string, maxResults int) (FindResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	args := []string{
		"--json", "--fixed-strings", "--hidden", "--no-ignore", "--no-messages",
		"--max-filesize", strconv.Itoa(MaxSearchFileSize),
		"--glob", "!.git/**", "--glob", "!node_modules/**", "--glob", "!vendor/**",
		"--", pattern, root,
	}
	cmd := exec.CommandContext(ctx, s.rgPath, args...)
	cmd.Env = policy.MinimalEnv("/tmp")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return FindResult{}, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return FindResult{}, err
	}

	result := FindResult{Trust: trust.Untrusted, Root: root, Mode: "content", Pattern: pattern, Engine: "ripgrep"}
	dec := json.NewDecoder(stdout)
	limitReached := false
	for {
		var event rgEvent
		err := dec.Decode(&event)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cancel()
			_ = cmd.Wait()
			return FindResult{}, err
		}
		if event.Type != "match" || event.Data.Path.Text == "" {
			continue
		}
		text := strings.TrimSuffix(event.Data.Lines.Text, "\n")
		if len(text) > 300 {
			text = text[:300]
		}
		result.Matches = append(result.Matches, Match{
			Path: event.Data.Path.Text,
			Line: event.Data.LineNumber,
			Text: text,
		})
		if len(result.Matches) >= maxResults {
			result.Truncated = true
			limitReached = true
			cancel()
			break
		}
	}

	waitErr := cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return FindResult{}, context.DeadlineExceeded
	}
	if limitReached {
		return result, nil
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 1 {
			return result, nil
		}
		return FindResult{}, waitErr
	}
	return result, nil
}

func searchFile(path, pattern string, maxResults int, result *FindResult) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), MaxSearchFileSize+1024)
	line := 0
	for sc.Scan() {
		line++
		text := sc.Text()
		if strings.Contains(text, pattern) {
			if len(text) > 300 {
				text = text[:300]
			}
			result.Matches = append(result.Matches, Match{Path: path, Line: line, Text: text})
			if len(result.Matches) >= maxResults {
				return errResultLimit
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return nil
}

func shouldSkipDir(name string) bool {
	switch name {
	case ".git", "node_modules", "vendor":
		return true
	default:
		return false
	}
}

type PatchResult struct {
	Path         string "json:\"path\""
	Replacements int    "json:\"replacements\""
	OldSHA256    string "json:\"old_sha256\""
	NewSHA256    string "json:\"new_sha256\""
	Bytes        int    "json:\"bytes\""
}

func (s *Service) Patch(path, oldText, newText, expectedSHA256 string, expectedReplacements int) (PatchResult, error) {
	if oldText == "" {
		return PatchResult{}, errors.New("old_text must not be empty")
	}
	if expectedSHA256 == "" {
		return PatchResult{}, errors.New("expected_sha256 is required")
	}
	if expectedReplacements <= 0 {
		expectedReplacements = 1
	}
	real, err := s.policy.ResolveExisting(path)
	if err != nil {
		return PatchResult{}, err
	}
	info, err := os.Stat(real)
	if err != nil {
		return PatchResult{}, err
	}
	if !info.Mode().IsRegular() {
		return PatchResult{}, fmt.Errorf("not a regular file: %s", real)
	}
	if info.Size() > MaxPatchFileSize {
		return PatchResult{}, fmt.Errorf("file exceeds patch limit of %d bytes", MaxPatchFileSize)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return PatchResult{}, err
	}
	if !utf8.Valid(data) {
		return PatchResult{}, errors.New("fs_patch only supports UTF-8 text files")
	}
	oldHashBytes := sha256.Sum256(data)
	oldHash := hex.EncodeToString(oldHashBytes[:])
	if !strings.EqualFold(oldHash, expectedSHA256) {
		return PatchResult{}, fmt.Errorf("sha256 mismatch: current=%s", oldHash)
	}
	count := bytes.Count(data, []byte(oldText))
	if count != expectedReplacements {
		return PatchResult{}, fmt.Errorf("replacement count mismatch: found=%d expected=%d", count, expectedReplacements)
	}
	next := bytes.Replace(data, []byte(oldText), []byte(newText), expectedReplacements)
	newHashBytes := sha256.Sum256(next)
	newHash := hex.EncodeToString(newHashBytes[:])

	tmp, err := os.CreateTemp(filepath.Dir(real), ".mcpshka-patch-*")
	if err != nil {
		return PatchResult{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return PatchResult{}, err
	}
	if _, err := tmp.Write(next); err != nil {
		_ = tmp.Close()
		return PatchResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return PatchResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return PatchResult{}, err
	}
	if err := os.Rename(tmpName, real); err != nil {
		return PatchResult{}, err
	}
	if dir, err := os.Open(filepath.Dir(real)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	result := PatchResult{
		Path: real, Replacements: count, OldSHA256: oldHash,
		NewSHA256: newHash, Bytes: len(next),
	}
	if s.audit != nil {
		_ = s.audit.Log(audit.Event{
			Type: "fs_patch", Result: "done",
			Details: map[string]any{
				"path": real, "replacements": count,
				"old_sha256": oldHash, "new_sha256": newHash,
			},
		})
	}
	return result, nil
}
