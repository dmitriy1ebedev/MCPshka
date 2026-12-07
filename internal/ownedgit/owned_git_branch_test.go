package ownedgit

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/repopath"
	"mcpshka/internal/statestore"
)

func ownedGitBranchFixture(t *testing.T) (Store, repopath.DirectoryIdentity, candidateimage.CandidateOwner, *stoppedProbe) {
	t.Helper()
	repoDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil || os.Chmod(repoDir, 0700) != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repoDir, "refs/heads"), 0700); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Geteuid())
	repo, err := repopath.ProtectedDirectoryIdentity(repoDir, uid)
	if err != nil {
		t.Fatal(err)
	}
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	blob := writeTestObject(t, repoDir, "blob", "verified source\n")
	oid, _ := hex.DecodeString(blob)
	tree := writeTestObject(t, repoDir, "tree", "100644 source.go\x00"+string(oid))
	commit := writeTestObject(t, repoDir, "commit", "tree "+tree+"\nauthor test <t@example.test> 1 +0000\ncommitter test <t@example.test> 1 +0000\n\ncandidate\n")
	pin := permitrecord.Pin{PermitID: strings.Repeat("a", 32), LeaseID: strings.Repeat("b", 32), ExecutionID: strings.Repeat("c", 32), Generation: 1}
	owner := candidateimage.CandidateOwner{Pin: pin, LaunchID: strings.Repeat("d", 32), PermitCommit: commit}
	probe := &stoppedProbe{}
	store := Store{
		DB:  db,
		UID: uid,
		VerifyRepository: func(_ context.Context, want repopath.DirectoryIdentity) error {
			if got, err := repopath.ProtectedDirectoryIdentity(want.CommonDir, uid); err != nil || got != want {
				return failure.ErrHold
			}
			return nil
		},
		VerifyOwner: func(_ context.Context, want candidateimage.CandidateOwner) error {
			if probe.deny || want != owner {
				return failure.ErrHold
			}
			return nil
		},
		VerifyIntegrated: func(_ context.Context, root *os.Root, ref, commit string) error {
			if raw, err := root.ReadFile(ref); err != nil || string(raw) != commit+"\n" {
				return failure.ErrHold
			}
			return nil
		},
		SyncRef: func(root *os.Root, ref string) error {
			dir, err := root.Open(filepath.Dir(ref))
			if err != nil {
				return err
			}
			defer dir.Close()
			return dir.Sync()
		},
	}
	return store, repo, owner, probe
}

type stoppedProbe struct{ deny bool }

func writeTestObject(t *testing.T, repo, kind, payload string) string {
	t.Helper()
	raw := fmt.Appendf(nil, "%s %d\x00%s", kind, len(payload), payload)
	oid := fmt.Sprintf("%x", sha1.Sum(raw))
	var compressed bytes.Buffer
	w := zlib.NewWriter(&compressed)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, "objects", oid[:2])
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, oid[2:]), compressed.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return oid
}

func TestOwnedGitBranchBirthReplayAndFreshFence(t *testing.T) {
	c, repo, owner, probe := ownedGitBranchFixture(t)
	id := strings.Repeat("1", 32)
	ctx := context.Background()
	born, err := c.PrepareBranch(ctx, id, repo, "development/r1", owner, nil)
	if err != nil || born.State != "READY" || born.Inode == 0 {
		t.Fatalf("birth: %+v %v", born, err)
	}
	again, err := c.PrepareBranch(ctx, id, repo, "development/r1", owner, nil)
	if err != nil || again != born {
		t.Fatalf("replay: %+v %v", again, err)
	}
	probe.deny = true
	if _, err := c.PrepareBranch(ctx, id, repo, "development/r1", owner, nil); !errors.Is(err, failure.ErrHold) {
		t.Fatal("borrowed old fence", err)
	}
}

func TestOwnedGitBranchCrashAfterPublishRecoversSameInode(t *testing.T) {
	c, repo, owner, _ := ownedGitBranchFixture(t)
	id := strings.Repeat("2", 32)
	crash := errors.New("crash after publication")
	ctx := context.Background()
	born, err := c.PrepareBranch(ctx, id, repo, "task-r1", owner, func() error { return crash })
	if !errors.Is(err, crash) || born.State != "CREATED" {
		t.Fatal(born, err)
	}
	again, err := c.PrepareBranch(ctx, id, repo, "task-r1", owner, func() error { return nil })
	if err != nil || again.State != "READY" || again.Inode != born.Inode {
		t.Fatal("recovery recreated branch", again, err)
	}
}

func TestOwnedGitBranchNeverAdoptsUnknownOrReplacedRef(t *testing.T) {
	for _, kind := range []string{"existing", "replacement", "symlink", "interrupted-create"} {
		t.Run(kind, func(t *testing.T) {
			c, repo, owner, _ := ownedGitBranchFixture(t)
			id := strings.Repeat("3", 32)
			path := filepath.Join(repo.CommonDir, "refs/heads/task-r1")
			ctx := context.Background()
			if kind == "existing" {
				if err := os.WriteFile(path, []byte(owner.PermitCommit+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if kind == "interrupted-create" {
				if err := os.WriteFile(filepath.Join(repo.CommonDir, "refs/heads/.birth-"+id), []byte(owner.PermitCommit+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := c.PrepareBranch(ctx, id, repo, "task-r1", owner, nil); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, path+".preserved"); err != nil {
					t.Fatal(err)
				}
				if kind == "symlink" {
					if err := os.Symlink(path+".preserved", path); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(path, []byte(owner.PermitCommit+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := c.PrepareBranch(ctx, id, repo, "task-r1", owner, nil); !errors.Is(err, failure.ErrHold) {
				t.Fatal("adopted unknown inode", err)
			}
			if _, err := os.Lstat(path); kind != "interrupted-create" && err != nil {
				t.Fatal("removed unknown ref", err)
			}
			if kind == "interrupted-create" {
				if _, err := c.PrepareBranch(ctx, strings.Repeat("9", 32), repo, "task-r1", owner, nil); !errors.Is(err, failure.ErrHold) {
					t.Fatal("borrowed name from interrupted birth", err)
				}
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatal("published second resource", err)
				}
			}
		})
	}
}

func TestOwnedGitBranchRejectsProtectedNamesAndUnfencedOwner(t *testing.T) {
	c, repo, owner, _ := ownedGitBranchFixture(t)
	for _, branch := range []string{"main", "master", "HEAD", "../main", "task.lock", "development/.hidden"} {
		if _, err := c.PrepareBranch(context.Background(), strings.Repeat("4", 32), repo, branch, owner, nil); !errors.Is(err, failure.ErrHold) {
			t.Fatal(branch, err)
		}
	}
	owner.Pin.Generation++
	if _, err := c.PrepareBranch(context.Background(), strings.Repeat("4", 32), repo, "task-r1", owner, nil); !errors.Is(err, failure.ErrHold) {
		t.Fatal("wrong owner admitted", err)
	}
}
