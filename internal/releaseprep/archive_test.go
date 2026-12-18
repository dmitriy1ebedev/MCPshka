package releaseprep

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"path/filepath"
	"strings"
)

// unpack reads the paired test archive; production staging receives images
// from the root broker (release_local), never from an archive.
func unpack(raw []byte, r request) ([]byte, []byte, identity, error) {
	var id identity
	if len(raw) < 22 || len(raw) > maxArchive || sum(raw) != r.Receipt.ArchiveSHA {
		return nil, nil, id, invalid("artifact ZIP size or SHA-256 mismatch")
	}
	start := max(0, len(raw)-65557)
	end := bytes.LastIndex(raw[start:], []byte("PK\x05\x06"))
	if end < 0 {
		return nil, nil, id, invalid("artifact ZIP end record missing")
	}
	end += start
	if end+22 > len(raw) {
		return nil, nil, id, invalid("artifact ZIP end record truncated")
	}
	tail := raw[end:]
	count := int(binary.LittleEndian.Uint16(tail[10:12]))
	size := uint64(binary.LittleEndian.Uint32(tail[12:16]))
	offset := uint64(binary.LittleEndian.Uint32(tail[16:20]))
	comment := int(binary.LittleEndian.Uint16(tail[20:22]))
	if binary.LittleEndian.Uint16(tail[4:6]) != 0 || binary.LittleEndian.Uint16(tail[6:8]) != 0 || int(binary.LittleEndian.Uint16(tail[8:10])) != count || count != 8 && count != 11 || size > 16384 || offset+size != uint64(end) || end+22+comment != len(raw) {
		return nil, nil, id, invalid("invalid artifact ZIP directory layout or entry count")
	}
	archive, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil || len(archive.File) != count {
		return nil, nil, id, invalid("cannot open artifact ZIP or entry count mismatch")
	}
	names := map[string]bool{}
	for _, n := range []string{"checks.log", "mcpshka-linux-arm64", "release-arm64-buildinfo.txt", "release-arm64-sha256.txt", "source-identity.json", "source-sha.txt", "source-tree.txt", "toolchain.txt"} {
		names[n] = true
	}
	if count == 11 {
		for _, n := range []string{"mcpshka-broker-linux-arm64", "broker-arm64-sha256.txt", "broker-arm64-buildinfo.txt"} {
			names[n] = true
		}
	}
	values := map[string][]byte{}
	for _, f := range archive.File {
		limit := uint64(65536)
		if f.Name == "mcpshka-linux-arm64" || f.Name == "mcpshka-broker-linux-arm64" {
			limit = maxArchive
		}
		if !names[f.Name] || values[f.Name] != nil || !f.Mode().IsRegular() || f.Flags&1 != 0 || f.Method != zip.Store && f.Method != zip.Deflate || f.UncompressedSize64 == 0 || f.UncompressedSize64 > limit {
			return nil, nil, id, invalid("invalid ZIP entry name, type, compression, or size")
		}
		stream, e := f.Open()
		if e != nil {
			return nil, nil, id, invalid("cannot open ZIP entry")
		}
		data, e := io.ReadAll(io.LimitReader(stream, int64(limit)+1))
		stream.Close()
		if e != nil || uint64(len(data)) != f.UncompressedSize64 {
			return nil, nil, id, invalid("cannot read ZIP entry or uncompressed size mismatch")
		}
		values[f.Name] = data
	}
	if strict(values["source-identity.json"], &id) != nil || id.Schema != "mcpshka.source-identity/v1" || id.SourceDigest != r.SourceDigest || id.FileCount <= 0 || id.FileCount > 100000000 || id.TotalBytes <= 0 || id.TotalBytes > 100000000 || strings.TrimSpace(string(values["source-sha.txt"])) != r.Receipt.SourceSHA || strings.TrimSpace(string(values["source-tree.txt"])) != r.Receipt.Tree {
		return nil, nil, id, invalid("source identity metadata or receipt binding mismatch")
	}
	image := values["mcpshka-linux-arm64"]
	broker := values["mcpshka-broker-linux-arm64"]
	check := func(data []byte, name, checksum, build string) bool {
		parts := strings.Fields(string(values[checksum]))
		info := string(values[build])
		return len(parts) == 2 && parts[0] == sum(data) && filepath.Base(parts[1]) == name && len(data) >= 64 && bytes.Equal(data[:6], []byte("\x7fELF\x02\x01")) && binary.LittleEndian.Uint16(data[18:20]) == 183 && strings.Contains(info, "GOARCH=arm64") && strings.Contains(info, "CGO_ENABLED=1")
	}
	if !check(image, "mcpshka-linux-arm64", "release-arm64-sha256.txt", "release-arm64-buildinfo.txt") || r.Receipt.BinarySHA != "" && r.Receipt.BinarySHA != sum(image) {
		return nil, nil, id, invalid("controller binary format, build info, or digest mismatch")
	}
	if (r.Receipt.Schema == "mcpshka.operator-verified-ci/v2") != (broker != nil) || broker != nil && (!check(broker, "mcpshka-broker-linux-arm64", "broker-arm64-sha256.txt", "broker-arm64-buildinfo.txt") || r.Receipt.BrokerSHA != "" && r.Receipt.BrokerSHA != sum(broker)) {
		return nil, nil, id, invalid("broker presence, binary format, build info, or digest mismatch")
	}
	return image, broker, id, nil
}
