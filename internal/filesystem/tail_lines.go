package filesystem

import (
	"bytes"
	"io"
	"os"
)

// tailWindow bounds the backward scan for the last lines of a file.
const tailWindow = 4 << 20

// TailLineOffset is Desktop Commander's negative offset (R5): the byte offset
// where the last n lines of the file begin; the whole file when it has fewer.
// A final newline does not count as an empty last line.
func (s *Service) TailLineOffset(path string, n int) (int64, error) {
	real, err := s.policy.ResolveExisting(path)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(real)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	start := max(st.Size()-tailWindow, 0)
	buf := make([]byte, st.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return 0, err
	}
	return start + int64(tailLinesStart(buf, n)), nil
}

func tailLinesStart(buf []byte, n int) int {
	end := len(buf)
	if end > 0 && buf[end-1] == '\n' {
		end--
	}
	for ; n > 0; n-- {
		i := bytes.LastIndexByte(buf[:end], '\n')
		if i < 0 {
			return 0
		}
		end = i
	}
	return end + 1
}
