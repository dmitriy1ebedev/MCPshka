package opencore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Target is one public repository the open core goes to (25.11, owner:
// GitHub, GitVerse, MosHub and SourceCraft). Auth: "basic:<user>" or
// "bearer" with TokenFile as an http.extraHeader, or "ssh" with Key and a
// pinned KnownHosts file. Credentials never reach argv (ps) or output.
type Target struct {
	Site       string `json:"site"`
	URL        string `json:"url"`
	Auth       string `json:"auth"`
	TokenFile  string `json:"token_file,omitempty"`
	Key        string `json:"key,omitempty"`
	KnownHosts string `json:"known_hosts,omitempty"`
}

// GitHubTarget is the default target of a config without "targets".
func GitHubTarget(repo string) Target {
	return Target{Site: "github", URL: "https://github.com/" + repo + ".git", Auth: "basic:x-access-token", TokenFile: "/var/lib/mcpshka/github/api_token"}
}

// Publish commits one export tree on top of the target's public main and
// pushes it without force (S5.GO: replaces packaging/forges/opencore_push.py).
// It never sees the private repository. A tree equal to the public main is
// UNCHANGED. The result is the mcpshka.opencore-publish/v1 JSON.
type Publish struct {
	Tree, Commit, Digest, Version string
	Target                        Target
	GitDir                        string // default /var/lib/mcpshka/opencore/publish-<site>.git
}

var ErrEffectUnverified = errors.New("public ref update unverified; inspect the original job receipts")

var siteRE = regexp.MustCompile(`^[a-z]{3,16}$`)

var (
	sha40   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha64   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	authorE = []string{"GIT_AUTHOR_NAME=MCPshka", "GIT_AUTHOR_EMAIL=mcpshka@users.noreply.github.com",
		"GIT_COMMITTER_NAME=MCPshka", "GIT_COMMITTER_EMAIL=mcpshka@users.noreply.github.com"}
)

func (p Publish) Run(ctx context.Context) (json.RawMessage, error) {
	out := map[string]any{"schema": "mcpshka.opencore-publish/v1", "trust": "UNTRUSTED"}
	hold := func(code string) (json.RawMessage, error) {
		out["state"], out["code"] = "HOLD", code
		raw, _ := json.Marshal(out)
		return raw, errors.New("open core push did not complete: " + code)
	}
	t := p.Target
	out["site"], out["repository"] = t.Site, t.URL
	if p.GitDir == "" {
		p.GitDir = "/var/lib/mcpshka/opencore/publish-" + t.Site + ".git"
	}
	if st, err := os.Stat(p.Tree); err != nil || !st.IsDir() || !sha40.MatchString(p.Commit) || !sha64.MatchString(p.Digest) || !siteRE.MatchString(t.Site) || strings.HasPrefix(t.URL, "-") {
		return hold("invalid_input")
	}
	url := t.URL
	header, extraEnv, err := t.gitAuth()
	if err != nil {
		return hold(err.Error())
	}
	scratch, err := os.MkdirTemp("", "opencore-index-")
	if err != nil {
		return hold("tempdir")
	}
	defer os.RemoveAll(scratch)
	git := func(env []string, args ...string) (string, error) {
		// Each git step is bounded; the header goes through GIT_CONFIG_* in the
		// environment, never argv, so ps on the host does not show the token.
		cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		cmd := gitCommand(cctx, p.GitDir, header, append(extraEnv, env...), args)
		var b bytes.Buffer
		cmd.Stdout = &b
		if err := cmd.Run(); err != nil {
			return "", errors.New(args[0] + "_failed")
		}
		return strings.TrimSpace(b.String()), nil
	}
	if _, err := os.Stat(p.GitDir); err != nil {
		if err := exec.CommandContext(ctx, "git", "init", "-q", "--bare", "-b", "main", p.GitDir).Run(); err != nil {
			return hold("init_failed")
		}
	}
	remoteMain := func() (string, error) {
		line, err := git(nil, "ls-remote", url, "refs/heads/main")
		if f := strings.Fields(line); err == nil && len(f) > 0 {
			return f[0], nil
		}
		return "", err
	}
	base, err := remoteMain()
	if err != nil {
		return hold(err.Error())
	}
	if base != "" {
		if _, err := git(nil, "fetch", "-q", "--depth=1", url, "+refs/heads/main:refs/remotes/public/main"); err != nil {
			return hold(err.Error())
		}
		if got, _ := git(nil, "rev-parse", "refs/remotes/public/main"); got != base {
			return hold("fetch_mismatch")
		}
	}
	idx := []string{"GIT_INDEX_FILE=" + filepath.Join(scratch, "index"), "GIT_WORK_TREE=" + p.Tree}
	if _, err := git(idx, "add", "-A", "--force", "."); err != nil {
		return hold(err.Error())
	}
	tree, err := git(idx, "write-tree")
	if err != nil {
		return hold(err.Error())
	}
	out["tree"], out["source_commit"] = tree, p.Commit
	if base != "" {
		if bt, _ := git(nil, "rev-parse", base+"^{tree}"); bt == tree {
			out["state"], out["public_commit"] = "UNCHANGED", base
			raw, _ := json.Marshal(out)
			return raw, nil
		}
	}
	title := "MCPshka open core"
	if p.Version != "" {
		title = "MCPshka " + p.Version + " open core"
	}
	args := []string{"commit-tree", tree, "-m", title + "\n\nSource-Commit: " + p.Commit + "\nTree-Digest: " + p.Digest + "\n"}
	if base != "" {
		args = append(args, "-p", base)
	}
	next, err := git(authorE, args...)
	if err != nil {
		return hold(err.Error())
	}
	// Non-forced: a public main that moved meanwhile rejects the push.
	_, _ = git(nil, "push", "-q", url, next+":refs/heads/main")
	got, err := remoteMain()
	if err == nil && got == base {
		// Retry only the same non-forced ref update, after observing its
		// absence. An already accepted push cannot create another commit.
		_, _ = git(nil, "push", "-q", url, next+":refs/heads/main")
		got, err = remoteMain()
	}
	if err != nil || got != next {
		out["expected_public_commit"] = next
		out["observed_public_commit"] = got
		out["next_safe_action"] = "inspect refs/heads/main on this repository for the pinned public commit before retrying"
		if err == nil && got == base {
			out["state"], out["code"] = "FAILED", "public_ref_unchanged"
			raw, _ := json.Marshal(out)
			return raw, errors.New("public ref unchanged after bounded retry")
		}
		raw, _ := hold("push_unverified")
		return raw, ErrEffectUnverified
	}
	out["state"], out["public_commit"], out["parent"], out["tree_digest"] = "PUBLISHED", next, base, p.Digest
	raw, _ := json.Marshal(out)
	return raw, nil
}

// gitCommand builds one bounded git step; the auth header travels in the
// environment (GIT_CONFIG_*), never in argv.
func gitCommand(ctx context.Context, gitDir, header string, env, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--git-dir", gitDir, "-c", "credential.helper="}, args...)...)
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "GIT_TERMINAL_PROMPT=0", "HOME=/nonexistent", "LANG=C", "GIT_HTTP_LOW_SPEED_LIMIT=1000", "GIT_HTTP_LOW_SPEED_TIME=60"}, env...)
	if header != "" {
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0="+header)
	}
	return cmd
}

func readToken(path string, cleanup ...bool) (string, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", errors.New("token_missing")
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", errors.New("token_invalid")
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 || int(s.Uid) != os.Geteuid() && !(len(cleanup) != 0 && cleanup[0] && os.Geteuid() == 0 && s.Uid == 994) {
		return "", errors.New("token_permissions")
	}
	b, err := io.ReadAll(io.LimitReader(f, 513))
	v := strings.TrimSpace(string(b))
	if err != nil || v == "" || len(v) > 512 || strings.ContainsAny(v, " \t\r\n") {
		return "", errors.New("token_invalid")
	}
	return v, nil
}

func (t Target) gitAuth(cleanup ...bool) (string, []string, error) {
	header, extraEnv := "", []string(nil)
	switch {
	case t.Auth == "bearer" || strings.HasPrefix(t.Auth, "basic:"):
		tok, err := readToken(t.TokenFile, cleanup...)
		if err != nil {
			return "", nil, err
		}
		header = "Authorization: Bearer " + tok
		if user, ok := strings.CutPrefix(t.Auth, "basic:"); ok {
			header = "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+tok))
		}
	case t.Auth == "ssh":
		if _, err := readToken(t.KnownHosts); err != nil && err.Error() == "token_missing" {
			return "", nil, errors.New("known_hosts_missing")
		}
		extraEnv = []string{"GIT_SSH_COMMAND=ssh -F /dev/null -i " + t.Key + " -o IdentitiesOnly=yes -o BatchMode=yes" +
			" -o UserKnownHostsFile=" + t.KnownHosts + " -o StrictHostKeyChecking=yes -o HostKeyAlgorithms=rsa-sha2-512,rsa-sha2-256,ssh-ed25519 -o ConnectTimeout=8"}
	case t.Auth == "none": // local fixtures only
	default:
		return "", nil, errors.New("invalid_auth")
	}
	return header, extraEnv, nil
}
