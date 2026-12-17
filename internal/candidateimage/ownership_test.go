package candidateimage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/statestore"
)

type candidateStoppedProbe struct {
	calls int
	deny  bool
}

func (p *candidateStoppedProbe) verify(context.Context, CandidateOwner) error {
	p.calls++
	if p.deny {
		return failure.ErrHold
	}
	return nil
}

func candidateOwnerFixture(t *testing.T) (*statestore.DB, string, CandidateOwner, *os.File, string) {
	t.Helper()
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	pin := permitrecord.Pin{PermitID: strings.Repeat("a", 32), LeaseID: strings.Repeat("b", 32), ExecutionID: strings.Repeat("c", 32), Generation: 1}
	launch := strings.Repeat("d", 32)
	path := filepath.Join(t.TempDir(), "source")
	body := []byte("bounded candidate image")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	sum := sha256.Sum256(body)
	return db, parent, CandidateOwner{Pin: pin, LaunchID: launch, PermitCommit: strings.Repeat("e", 40)}, f, hex.EncodeToString(sum[:])
}

func TestCandidateOwnershipBirthReplayAndFreshFence(t *testing.T) {
	db, parent, owner, source, digest := candidateOwnerFixture(t)
	probe := &candidateStoppedProbe{}
	id := strings.Repeat("1", 32)
	born, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), probe)
	if err != nil {
		t.Fatal(err)
	}
	if born.State != "READY" || born.SHA256 != digest || born.Artifact.Inode == 0 {
		t.Fatalf("unproved birth: %+v", born)
	}
	copy, err := os.ReadFile(filepath.Join(parent, id+".candidate"))
	if err != nil || string(copy) != "bounded candidate image" {
		t.Fatalf("copy: %q %v", copy, err)
	}
	// Source changes cannot mutate the newly born, private copy.
	if err := os.WriteFile(source.Name(), []byte("changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	again, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), probe)
	if err != nil || again != born || probe.calls != 2 {
		t.Fatalf("replay: %+v %v calls=%d", again, err, probe.calls)
	}
	probe.deny = true
	if _, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), probe); !errors.Is(err, failure.ErrHold) {
		t.Fatal("stale fence accepted", err)
	}
}

func TestCandidateOwnershipNeverAdoptsExistingOrReplacedFile(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing", true: "replacement"}[replace], func(t *testing.T) {
			db, parent, owner, source, digest := candidateOwnerFixture(t)
			id := strings.Repeat("2", 32)
			path := filepath.Join(parent, id+".candidate")
			probe := &candidateStoppedProbe{}
			if replace {
				if _, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), probe); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, path+".preserved"); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, []byte("foreign"), 0400); err != nil {
				t.Fatal(err)
			}
			if _, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), probe); !errors.Is(err, failure.ErrHold) {
				t.Fatal("adopted unexplained file", err)
			}
			body, err := os.ReadFile(path)
			if err != nil || string(body) != "foreign" {
				t.Fatalf("foreign file changed: %q %v", body, err)
			}
		})
	}
}

func TestCandidateOwnershipWrongDigestDoesNotCreate(t *testing.T) {
	db, parent, owner, source, _ := candidateOwnerFixture(t)
	id := strings.Repeat("4", 32)
	if _, err := publishCandidate(db, context.Background(), parent, id, owner, source, strings.Repeat("0", 64), uint32(os.Geteuid()), &candidateStoppedProbe{}); !errors.Is(err, failure.ErrHold) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(parent, id+".candidate")); !os.IsNotExist(err) {
		t.Fatal("bad digest stranded file", err)
	}
}

func TestCandidateOwnershipProvenanceIsSupervisorCopy(t *testing.T) {
	db, parent, owner, source, digest := candidateOwnerFixture(t)
	born, err := publishCandidate(db, context.Background(), parent, strings.Repeat("5", 32), owner, source, digest, uint32(os.Geteuid()), &candidateStoppedProbe{})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(born)
	if !strings.Contains(string(raw), "supervisor-copy-v1") {
		t.Fatal("permit association overstated as build provenance", string(raw))
	}
}

func TestCandidateOwnershipRecoveryFromCreated(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(map[bool]string{false: "synced", true: "partial"}[partial], func(t *testing.T) {
			db, parent, owner, source, digest := candidateOwnerFixture(t)
			id := strings.Repeat("6", 32)
			born, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), &candidateStoppedProbe{})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(born)
			created := born
			created.State = "CREATED"
			next, _ := json.Marshal(created)
			if ok, err := db.Replace(OwnershipKey(id), raw, next); err != nil || !ok {
				t.Fatal(ok, err)
			}
			path := filepath.Join(parent, id+".candidate")
			if partial {
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Truncate(path, 5); err != nil {
					t.Fatal(err)
				}
			} else {
				source.Close()
				source = nil
			} // Fully synced output recovers without its old input FD.
			recovered, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), &candidateStoppedProbe{})
			if err != nil || recovered.State != "READY" || recovered.SHA256 != digest || recovered.Artifact.Inode != born.Artifact.Inode {
				t.Fatalf("recovery: %+v %v", recovered, err)
			}
			body, err := os.ReadFile(path)
			if err != nil || string(body) != "bounded candidate image" {
				t.Fatal(string(body), err)
			}
		})
	}
}

func TestCandidateOwnershipCreateWindowRemainsUnknown(t *testing.T) {
	db, parent, owner, source, digest := candidateOwnerFixture(t)
	id := strings.Repeat("7", 32)
	born, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), &candidateStoppedProbe{})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(born)
	unknown := born
	unknown.State = "CREATE_INTENT"
	unknown.Artifact = ArtifactIdentity{}
	next, _ := json.Marshal(unknown)
	if ok, err := db.Replace(OwnershipKey(id), raw, next); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := publishCandidate(db, context.Background(), parent, id, owner, source, digest, uint32(os.Geteuid()), &candidateStoppedProbe{}); !errors.Is(err, failure.ErrHold) {
		t.Fatal("unproved creation adopted", err)
	}
}

func publishCandidate(db *statestore.DB, ctx context.Context, parent, id string, owner CandidateOwner, source *os.File, digest string, uid uint32, probe *candidateStoppedProbe) (CandidateOwnership, error) {
	store := NewStore(db, probe.verify, func(*os.Root, uint64) error { return nil })
	return store.Publish(ctx, parent, id, owner, source, digest, uid, func(_ context.Context, pin permitrecord.Pin, fn func() error) error {
		if pin != owner.Pin {
			return failure.ErrHold
		}
		return fn()
	})
}
