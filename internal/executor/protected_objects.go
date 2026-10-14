package executor

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"strings"
)

const protectedObjectBytes = int64(256 << 20)
const protectedObjectCount = 32768

type protectedObjectLink struct{ oid, kind string }
type contextObjectReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextObjectReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// validateProtectedObjects checks the exact loose-object closure, not merely
// ref text or existence. No Git executable, packs, alternates or hooks run.
// Fresh validation is required before recovery retires an integration claim.
func validateProtectedObjects(ctx context.Context, root *os.Root, commit string) error {
	if root == nil || !commitPattern.MatchString(commit) {
		return ErrHold
	}
	todo := []protectedObjectLink{{commit, "commit"}}
	seen := make(map[string]string)
	remaining := protectedObjectBytes
	for len(todo) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		link := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if prior, ok := seen[link.oid]; ok {
			if prior != link.kind {
				return ErrHold
			}
			continue
		}
		if len(seen) >= protectedObjectCount || !commitPattern.MatchString(link.oid) {
			return ErrHold
		}
		kind, payload, size, err := readProtectedObject(ctx, root, link.oid, remaining)
		if err != nil || kind != link.kind {
			return ErrHold
		}
		remaining -= size
		seen[link.oid] = kind
		links, err := protectedObjectLinks(kind, payload)
		if err != nil || len(todo)+len(links) > protectedObjectCount {
			return ErrHold
		}
		todo = append(todo, links...)
	}
	return nil
}

func readProtectedObject(ctx context.Context, root *os.Root, oid string, budget int64) (string, []byte, int64, error) {
	if !commitPattern.MatchString(oid) || budget < 0 {
		return "", nil, 0, ErrHold
	}
	f, err := root.Open("objects/" + oid[:2] + "/" + oid[2:])
	if err != nil {
		return "", nil, 0, ErrHold
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 65<<20 {
		return "", nil, 0, ErrHold
	}
	compressed := bufio.NewReader(contextObjectReader{ctx, f})
	zr, err := zlib.NewReader(compressed)
	if err != nil {
		return "", nil, 0, ErrHold
	}
	defer zr.Close()
	r := bufio.NewReader(zr)
	header := make([]byte, 0, 64)
	for len(header) < 64 {
		b, err := r.ReadByte()
		if err != nil {
			return "", nil, 0, ErrHold
		}
		header = append(header, b)
		if b == 0 {
			break
		}
	}
	if len(header) == 0 || header[len(header)-1] != 0 {
		return "", nil, 0, ErrHold
	}
	parts := strings.Split(string(header[:len(header)-1]), " ")
	if len(parts) != 2 {
		return "", nil, 0, ErrHold
	}
	kind := parts[0]
	n, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || n < 0 || strconv.FormatInt(n, 10) != parts[1] || n > 64<<20 || n > budget {
		return "", nil, 0, ErrHold
	}
	if kind != "blob" && kind != "tree" && kind != "commit" {
		return "", nil, 0, ErrHold
	}
	if (kind == "tree" && n > 8<<20) || (kind == "commit" && n > 1<<20) {
		return "", nil, 0, ErrHold
	}
	h := sha1.New()
	h.Write(header)
	var payload bytes.Buffer
	dst := io.Writer(h)
	if kind != "blob" {
		dst = io.MultiWriter(h, &payload)
	}
	got, err := io.CopyBuffer(dst, io.LimitReader(contextObjectReader{ctx, r}, n+1), make([]byte, 32768))
	if err != nil || got != n {
		return "", nil, 0, ErrHold
	}
	if hex.EncodeToString(h.Sum(nil)) != oid {
		return "", nil, 0, ErrHold
	}
	if _, err := compressed.ReadByte(); err != io.EOF {
		return "", nil, 0, ErrHold
	}
	return kind, payload.Bytes(), n, nil
}

func protectedObjectLinks(kind string, payload []byte) ([]protectedObjectLink, error) {
	if kind == "blob" {
		return nil, nil
	}
	var links []protectedObjectLink
	if kind == "commit" {
		end := bytes.Index(payload, []byte("\n\n"))
		if end < 0 {
			return nil, ErrHold
		}
		lines := strings.Split(string(payload[:end]), "\n")
		if len(lines) < 1 || !strings.HasPrefix(lines[0], "tree ") || !commitPattern.MatchString(strings.TrimPrefix(lines[0], "tree ")) {
			return nil, ErrHold
		}
		links = append(links, protectedObjectLink{lines[0][5:], "tree"})
		for _, line := range lines[1:] {
			if strings.HasPrefix(line, "tree ") {
				return nil, ErrHold
			}
			if strings.HasPrefix(line, "parent ") {
				oid := strings.TrimPrefix(line, "parent ")
				if !commitPattern.MatchString(oid) {
					return nil, ErrHold
				}
				links = append(links, protectedObjectLink{oid, "commit"})
			}
		}
		return links, nil
	}
	if kind != "tree" {
		return nil, ErrHold
	}
	names := make(map[string]bool)
	for len(payload) > 0 {
		zero := bytes.IndexByte(payload, 0)
		if zero < 0 || zero > 4096 || len(payload) < zero+21 {
			return nil, ErrHold
		}
		entry := payload[:zero]
		space := bytes.IndexByte(entry, ' ')
		if space < 1 {
			return nil, ErrHold
		}
		mode, name := string(entry[:space]), string(entry[space+1:])
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") || names[name] {
			return nil, ErrHold
		}
		names[name] = true
		oid := hex.EncodeToString(payload[zero+1 : zero+21])
		switch mode {
		case "40000":
			links = append(links, protectedObjectLink{oid, "tree"})
		case "100644", "100755", "120000":
			links = append(links, protectedObjectLink{oid, "blob"})
		case "160000": // A gitlink references a separate repository, not this closure.
		default:
			return nil, ErrHold
		}
		payload = payload[zero+21:]
		if len(links) > protectedObjectCount {
			return nil, ErrHold
		}
	}
	return links, nil
}
