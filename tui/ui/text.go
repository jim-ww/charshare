package ui

import (
	"iter"
	"strings"

	"github.com/clipperhouse/displaywidth"
)

// Style is how text looks. Without a background it keeps the one below.
type Style struct {
	Color                           Color
	Background                      *Color
	Bold, Italic, Underline, Strike bool
}

// Span is a part of a text with its own style.
type Span struct {
	Text  string
	Style Style
}

// Line is one row of wrapped text.
type Line []Span

// Width returns how many cells a text without line breaks takes.
func Width(s string) int { return displaywidth.String(s) }

// Truncate shortens a text to fit the width.
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return displaywidth.TruncateString(s, width, "…")
}

// OneLine replaces line breaks and other control characters by spaces.
func OneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case r < ' ' || r == 0x7f || r >= 0x80 && r < 0xa0:
			return -1
		}
		return r
	}, s)
}

type cluster struct {
	text  string
	width int
	style *Style
}

// Wrap breaks text into lines at spaces, or within words that are too long.
func Wrap(spans []Span, width int) []Line {
	width = max(width, 1)
	var lines []Line
	var line []cluster
	lineWidth := 0
	flush := func(clusters []cluster) {
		var out Line
		for _, c := range clusters {
			if last := len(out) - 1; last >= 0 && out[last].Style == *c.style {
				out[last].Text += c.text
			} else {
				out = append(out, Span{c.text, *c.style})
			}
		}
		lines = append(lines, out)
	}
	full := false // a space went past the edge, so the next word starts a line
	for i := range spans {
		style := &spans[i].Style
		graphemes := displaywidth.StringGraphemes(printable(spans[i].Text))
		for graphemes.Next() {
			c := cluster{graphemes.Value(), graphemes.Width(), style}
			if c.text == "\n" || full && c.text != " " {
				flush(line)
				line, lineWidth, full = nil, 0, false
				if c.text == "\n" {
					continue
				}
			}
			for lineWidth+c.width > width && len(line) > 0 && !full {
				if full = c.text == " "; full {
					break
				}
				cut := len(line)
				for cut > 0 && line[cut-1].text != " " {
					cut--
				}
				var rest []cluster
				if cut > 0 {
					rest = append(rest, line[cut:]...)
					line = line[:cut-1]
				}
				flush(line)
				line, lineWidth = rest, 0
				for _, c := range rest {
					lineWidth += c.width
				}
			}
			if !full {
				line = append(line, c)
				lineWidth += c.width
			}
		}
	}
	flush(line)
	return lines
}

// clusters returns what a reader sees as single characters.
func clusters(s string) iter.Seq[cluster] {
	return func(yield func(cluster) bool) {
		graphemes := displaywidth.StringGraphemes(s)
		for graphemes.Next() {
			if !yield(cluster{graphemes.Value(), graphemes.Width(), nil}) {
				return
			}
		}
	}
}
