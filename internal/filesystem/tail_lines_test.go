package filesystem

import "testing"

func TestTailLinesStart(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"a\nb\nc\n", 2, "b\nc\n"},
		{"a\nb\nc", 1, "c"},
		{"a\nb\n", 5, "a\nb\n"},
		{"", 3, ""},
	} {
		if got := c.in[tailLinesStart([]byte(c.in), c.n):]; got != c.want {
			t.Errorf("%q last %d: %q", c.in, c.n, got)
		}
	}
}
