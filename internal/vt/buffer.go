// Package vt keeps the output of a program the way a terminal with endless
// scrollback would show it.
//
// Tools such as docker compose and npm redraw progress in place when they
// write to a terminal. The last lines are therefore kept as a small screen the
// cursor can move around in. Lines that scroll off it become plain strings.
package vt

import (
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
)

const (
	defaultHeight = 24
	// MaxLines is how many lines of scrollback are kept.
	MaxLines = 10_000
)

// Buffer collects program output. It is safe for concurrent use.
type Buffer struct {
	mu      sync.Mutex
	parser  *ansi.Parser
	history []line
	dropped int // lines trimmed from the front of history

	height   int
	screen   [][]cell
	row, col int
	style    style
	saved    [2]int
}

type line struct {
	text  string // with escape sequences
	width int
}

type cell struct {
	text  string // empty for the second half of a wide character
	style style
}

// Anchor is a position in the output that stays put while more arrives.
type Anchor struct{ Line, Row int }

// New returns an empty buffer.
func New() *Buffer {
	b := &Buffer{parser: ansi.NewParser(), height: defaultHeight, screen: make([][]cell, 1)}
	b.parser.SetHandler(ansi.Handler{
		Print:     b.print,
		Execute:   b.control,
		HandleCsi: b.csi,
		HandleEsc: b.escape,
	})
	return b
}

// Write adds program output. It never fails.
func (b *Buffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range data {
		b.parser.Advance(c)
	}
	return len(data), nil
}

// SetHeight sets how many of the last lines the program can still redraw.
func (b *Buffer) SetHeight(h int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.height = max(h, 1)
	b.scroll()
}

// Rows returns the number of rows the output takes when wrapped to width.
func (b *Buffer) Rows(width int) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rows(width)
}

// Render returns up to n wrapped rows starting at row from. Each row carries
// its own styling and resets it at the end.
func (b *Buffer) Render(width, from, n int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	row := 0
	for i := range b.count() {
		if len(out) >= n {
			break
		}
		h := wrapped(b.width(i), width)
		if row+h <= from {
			row += h
			continue
		}
		text := b.line(i).text
		for part := range h {
			if row >= from && len(out) < n {
				s := text
				if h > 1 {
					s = ansi.Cut(text, part*width, (part+1)*width)
				}
				if strings.Contains(s, "\x1b") {
					s += "\x1b[m"
				}
				out = append(out, s)
			}
			row++
		}
	}
	return out
}

// AnchorAt returns the position of a wrapped row.
func (b *Buffer) AnchorAt(width, row int) Anchor {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.count() {
		h := wrapped(b.width(i), width)
		if row < h {
			return Anchor{Line: b.dropped + i, Row: row}
		}
		row -= h
	}
	return Anchor{Line: b.dropped + b.count()}
}

// RowOf is the reverse of AnchorAt. A position that has been trimmed away
// gives the first row.
func (b *Buffer) RowOf(width int, a Anchor) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if a.Line < b.dropped {
		return 0
	}
	row := 0
	for i := range min(a.Line-b.dropped, b.count()) {
		row += wrapped(b.width(i), width)
	}
	return row + a.Row
}

// Tail returns the last n lines without styling.
func (b *Buffer) Tail(n int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for i := max(0, b.count()-n); i < b.count(); i++ {
		out = append(out, ansi.Strip(b.line(i).text))
	}
	return strings.Join(out, "\n")
}

func wrapped(lineWidth, width int) int {
	if width < 1 || lineWidth <= width {
		return 1
	}
	return (lineWidth + width - 1) / width
}

func (b *Buffer) rows(width int) int {
	n := 0
	for i := range b.count() {
		n += wrapped(b.width(i), width)
	}
	return n
}

// count is the number of lines, without the empty one the cursor waits on
// after a newline.
func (b *Buffer) count() int {
	n := len(b.screen)
	if len(b.screen[n-1]) == 0 {
		n--
	}
	return len(b.history) + n
}

func (b *Buffer) width(i int) int {
	if i < len(b.history) {
		return b.history[i].width
	}
	return len(b.screen[i-len(b.history)])
}

func (b *Buffer) line(i int) line {
	if i < len(b.history) {
		return b.history[i]
	}
	return encode(b.screen[i-len(b.history)])
}

func encode(cells []cell) line {
	var s strings.Builder
	var now style
	for _, c := range cells {
		if c.style != now {
			s.WriteString(c.style.sequence())
			now = c.style
		}
		s.WriteString(c.text)
	}
	if now != (style{}) {
		s.WriteString("\x1b[m")
	}
	return line{text: s.String(), width: len(cells)}
}

// scroll moves lines that no longer fit on the screen to the history.
func (b *Buffer) scroll() {
	for len(b.screen) > b.height {
		b.history = append(b.history, encode(b.screen[0]))
		b.screen = b.screen[1:]
		b.row = max(b.row-1, 0)
	}
	// Trim in chunks so a busy log doesn't move the slice for every line.
	if extra := len(b.history) - MaxLines; extra > MaxLines/10 {
		b.history = append([]line(nil), b.history[extra:]...)
		b.dropped += extra
	}
}

func (b *Buffer) moveTo(row, col int) {
	b.row = min(max(row, 0), b.height-1)
	b.col = max(col, 0)
	for len(b.screen) <= b.row {
		b.screen = append(b.screen, nil)
	}
}

func (b *Buffer) put(c cell) {
	l := b.screen[b.row]
	for len(l) <= b.col {
		l = append(l, cell{text: " "})
	}
	l[b.col] = c
	b.screen[b.row] = l
	b.col++
}

func (b *Buffer) print(r rune) {
	s := string(r)
	w := ansi.StringWidth(s)
	if w == 0 { // combining mark or joiner: belongs to the previous character
		if l := b.screen[b.row]; b.col > 0 && b.col <= len(l) {
			at := b.col - 1
			if l[at].text == "" && at > 0 {
				at--
			}
			l[at].text += s
		}
		return
	}
	b.put(cell{text: s, style: b.style})
	if w == 2 {
		b.put(cell{style: b.style})
	}
}

func (b *Buffer) control(c byte) {
	switch c {
	case '\r':
		b.col = 0
	case '\b':
		b.col = max(b.col-1, 0)
	case '\t':
		b.pad(b.col - b.col%8 + 8)
	case '\n', '\v', '\f':
		b.newline()
	}
}

// pad moves the cursor right, filling cells that don't exist yet.
func (b *Buffer) pad(col int) {
	for len(b.screen[b.row]) < col {
		b.screen[b.row] = append(b.screen[b.row], cell{text: " "})
	}
	b.col = col
}

func (b *Buffer) newline() {
	b.row++
	if b.row == len(b.screen) {
		b.screen = append(b.screen, nil)
	}
	b.scroll()
}

func (b *Buffer) escape(cmd ansi.Cmd) {
	if cmd.Intermediate() != 0 {
		return
	}
	switch cmd.Final() {
	case '7':
		b.saved = [2]int{b.row, b.col}
	case '8':
		b.moveTo(b.saved[0], b.saved[1])
	case 'c':
		b.clear()
		b.style = style{}
	case 'M':
		b.moveTo(b.row-1, b.col)
	}
}

func (b *Buffer) csi(cmd ansi.Cmd, params ansi.Params) {
	if cmd.Prefix() != 0 || cmd.Intermediate() != 0 {
		return
	}
	n := func(i, def int) int {
		if v, _, ok := params.Param(i, def); ok && v > 0 {
			return v
		}
		return def
	}
	switch cmd.Final() {
	case 'm':
		b.style.apply(params)
	case 'A':
		b.moveTo(b.row-n(0, 1), b.col)
	case 'B':
		b.moveTo(b.row+n(0, 1), b.col)
	case 'C':
		b.col += min(n(0, 1), 1000)
	case 'D':
		b.col = max(b.col-n(0, 1), 0)
	case 'E':
		b.moveTo(b.row+n(0, 1), 0)
	case 'F':
		b.moveTo(b.row-n(0, 1), 0)
	case 'G':
		b.col = min(n(0, 1), 1000) - 1
	case 'H', 'f':
		b.moveTo(n(0, 1)-1, min(n(1, 1), 1000)-1)
	case 's':
		b.saved = [2]int{b.row, b.col}
	case 'u':
		b.moveTo(b.saved[0], b.saved[1])
	case 'K':
		b.eraseLine(n(0, 0))
	case 'J':
		b.eraseScreen(n(0, 0))
	}
}

func (b *Buffer) eraseLine(mode int) {
	l := b.screen[b.row]
	switch mode {
	case 0:
		b.screen[b.row] = l[:min(b.col, len(l))]
	case 1:
		for i := range min(b.col+1, len(l)) {
			l[i] = cell{text: " "}
		}
	case 2:
		b.screen[b.row] = nil
	}
}

func (b *Buffer) eraseScreen(mode int) {
	switch mode {
	case 0:
		b.eraseLine(0)
		b.screen = b.screen[:b.row+1]
	case 1:
		for i := range b.row {
			b.screen[i] = nil
		}
		b.eraseLine(1)
	case 2:
		b.clear()
	}
}

// clear starts an empty screen. What was on it stays in the history: a log is
// worth more than a faithful clear.
func (b *Buffer) clear() {
	last := len(b.screen)
	for last > 0 && len(b.screen[last-1]) == 0 {
		last--
	}
	for _, l := range b.screen[:last] {
		b.history = append(b.history, encode(l))
	}
	b.screen = make([][]cell, 1)
	b.row, b.col = 0, 0
}

// style is the text styling set by SGR sequences.
type style struct {
	fg, bg string // SGR parameters, such as "31" or "38;5;208"
	attrs  uint16 // bit n is set when SGR attribute n (1-9) is on
}

func (s style) sequence() string {
	params := []string{"0"}
	for i := 1; i <= 9; i++ {
		if s.attrs&(1<<i) != 0 {
			params = append(params, strconv.Itoa(i))
		}
	}
	if s.fg != "" {
		params = append(params, s.fg)
	}
	if s.bg != "" {
		params = append(params, s.bg)
	}
	return "\x1b[" + strings.Join(params, ";") + "m"
}

func (s *style) apply(params ansi.Params) {
	if len(params) == 0 {
		*s = style{}
		return
	}
	for i := 0; i < len(params); i++ {
		p, sub, _ := params.Param(i, 0)
		switch {
		case p == 0:
			*s = style{}
		case p <= 9:
			s.attrs |= 1 << p
			if p == 4 && sub { // "4:3" is a curly underline, "4:0" none
				i++
				if v, _, _ := params.Param(i, 0); v == 0 {
					s.attrs &^= 1 << 4
				}
			}
		case p == 21 || p == 22:
			s.attrs &^= 1<<1 | 1<<2
		case p == 25:
			s.attrs &^= 1<<5 | 1<<6
		case p >= 23 && p <= 29:
			s.attrs &^= 1 << (p - 20)
		case p >= 30 && p <= 37 || p >= 90 && p <= 97:
			s.fg = strconv.Itoa(p)
		case p >= 40 && p <= 47 || p >= 100 && p <= 107:
			s.bg = strconv.Itoa(p)
		case p == 39:
			s.fg = ""
		case p == 49:
			s.bg = ""
		case p == 38 || p == 48 || p == 58:
			color, used := extended(params[i:])
			i += used
			if p == 38 {
				s.fg = color
			} else if p == 48 {
				s.bg = color
			}
		}
	}
}

// extended reads a 256-colour or RGB colour. It returns the colour and how
// many parameters follow the first one.
func extended(params ansi.Params) (string, int) {
	first, colon, _ := params.Param(0, 0)
	var rest []int
	for i := 1; i < len(params); i++ {
		v, more, _ := params.Param(i, 0)
		rest = append(rest, v)
		if colon && !more {
			break
		}
	}
	if len(rest) == 0 {
		return "", 0
	}
	need := map[int]int{5: 1, 2: 3}[rest[0]]
	if need == 0 || len(rest) < 1+need {
		return "", len(rest)
	}
	values, used := rest[1:1+need], 1+need
	if colon { // "38:2:<colour space>:r:g:b" may have an extra field
		values, used = rest[len(rest)-need:], len(rest)
	}
	out := strconv.Itoa(first) + ";" + strconv.Itoa(rest[0])
	for _, v := range values {
		out += ";" + strconv.Itoa(v)
	}
	return out, used
}
