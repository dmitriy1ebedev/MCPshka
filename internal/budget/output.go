package budget

import (
	"fmt"
	"strings"
)

// Output retains bounded head/tail data without closing a noisy child's pipe.
// Set Limit before the first write; zero preserves the executor's 8 KiB budget.
type Output struct {
	Limit      int
	head, tail []byte
	dropped    int64
}

func (o *Output) limit() int {
	if o.Limit <= 0 {
		return 8192
	}
	return o.Limit
}

func (o *Output) Write(p []byte) (int, error) {
	n := len(p)
	dataLimit := max(0, o.limit()-1024)
	headLimit := min(2048, dataLimit)
	tailLimit := dataLimit - headLimit
	if room := headLimit - len(o.head); room > 0 {
		take := min(room, len(p))
		o.head = append(o.head, p[:take]...)
		p = p[take:]
	}
	if len(p) >= tailLimit {
		o.dropped += int64(len(o.tail) + len(p) - tailLimit)
		o.tail = append(o.tail[:0], p[len(p)-tailLimit:]...)
	} else {
		if over := len(o.tail) + len(p) - tailLimit; over > 0 {
			copy(o.tail, o.tail[over:])
			o.tail = o.tail[:len(o.tail)-over]
			o.dropped += int64(over)
		}
		o.tail = append(o.tail, p...)
	}
	return n, nil
}

func (o *Output) String() string {
	text := string(o.head) + string(o.tail)
	if o.dropped > 0 {
		text = fmt.Sprintf("%s\n[mcpshka] … %d bytes omitted …\n%s", o.head, o.dropped, o.tail)
	}
	text = strings.ToValidUTF8(text, "?")
	if len(text) > o.limit() {
		text = strings.ToValidUTF8(text[:o.limit()], "?")
	}
	return text
}
