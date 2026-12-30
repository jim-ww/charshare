package ui

import (
	"iter"
	"strings"
	"unicode/utf8"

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
}

// Wrap breaks text into lines at spaces, or within words that are too long.
func Wrap(spans []Span, width int) []Line {
	type piece struct {
		cluster
		span, at int
	}
	width = max(width, 1)
	texts := make([]string, len(spans))
	var lines []Line
	var line []piece
	lineWidth := 0
	flush := func(pieces []piece) {
		var out Line
		for len(pieces) > 0 {
			span, n := pieces[0].span, 1
			for n < len(pieces) && pieces[n].span == span {
				n++
			}
			end := pieces[n-1]
			text, style := texts[span][pieces[0].at:end.at+len(end.text)], spans[span].Style
			if last := len(out) - 1; last >= 0 && out[last].Style == style {
				out[last].Text += text
			} else {
				out = append(out, Span{text, style})
			}
			pieces = pieces[n:]
		}
		lines = append(lines, out)
	}
	full := false // a space went past the edge, so the next word starts a line
	for i := range spans {
		texts[i] = printable(spans[i].Text)
		at := 0
		for c := range clusters(texts[i]) {
			p := piece{c, i, at}
			at += len(c.text)
			if c.text == "\n" || full && c.text != " " {
				flush(line)
				line, lineWidth, full = line[:0], 0, false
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
				if cut == 0 {
					flush(line)
				} else {
					flush(line[:cut-1])
				}
				rest := 0
				if cut > 0 {
					rest = copy(line, line[cut:])
				}
				line, lineWidth = line[:rest], 0
				for _, p := range line {
					lineWidth += p.width
				}
			}
			if !full {
				line = append(line, p)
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
		for at := 0; at < len(s); {
			if simple(s, at) {
				if !yield(cluster{s[at : at+1], 1}) {
					return
				}
				at++
				continue
			}
			graphemes := displaywidth.StringGraphemes(s[at:])
			for graphemes.Next() {
				c := cluster{graphemes.Value(), graphemes.Width()}
				if !yield(c) {
					return
				}
				if at += len(c.text); at < len(s) && simple(s, at) {
					break
				}
			}
		}
	}
}

// simple reports whether a character is printable ASCII that nothing combines
// with.
func simple(s string, at int) bool {
	return s[at] >= ' ' && s[at] <= '~' && (at+1 == len(s) || s[at+1] < utf8.RuneSelf)
}
