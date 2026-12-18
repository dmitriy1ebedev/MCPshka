package gitops

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
)

// RetryState hashes HEAD, index identities and the raw bytes of changed paths.
func (s *Service) RetryState(path string, paths []string) (string, error) {
	root, err := s.RepoRoot(path)
	if err != nil {
		return "", err
	}
	args := []string{"--no-optional-locks", "--literal-pathspecs", "-c", "core.fsmonitor=false", "status",
		"--porcelain=v2", "--branch", "-z", "--no-renames", "--untracked-files=all", "--"}
	status, stderr, _, truncated, err := runBounded(root, 5*time.Second, 1<<20, "git", append(args, paths...)...)
	if err != nil {
		return "", commandError("git status", err, stderr)
	}
	if truncated {
		return "", fmt.Errorf("Git status exceeds retry state budget")
	}
	work, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer work.Close()
	hash := sha256.New()
	hash.Write(status)
	remaining := int64(256 << 20)
	for record := range strings.SplitSeq(string(status), "\x00") {
		var name string
		switch {
		case strings.HasPrefix(record, "1 "):
			name = strings.SplitN(record, " ", 9)[8]
		case strings.HasPrefix(record, "u "):
			name = strings.SplitN(record, " ", 11)[10]
		case strings.HasPrefix(record, "? "):
			name = record[2:]
		default:
			continue
		}
		info, err := work.Lstat(name)
		if os.IsNotExist(err) {
			fmt.Fprintln(hash, "deleted")
			continue
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%o %d\n", info.Mode(), info.Size())
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := work.Readlink(name)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(hash, "%q\n", target)
			continue
		}
		if !info.Mode().IsRegular() || info.Size() > remaining {
			return "", fmt.Errorf("changed file %q exceeds retry state scope or size budget", name)
		}
		f, err := work.OpenFile(name, syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return "", err
		}
		n, err := io.Copy(hash, io.LimitReader(f, remaining+1))
		f.Close()
		if err != nil || n != info.Size() {
			return "", fmt.Errorf("could not fingerprint changed file %q", name)
		}
		remaining -= n
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
