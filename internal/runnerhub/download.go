package runnerhub

import (
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"time"
)

// The release build embeds compressed static runners for both Linux targets.
// A plain development build can still serve the authenticated runner protocol.
//
//go:embed assets
var embeddedDownloads embed.FS

// Download serves the executable without requiring a runner key.
func Download(w http.ResponseWriter, r *http.Request, platform string) {
	serveDownload(w, r, platform, embeddedDownloads)
}

func serveDownload(w http.ResponseWriter, r *http.Request, platform string, downloads fs.FS) {
	if platform != "linux-amd64" && platform != "linux-arm64" {
		http.NotFound(w, r)
		return
	}
	f, err := downloads.Open("assets/" + platform + ".gz")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	asset, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, "runner download unavailable", http.StatusInternalServerError)
		return
	}
	size, etag, err := runnerAssetInfo(asset)
	if err != nil {
		http.Error(w, "runner download unavailable", http.StatusInternalServerError)
		return
	}
	raw, err := gzip.NewReader(asset)
	if err != nil {
		http.Error(w, "runner download unavailable", http.StatusInternalServerError)
		return
	}
	defer raw.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="mcpshka-runner"`)
	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, "mcpshka-runner", time.Time{}, &runnerDownload{asset: asset, stream: raw, size: size})
}

// Release embeds a single gzip member. Its footer stores the executable size;
// the compressed bytes provide a validator across release updates.
func runnerAssetInfo(asset io.ReadSeeker) (int64, string, error) {
	if _, err := asset.Seek(-4, io.SeekEnd); err != nil {
		return 0, "", err
	}
	var footer [4]byte
	if _, err := io.ReadFull(asset, footer[:]); err != nil {
		return 0, "", err
	}
	if _, err := asset.Seek(0, io.SeekStart); err != nil {
		return 0, "", err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, asset); err != nil {
		return 0, "", err
	}
	_, err := asset.Seek(0, io.SeekStart)
	return int64(binary.LittleEndian.Uint32(footer[:])), fmt.Sprintf(`"%x"`, hash.Sum(nil)), err
}

// ServeContent handles Range/If-Range without keeping the decompressed asset
// in memory. Only reads advance the gzip stream.
type runnerDownload struct {
	asset                io.ReadSeeker
	stream               *gzip.Reader
	size, offset, cursor int64
}

func (d *runnerDownload) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += d.offset
	case io.SeekEnd:
		offset += d.size
	case io.SeekStart:
	default:
		return 0, fmt.Errorf("invalid runner download seek mode")
	}
	if offset < 0 {
		return 0, fmt.Errorf("negative runner download offset")
	}
	d.offset = offset
	return offset, nil
}

func (d *runnerDownload) Read(p []byte) (int, error) {
	if d.offset < d.cursor {
		if _, err := d.asset.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
		if err := d.stream.Reset(d.asset); err != nil {
			return 0, err
		}
		d.cursor = 0
	}
	if d.offset > d.cursor {
		n, err := io.CopyN(io.Discard, d.stream, d.offset-d.cursor)
		d.cursor += n
		if err != nil {
			return 0, err
		}
	}
	n, err := d.stream.Read(p)
	d.offset += int64(n)
	d.cursor += int64(n)
	return n, err
}
