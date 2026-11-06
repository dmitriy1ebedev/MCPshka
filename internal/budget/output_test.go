package budget

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOutputNeverRetainsLargeWrite(t *testing.T) {
	for _, limit := range []int{1, 8192, 64 << 10} {
		o := Output{Limit: limit}
		input := bytes.Repeat([]byte("✅"), 1<<20)
		if n, err := o.Write(input); err != nil || n != len(input) {
			t.Fatal(n, err)
		}
		if len(o.head)+len(o.tail) > max(0, limit-1024) || cap(o.tail) > 2*limit {
			t.Fatal("unbounded retained allocation", len(o.tail), cap(o.tail))
		}
		if text := o.String(); len(text) > limit || !utf8.ValidString(text) {
			t.Fatal("wire bound/encoding", len(text))
		}
	}
}
func TestOutputShortAndBinaryWrites(t *testing.T) {
	var o Output
	o.Write([]byte("first\n"))
	o.Write([]byte("last\n"))
	if o.String() != "first\nlast\n" {
		t.Fatal(o.String())
	}
	for range 20000 {
		o.Write([]byte{255, 0xE2, 0x9C, 0x85})
	}
	text := o.String()
	if len(text) > 8192 || !utf8.ValidString(text) || !strings.HasPrefix(text, "first\n") || !strings.Contains(text, "bytes omitted") {
		t.Fatal("stream truncation or encoding", len(text))
	}
}
