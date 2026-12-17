package candidateimage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/repopath"
)

const SourceRoot = "/root/repos/mcpshka/bin"

type CandidateCopyApproval struct {
	Version                       int
	ID, CandidateID, Name, SHA256 string
	Owner                         CandidateOwner
	Source                        ArtifactIdentity
	Parent                        repopath.DirectoryIdentity
	ParentMount                   uint64
}

func ApprovalKey(id string) string {
	return "executor/candidate-copy-approvals/v1/" + id + ".json"
}

func candidateSourceName(name string) bool {
	return len(name) > len("mcpshka-.candidate") && len(name) <= 128 && filepath.Base(name) == name && strings.HasPrefix(name, "mcpshka-") && strings.HasSuffix(name, ".candidate") && !strings.ContainsAny(name, "\x00\r\n\t ")
}

// ApproveCopy requires the permit lock.
func (s Store) ApproveCopy(ctx context.Context, parent, id, candidate, name, hash string, owner CandidateOwner) (CandidateCopyApproval, error) {
	if s.db == nil || !permitrecord.ValidID(id) || !permitrecord.ValidID(candidate) || !candidateSourceName(name) || !digestPattern.MatchString(hash) {
		return CandidateCopyApproval{}, failure.ErrHold
	}
	if err := s.checkOwner(ctx, owner); err != nil {
		return CandidateCopyApproval{}, err
	}
	root, err := os.OpenFile(parent, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return CandidateCopyApproval{}, failure.ErrHold
	}
	defer root.Close()
	info, err := root.Stat()
	if err != nil {
		return CandidateCopyApproval{}, failure.ErrHold
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return CandidateCopyApproval{}, failure.ErrHold
	}
	parentID := repopath.DirectoryIdentity{CommonDir: parent, Device: uint64(st.Dev), Inode: st.Ino}
	mount, err := Mount(root)
	if err != nil {
		return CandidateCopyApproval{}, err
	}
	directory, err := os.OpenRoot(parent)
	if err != nil {
		return CandidateCopyApproval{}, failure.ErrHold
	}
	defer directory.Close()
	f, err := directory.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return CandidateCopyApproval{}, failure.ErrHold
	}
	defer f.Close()
	source, err := candidateSource(ctx, f, hash, -1)
	if err != nil || source.Mount != mount {
		return CandidateCopyApproval{}, failure.ErrHold
	}
	current, err := directory.Stat(".")
	if err != nil || !os.SameFile(info, current) {
		return CandidateCopyApproval{}, failure.ErrHold
	}
	p := CandidateCopyApproval{Version: 1, ID: id, CandidateID: candidate, Name: name, SHA256: hash, Owner: owner, Source: source, Parent: parentID, ParentMount: mount}
	raw, _ := json.Marshal(p)
	fresh, err := s.db.PutIfAbsent(ApprovalKey(id), raw)
	if err != nil {
		return CandidateCopyApproval{}, err
	}
	if !fresh {
		prior, err := s.db.GetContext(ctx, ApprovalKey(id))
		var saved CandidateCopyApproval
		if err != nil || DecodeRecord(prior, &saved) != nil || saved != p {
			return CandidateCopyApproval{}, failure.ErrHold
		}
	}
	return p, nil
}

// ReadApproval loads the sealed approval for a candidate and source directory.
func (s Store) ReadApproval(ctx context.Context, id, parent string) (CandidateCopyApproval, error) {
	var p CandidateCopyApproval
	if s.db == nil || !permitrecord.ValidID(id) {
		return p, failure.ErrHold
	}
	raw, err := s.db.GetContext(ctx, ApprovalKey(id))
	if err != nil || DecodeRecord(raw, &p) != nil || p.Version != 1 || p.ID != id || !permitrecord.ValidID(p.CandidateID) || p.Parent.CommonDir != parent {
		return p, failure.ErrHold
	}
	return p, nil
}

// RequireReady confirms the approved image was already published. The caller
// still has to revalidate the file under the publication locks.
func (s Store) RequireReady(ctx context.Context, approval CandidateCopyApproval) error {
	if s.db == nil {
		return failure.ErrHold
	}
	prior, err := s.db.GetContext(ctx, OwnershipKey(approval.CandidateID))
	if err != nil {
		if os.IsNotExist(err) {
			return failure.ErrHold
		}
		return err
	}
	var born CandidateOwnership
	if DecodeRecord(prior, &born) != nil || born.Owner != approval.Owner || born.SHA256 != approval.SHA256 || born.State != "READY" {
		return failure.ErrHold
	}
	return nil
}

func (s Store) OpenApproved(ctx context.Context, id, parent string) (CandidateCopyApproval, *os.File, error) {
	p, err := s.ReadApproval(ctx, id, parent)
	if err != nil || !permitrecord.ValidPin(p.Owner.Pin) || !permitrecord.ValidID(p.Owner.LaunchID) || !commitPattern.MatchString(p.Owner.PermitCommit) || !candidateSourceName(p.Name) || !digestPattern.MatchString(p.SHA256) {
		return p, nil, failure.ErrHold
	}
	directory, err := os.OpenRoot(parent)
	if err != nil {
		return p, nil, failure.ErrHold
	}
	defer directory.Close()
	dir, err := directory.Open(".")
	if err != nil {
		return p, nil, failure.ErrHold
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return p, nil, failure.ErrHold
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	mount, mountErr := Mount(dir)
	if !ok || uint64(st.Dev) != p.Parent.Device || st.Ino != p.Parent.Inode || mountErr != nil || mount != p.ParentMount {
		return p, nil, failure.ErrHold
	}
	f, err := directory.OpenFile(p.Name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return p, nil, failure.ErrHold
	}
	meta, err := candidateSource(ctx, f, p.SHA256, p.Source.Size)
	if err != nil || meta != p.Source {
		f.Close()
		return p, nil, failure.ErrHold
	}
	return p, f, nil
}
