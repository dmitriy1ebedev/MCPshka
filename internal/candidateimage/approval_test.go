package candidateimage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/failure"
)

func TestCandidateCopyApprovalPinsSourceAndRejectsChanges(t *testing.T) {
	db, artifactParent, owner, source, hash := candidateOwnerFixture(t)
	parent := t.TempDir()
	name := "mcpshka-0.1.99-r1.candidate"
	body, err := os.ReadFile(source.Name())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, name)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	id, candidate := strings.Repeat("8", 32), strings.Repeat("7", 32)
	probe := &candidateStoppedProbe{}
	p, err := NewStore(db, probe.verify, nil).ApproveCopy(context.Background(), parent, id, candidate, name, hash, owner)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil, nil)
	if err := store.RequireReady(context.Background(), p); !errors.Is(err, failure.ErrHold) {
		t.Fatal("unpublished candidate accepted", err)
	}
	if _, err := publishCandidate(db, context.Background(), artifactParent, candidate, owner, source, hash, uint32(os.Geteuid()), probe); err != nil {
		t.Fatal(err)
	}
	if err := store.RequireReady(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		got, f, err := NewStore(db, nil, nil).OpenApproved(context.Background(), id, parent)
		if err != nil {
			t.Fatal(err)
		}
		if got != p {
			t.Fatal("approval changed")
		}
		f.Close()
	}
	if _, err := NewStore(db, probe.verify, nil).ApproveCopy(context.Background(), parent, id, candidate, name, hash, owner); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, f, err := NewStore(db, nil, nil).OpenApproved(context.Background(), id, parent); !errors.Is(err, failure.ErrHold) {
		if f != nil {
			f.Close()
		}
		t.Fatal("changed source accepted", err)
	}
}

func TestCandidateCopyApprovalRejectsCallerPathsAndUnknownOwner(t *testing.T) {
	db, _, owner, source, hash := candidateOwnerFixture(t)
	parent := t.TempDir()
	body, _ := os.ReadFile(source.Name())
	name := "mcpshka-0.1.99.candidate"
	if err := os.WriteFile(filepath.Join(parent, name), body, 0600); err != nil {
		t.Fatal(err)
	}
	id, candidate := strings.Repeat("8", 32), strings.Repeat("7", 32)
	for _, bad := range []string{"../" + name, "/root/secret.candidate", "mcpshka-a\n.candidate", "mcpshka- .candidate", "other.candidate"} {
		if _, err := NewStore(db, (&candidateStoppedProbe{}).verify, nil).ApproveCopy(context.Background(), parent, id, candidate, bad, hash, owner); !errors.Is(err, failure.ErrHold) {
			t.Fatalf("path accepted: %q %v", bad, err)
		}
	}
	if _, err := NewStore(db, (&candidateStoppedProbe{deny: true}).verify, nil).ApproveCopy(context.Background(), parent, id, candidate, name, hash, owner); !errors.Is(err, failure.ErrHold) {
		t.Fatal("unknown owner accepted", err)
	}
	if _, f, err := NewStore(db, nil, nil).OpenApproved(context.Background(), id, parent); !errors.Is(err, failure.ErrHold) {
		if f != nil {
			f.Close()
		}
		t.Fatal("unapproved source accepted", err)
	}
}
