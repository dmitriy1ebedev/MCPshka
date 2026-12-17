package artifacts

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOwnerArtifactImportUsesOnlyPinnedPrivateBytes(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	body := []byte("approved bytes")
	id := pubHash(body)
	filename := filepath.Join(root, id)
	if err := os.WriteFile(filename, body, 0600); err != nil {
		t.Fatal(err)
	}
	c := OwnerArtifactProvision{ApprovedImports: map[string]OwnerArtifactImport{
		id: {Name: "approved.txt", Size: int64(len(body)), ExpiresAt: now.Add(5 * time.Minute)},
	}}
	if err := validateOwnerArtifactImports(c.ApprovedImports); err != nil {
		t.Fatal(err)
	}
	out, err := c.resolveApprovedImports(root, []string{id}, now, time.Minute)
	if err != nil || len(out) != 1 || out[0].SHA256 != id {
		t.Fatalf("pinned import: %v", err)
	}
	r, err := out[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(actual) != string(body) {
		t.Fatalf("unexpected bytes: %v", err)
	}
	for _, ids := range [][]string{{id, id}, {"../outside"}, {strings.Repeat("a", 64)}} {
		if _, err := c.resolveApprovedImports(root, ids, now, time.Minute); err == nil {
			t.Fatalf("unapproved selection accepted: %v", ids)
		}
	}
	if _, err := c.resolveApprovedImports(root, []string{id}, now.Add(5*time.Minute), time.Minute); err == nil {
		t.Fatal("expired grant accepted")
	}
	if _, err := c.resolveApprovedImports(root, []string{id}, now, 6*time.Minute); err == nil {
		t.Fatal("download outlives grant")
	}
	if err := os.Chmod(filename, 0644); err != nil {
		t.Fatal(err)
	}
	if f, err := out[0].Open(); err == nil {
		f.Close()
		t.Fatal("non-private file accepted")
	}
	if err := os.Rename(filename, filename+".before"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filename+".before", filename); err != nil {
		t.Fatal(err)
	}
	if f, err := out[0].Open(); err == nil {
		f.Close()
		t.Fatal("symlink accepted")
	}
}

func TestOwnerArtifactImportCannotMixWithProjectOrSkipAuthorization(t *testing.T) {
	calls := 0
	deny := errors.New("owner approval required")
	d := OwnerDelivery{authorize: func(context.Context, PublishSelection, func(PublicationGrant) error) error {
		calls++
		return deny
	}}
	valid := PublishSelection{ImportIDs: []string{strings.Repeat("a", 64)}, AdminSession: "face", Key: "pinned"}
	for _, mutate := range []func(*PublishSelection){
		func(in *PublishSelection) { in.Artifacts = []string{"file.zip"} },
		func(in *PublishSelection) { in.LeaseToken = "wrong" },
		func(in *PublishSelection) { in.Repository = "/root/repos/x" },
		func(in *PublishSelection) { in.Commit = strings.Repeat("a", 40) },
		func(in *PublishSelection) { in.AdminSession = "" },
		func(in *PublishSelection) { in.ImportIDs = []string{"file.zip"} },
	} {
		in := valid
		mutate(&in)
		if _, err := d.Publish(context.Background(), in); err == nil || calls != 0 {
			t.Fatal("invalid import reached authorization")
		}
	}
	if _, err := d.Publish(context.Background(), valid); !errors.Is(err, deny) || calls != 1 {
		t.Fatalf("approval adapter not invoked once: %v", err)
	}
}
