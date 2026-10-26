package executor

import "fmt"

// suiteOutput keeps the head and the tail of a suite's output and never
// fails a write. Returning an error from the child's stdout made os/exec
// close the pipe and the suite died of SIGPIPE (exit 141) once its output
// passed 8 KiB (BUG-20261026-134). The kept text stays under the 8 KiB
// result limit with room for the timeout notice.
type suiteOutput struct {
	head, tail []byte
	dropped    int64
}

const (
	suiteHeadBytes = 2048
	suiteTailBytes = 5120
)

func (s *suiteOutput) Write(p []byte) (int, error) {
	n := len(p)
	if room := suiteHeadBytes - len(s.head); room > 0 {
		take := min(room, len(p))
		s.head = append(s.head, p[:take]...)
		p = p[take:]
	}
	s.tail = append(s.tail, p...)
	if over := len(s.tail) - suiteTailBytes; over > 0 {
		s.dropped += int64(over)
		s.tail = append(s.tail[:0], s.tail[over:]...)
	}
	return n, nil
}

func (s *suiteOutput) String() string {
	if s.dropped == 0 {
		return string(s.head) + string(s.tail)
	}
	return fmt.Sprintf("%s\n[mcpshka] … %d bytes omitted …\n%s", s.head, s.dropped, s.tail)
}
