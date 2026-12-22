package ui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

// theme is a set of colours. Without a background the terminal's own colours
// are left alone.
type theme struct {
	name             string
	background, text string
	muted, accent    string
	good, busy, bad  string
	logo             []string // blended from left to right
}

var themes = []theme{
	// The sixteen basic colours, which follow the terminal's own theme.
	{name: "Terminal", accent: "6", good: "2", busy: "3", bad: "1", muted: "", logo: []string{"14", "12", "13"}},
	{name: "Catppuccin", background: "#1e1e2e", text: "#cdd6f4", muted: "#7f849c", accent: "#cba6f7",
		good: "#a6e3a1", busy: "#f9e2af", bad: "#f38ba8", logo: []string{"#f5c2e7", "#cba6f7", "#89b4fa"}},
	{name: "Dracula", background: "#282a36", text: "#f8f8f2", muted: "#7c8bbd", accent: "#bd93f9",
		good: "#50fa7b", busy: "#f1fa8c", bad: "#ff6e6e", logo: []string{"#ff79c6", "#bd93f9", "#8be9fd"}},
	{name: "Everforest", background: "#2d353b", text: "#d3c6aa", muted: "#859289", accent: "#a7c080",
		good: "#a7c080", busy: "#dbbc7f", bad: "#e67e80", logo: []string{"#dbbc7f", "#a7c080", "#7fbbb3"}},
	{name: "Gruvbox", background: "#282828", text: "#ebdbb2", muted: "#928374", accent: "#fe8019",
		good: "#b8bb26", busy: "#fabd2f", bad: "#fb4934", logo: []string{"#fabd2f", "#fe8019", "#fb4934"}},
	{name: "Nord", background: "#2e3440", text: "#d8dee9", muted: "#8390a8", accent: "#88c0d0",
		good: "#a3be8c", busy: "#ebcb8b", bad: "#d57780", logo: []string{"#8fbcbb", "#88c0d0", "#81a1c1"}},
	{name: "Rosé Pine", background: "#191724", text: "#e0def4", muted: "#908caa", accent: "#c4a7e7",
		good: "#9ccfd8", busy: "#f6c177", bad: "#eb6f92", logo: []string{"#f6c177", "#eb6f92", "#c4a7e7"}},
	{name: "Synthwave", background: "#241b2f", text: "#f0eff1", muted: "#848bbd", accent: "#ff7edb",
		good: "#72f1b8", busy: "#fede5d", bad: "#ff5c65", logo: []string{"#fede5d", "#ff7edb", "#36f9f6"}},
	{name: "Tokyo Night", background: "#1a1b26", text: "#c0caf5", muted: "#737aa2", accent: "#7aa2f7",
		good: "#9ece6a", busy: "#e0af68", bad: "#f7768e", logo: []string{"#bb9af7", "#7aa2f7", "#7dcfff"}},
	{name: "Daylight", background: "#fafafa", text: "#383a42", muted: "#767880", accent: "#4078f2",
		good: "#3a7d38", busy: "#9a6700", bad: "#ca3a30", logo: []string{"#a626a4", "#4078f2", "#0184bc"}},
}

// findTheme returns the position of a theme, or 0 and false.
func findTheme(name string) (int, bool) {
	for i, t := range themes {
		if strings.EqualFold(t.name, name) {
			return i, true
		}
	}
	return 0, false
}

// styles are the ready-made styles of a theme.
type styles struct {
	bold, dim, accent, good, busy, bad, selected lipgloss.Style

	background, text color.Color // nil for the terminal's own
	logo             []string
}

func newStyles(t theme) styles {
	fg := func(c string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(c)) }
	s := styles{
		bold:     lipgloss.NewStyle().Bold(true),
		dim:      lipgloss.NewStyle().Faint(true),
		selected: lipgloss.NewStyle().Reverse(true),
		accent:   fg(t.accent), good: fg(t.good), busy: fg(t.busy), bad: fg(t.bad),
		logo: drawLogo(t),
	}
	if t.background != "" {
		s.background, s.text = lipgloss.Color(t.background), lipgloss.Color(t.text)
		s.dim = fg(t.muted)
		s.selected = fg(t.background).Background(lipgloss.Color(t.accent)).Bold(true)
	}
	return s
}

// The pixels of the logo, one letter after another.
var letters = [][]string{
	{"#   ", "#   ", "#   ", "#   ", "####"},
	{" ## ", "#  #", "####", "#  #", "#  #"},
	{"####", "   #", " ## ", "#   ", "####"},
	{"#   #", " # # ", "  #  ", "  #  ", "  #  "},
	{"#   #", "## ##", "# # #", "#   #", "#   #"},
	{" ## ", "#  #", "####", "#  #", "#  #"},
	{"#  #", "# # ", "##  ", "# # ", "#  #"},
	{"####", "#   ", "### ", "#   ", "####"},
}

const (
	logoWidth  = 42
	logoPixels = 6 // five for the letters and one for the shadow
	logoRows   = logoPixels / 2
)

// drawLogo draws "LAZYMAKE", two pixels to a character. Themes with their own
// background get a gradient and a faint drop shadow; the basic colours can't be
// blended, so there each letter has one colour.
func drawLogo(t theme) []string {
	const (
		empty = iota
		shadow
		letter
	)
	var pixels [logoPixels][logoWidth]int
	columns := make([]color.Color, logoWidth)
	blended := t.background != ""
	left := 0
	for i, l := range letters {
		for x := range l[0] {
			columns[left+x] = lipgloss.Color(t.logo[i*len(t.logo)/len(letters)])
		}
		for y, row := range l {
			for x, c := range row {
				if c == '#' {
					pixels[y][left+x] = letter
					if blended && pixels[y+1][left+x+1] == empty {
						pixels[y+1][left+x+1] = shadow
					}
				}
			}
		}
		left += len(l[0]) + 1
	}

	var shade color.Color
	if blended {
		var stops []color.Color
		for _, c := range t.logo {
			stops = append(stops, lipgloss.Color(c))
		}
		columns = lipgloss.Blend1D(logoWidth, stops...)
		shade = lipgloss.Blend1D(5, lipgloss.Color(t.background), lipgloss.Color(t.muted))[1]
	}

	var out []string
	for y := 0; y < logoPixels; y += 2 {
		var row strings.Builder
		for x := range logoWidth {
			paint := func(kind int) color.Color {
				if kind == letter {
					return columns[x]
				}
				return shade
			}
			top, bottom := pixels[y][x], pixels[y+1][x]
			switch {
			case top == empty && bottom == empty:
				row.WriteByte(' ')
			case bottom == empty:
				row.WriteString(lipgloss.NewStyle().Foreground(paint(top)).Render("▀"))
			case top == empty:
				row.WriteString(lipgloss.NewStyle().Foreground(paint(bottom)).Render("▄"))
			case top == bottom:
				row.WriteString(lipgloss.NewStyle().Foreground(paint(top)).Render("█"))
			default:
				row.WriteString(lipgloss.NewStyle().Foreground(paint(top)).Background(paint(bottom)).Render("▀"))
			}
		}
		out = append(out, row.String())
	}
	return out
}
