package main

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"sort"
	"strings"
	"time"
)

const maxSourceFile = 16 << 20

type sourceIdentity struct {
	Schema     string `json:"schema"`
	Digest     string `json:"source_digest"`
	FileCount  int    `json:"file_count"`
	TotalBytes int64  `json:"total_bytes"`
}

func includedSource(name string) bool {
	switch name {
	case "go.mod", "go.sum", "Makefile":
		return true
	}
	for _, prefix := range []string{"cmd/", "internal/", "packaging/", "skills/", ".github/workflows/", ".gitverse/workflows/"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func hashSourceFile(r io.Reader, size int64) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	if size < 0 || size > maxSourceFile {
		return sum, errors.New("source entry exceeds budget")
	}
	h := sha256.New()
	if _, err := io.CopyN(h, r, size); err != nil {
		return sum, fmt.Errorf("truncated source entry: %w", err)
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

func digestArchive(r io.Reader) (sourceIdentity, error) {
	ar := tar.NewReader(r)
	type entry struct {
		name string
		hash [sha256.Size]byte
	}
	var entries []entry
	var identity sourceIdentity
	hasModule := false
	for {
		header, err := ar.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return sourceIdentity{}, fmt.Errorf("invalid git archive: %w", err)
		}
		name := strings.TrimRight(header.Name, "/")
		if !includedSource(name) {
			continue
		}
		if path.IsAbs(name) || strings.Contains("/"+name+"/", "/../") {
			return sourceIdentity{}, errors.New("unsafe source path")
		}
		if header.Typeflag == tar.TypeDir {
			continue
		}
		if header.Typeflag != tar.TypeReg || header.Size > maxSourceFile {
			return sourceIdentity{}, errors.New("nonregular or oversized source entry")
		}
		identity.TotalBytes += header.Size
		if identity.TotalBytes > 128<<20 || len(entries) >= 20000 {
			return sourceIdentity{}, errors.New("source budget exceeded")
		}
		sum, err := hashSourceFile(ar, header.Size)
		if err != nil {
			return sourceIdentity{}, err
		}
		entries = append(entries, entry{name, sum})
		hasModule = hasModule || name == "go.mod"
	}
	if !hasModule {
		return sourceIdentity{}, errors.New("empty or invalid release source")
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].name != entries[j].name {
			return entries[i].name < entries[j].name
		}
		return string(entries[i].hash[:]) < string(entries[j].hash[:])
	})
	h := sha256.New()
	io.WriteString(h, "mcpshka-release-source/v1\x00")
	for _, file := range entries {
		io.WriteString(h, file.name+"\x00")
		h.Write(file.hash[:])
	}
	identity.Schema = "mcpshka.source-identity/v1"
	identity.FileCount = len(entries)
	identity.Digest = hex.EncodeToString(h.Sum(nil))
	return identity, nil
}

func committedSource(ctx context.Context, repo string) (sourceIdentity, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "archive", "--format=tar", "HEAD")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return sourceIdentity{}, err
	}
	if err = cmd.Start(); err != nil {
		return sourceIdentity{}, err
	}
	identity, err := digestArchive(out)
	if err != nil {
		cancel()
	} else {
		// Git tar may pad the final record after the end marker.
		_, err = io.Copy(io.Discard, out)
	}
	waitErr := cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		return sourceIdentity{}, errors.New("git archive timeout")
	}
	if err != nil {
		return sourceIdentity{}, err
	}
	if waitErr != nil {
		return sourceIdentity{}, fmt.Errorf("git archive failure: %w", waitErr)
	}
	return identity, nil
}

func runSourceDigest(args []string) int {
	f := flag.NewFlagSet("source-digest", flag.ContinueOnError)
	repo := f.String("repo", ".", "repository")
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if f.NArg() != 0 {
		f.Usage()
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	identity, err := committedSource(ctx, *repo)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(identity)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
