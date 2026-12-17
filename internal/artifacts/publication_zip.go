package artifacts

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"syscall"
)

type publicationQuotaWriter struct {
	dst           io.Writer
	left, written int64
}

func (w *publicationQuotaWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		return 0, ErrPublicationQuota
	}
	n, err := w.dst.Write(p)
	w.left -= int64(n)
	w.written += int64(n)
	return n, err
}

func copyPublicationInput(ctx context.Context, dst io.Writer, in PublicationInput) error {
	f, err := in.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	// Copy at most the approved size into the destination, then check EOF
	// without adding overflow bytes even temporarily.
	r := publicationReader{ctx, f}
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(r, in.Size))
	if err != nil {
		return err
	}
	var extra [1]byte
	full, err := io.ReadFull(r, extra[:])
	if n != in.Size || full != 0 || hex.EncodeToString(h.Sum(nil)) != in.SHA256 {
		return ErrPublicationIntegrity
	}
	if err != io.EOF {
		return err
	}
	return nil
}

// Store (rather than compress) the entries: bound CPU and disk overhead even
// for adversarial input. Publication holds the batch lock around this call.
func (s *PublicationStore) stageZIP(ctx context.Context, dest, id string, in PublicationRequest, available int64) (PublishedFile, error) {
	f, err := s.root.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return PublishedFile{}, err
	}
	defer f.Close()
	hash := sha256.New()
	bounded := &publicationQuotaWriter{dst: io.MultiWriter(f, hash), left: available}
	zw := zip.NewWriter(bounded)
	for _, file := range in.Files {
		entry, e := zw.CreateHeader(&zip.FileHeader{Name: file.Name, Method: zip.Store})
		if e != nil {
			return PublishedFile{}, e
		}
		if e = copyPublicationInput(ctx, entry, file); e != nil {
			return PublishedFile{}, e
		}
	}
	if err = zw.Close(); err != nil {
		return PublishedFile{}, err
	}
	if err = f.Chmod(0400); err != nil {
		return PublishedFile{}, err
	}
	if err = f.Sync(); err != nil {
		return PublishedFile{}, err
	}
	return PublishedFile{Name: in.ZIPName, Size: bounded.written, SHA256: hex.EncodeToString(hash.Sum(nil)), MIME: publicationMIME(in.ZIPName), DownloadPath: publicationDownloadPrefix + id + "/0"}, nil
}
