package vt

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func show(b *Buffer, width int) []string { return b.Render(width, 0, b.Rows(width)) }

func TestOutput(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want []string
	}{
		"lines":            {"a\r\nb\r\n", []string{"a", "b"}},
		"blank line kept":  {"a\r\n\r\nb", []string{"a", "", "b"}},
		"carriage return":  {"10%\r100%", []string{"100%"}},
		"erase line":       {"long text\r\x1b[Kok", []string{"ok"}},
		"redraw above":     {"one\r\ntwo\r\n\x1b[2A\x1b[2KONE\r\n\x1b[2KTWO\r\n", []string{"ONE", "TWO"}},
		"tab":              {"a\tb", []string{"a       b"}},
		"clear keeps log":  {"old\r\n\x1b[2J\x1b[Hnew", []string{"old", "new"}},
		"erase below":      {"a\r\nb\r\nc\x1b[2A\x1b[J", []string{"a"}},
		"osc title":        {"\x1b]0;title\x07x", []string{"x"}},
		"private mode":     {"\x1b[?25lx\x1b[?25h", []string{"x"}},
		"colour":           {"\x1b[31mred\x1b[0m!", []string{"\x1b[0;31mred\x1b[0m!\x1b[m"}},
		"256 then default": {"\x1b[1;38;5;208mx\x1b[22;39my", []string{"\x1b[0;1;38;5;208mx\x1b[0my\x1b[m"}},
		"rgb with colons":  {"\x1b[38:2::1:2:3mx", []string{"\x1b[0;38;2;1;2;3mx\x1b[m\x1b[m"}},
		"rgb then bold":    {"\x1b[48;2;1;2;3;1mx", []string{"\x1b[0;1;48;2;1;2;3mx\x1b[m\x1b[m"}},
		"utf-8":            {"åäö 世界", []string{"åäö 世界"}},
		"combining":        {"e\u0301x", []string{"e\u0301x"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Whole and byte by byte: sequences are split anywhere in practice.
			whole, split := New(), New()
			_, _ = whole.Write([]byte(tc.in))
			for i := range len(tc.in) {
				_, _ = split.Write([]byte{tc.in[i]})
			}
			for _, b := range []*Buffer{whole, split} {
				if got := show(b, 80); !reflect.DeepEqual(got, tc.want) {
					t.Errorf("got %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestWrap(t *testing.T) {
	b := New()
	_, _ = b.Write([]byte("\x1b[32mabcdefgh\x1b[0m\r\nxy\r\n"))
	if got := b.Rows(3); got != 4 {
		t.Fatalf("rows %d", got)
	}
	got := b.Render(3, 1, 2)
	if len(got) != 2 || !strings.Contains(got[0], "def") || !strings.Contains(got[0], "32m") || !strings.Contains(got[1], "gh") {
		t.Errorf("got %q", got)
	}
}

func TestScrollbackAndAnchors(t *testing.T) {
	b := New()
	write := func(from, to int) {
		for i := from; i < to; i++ {
			fmt.Fprintf(b, "line %d\r\n", i)
		}
	}
	write(0, 100)
	a := b.AnchorAt(80, 50)
	write(100, 200)
	if got := b.Render(80, b.RowOf(80, a), 1); got[0] != "line 50" {
		t.Errorf("anchor moved: %q", got)
	}
	write(200, 2*MaxLines)
	if n := b.Rows(80); n < MaxLines || n > MaxLines*12/10 {
		t.Errorf("kept %d rows", n)
	}
	if got := b.RowOf(80, a); got != 0 {
		t.Errorf("a trimmed anchor should give the first row, got %d", got)
	}
	if got := b.Tail(1); got != fmt.Sprintf("line %d", 2*MaxLines-1) {
		t.Errorf("tail %q", got)
	}
}
