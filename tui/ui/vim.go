package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gdamore/tcell/v3"
)

// register is what was deleted or copied last.
type register struct {
	text  string
	lines bool // whole ones
}

// maxCount keeps typos from freezing the app.
const maxCount = 1000

// Mode is "insert", "normal" or "visual" while a text field with vim keys has
// the keyboard, and otherwise "".
func (u *UI) Mode() string {
	e := u.editors[u.focus]
	switch {
	case !u.Vim || e == nil || e.plain || !u.Typing():
		return ""
	case !u.normal:
		return "insert"
	case e.visual:
		return "visual"
	}
	return "normal"
}

// EscapeStays reports whether Escape changes the mode of a text field, instead
// of leaving it.
func (u *UI) EscapeStays() bool {
	e := u.editors[u.focus]
	return e != nil && e.escape
}

// Insert goes back to typing.
func (u *UI) Insert() { u.normal = false }

// Normal ends typing without leaving the text field.
func (u *UI) Normal() {
	u.normal = true
	if e := u.editors[u.focus]; e != nil {
		e.keys, e.visual, e.visualLines = "", false, false
		e.move(e.cursor, false)
	}
}

// translate turns the vim keys that work outside of text fields into others.
func (u *UI) translate(key *tcell.EventKey) *tcell.EventKey {
	after := u.prefix
	u.prefix = false
	if key.Key() != tcell.KeyRune || key.Modifiers()&^tcell.ModShift != 0 || u.Typing() {
		return key
	}
	to := func(key tcell.Key) *tcell.EventKey { return tcell.NewEventKey(key, "", 0) }
	if after {
		switch text := key.Str(); text {
		case "g":
			return to(tcell.KeyHome)
		case "t", "T":
			return tcell.NewEventKey(tcell.KeyRune, "g"+text, 0)
		}
	}
	arrow := map[string]tcell.Key{"h": tcell.KeyLeft, "j": tcell.KeyDown, "k": tcell.KeyUp, "l": tcell.KeyRight}
	switch text := key.Str(); text {
	case "h", "j", "k", "l":
		u.normal = true // for text fields it leads to
		return to(arrow[text])
	case "g":
		u.prefix = true
		return nil
	case "G":
		return to(tcell.KeyEnd)
	}
	return key
}

func lineStart(text string, at int) int { return strings.LastIndexByte(text[:at], '\n') + 1 }

func lineEnd(text string, at int) int {
	if i := strings.IndexByte(text[at:], '\n'); i >= 0 {
		return at + i
	}
	return len(text)
}

func firstLetter(text string, at int) int {
	start, end := lineStart(text, at), lineEnd(text, at)
	return end - len(strings.TrimLeft(text[start:end], " \t"))
}

// kind tells the parts of a line that words consist of apart.
func kind(text string, at int, big bool) int {
	r, _ := utf8.DecodeRuneInString(text[at:])
	switch {
	case unicode.IsSpace(r):
		return 0
	case big || isWord(r):
		return 1
	}
	return 2
}

func (e *editor) wordForward(text string, at int, big bool) int {
	if at >= len(text) {
		return at
	}
	for k := kind(text, at, big); k != 0 && at < len(text) && kind(text, at, big) == k; {
		at = next(text, at)
	}
	for at < len(text) && kind(text, at, big) == 0 {
		at = next(text, at)
	}
	return at
}

func (e *editor) wordEnd(text string, at int, big bool) int {
	at = next(text, at)
	for at < len(text) && kind(text, at, big) == 0 {
		at = next(text, at)
	}
	if at >= len(text) {
		return previous(text, len(text))
	}
	for k := kind(text, at, big); ; {
		after := next(text, at)
		if after >= len(text) || kind(text, after, big) != k {
			return at
		}
		at = after
	}
}

func (e *editor) wordBack(text string, at int, big bool) int {
	at = previous(text, at)
	for at > 0 && kind(text, at, big) == 0 {
		at = previous(text, at)
	}
	for k := kind(text+" ", at, big); at > 0; {
		before := previous(text, at)
		if kind(text, before, big) != k {
			break
		}
		at = before
	}
	return at
}

type motion struct {
	from, to int
	lines    bool // whole ones
}

// find looks for a character in the line, as f, F, t and T do.
func find(text string, at int, how byte, char string, count int) (int, bool) {
	start, end := lineStart(text, at), lineEnd(text, at)
	to := at
	for range count {
		if how == 'f' || how == 't' {
			from := next(text, to)
			if how == 't' && to != at {
				from = next(text, from)
			}
			if from >= end {
				return at, false
			}
			i := strings.Index(text[from:end], char)
			if i < 0 {
				return at, false
			}
			if to = from + i; how == 't' {
				to = previous(text, to)
			}
			continue
		}
		before := to
		if how == 'T' && to != at {
			before = previous(text, to)
		}
		i := strings.LastIndex(text[start:before], char)
		if i < 0 {
			return at, false
		}
		if to = start + i; how == 'T' {
			to += len(char)
		}
	}
	return to, true
}

// object finds what iw, a( and so on stand for.
func (e *editor) object(text string, around bool, name string) (m motion, ok bool) {
	at, start, end := e.cursor, lineStart(text, e.cursor), lineEnd(text, e.cursor)
	if at >= end && name != "w" && name != "W" {
		at = previous(text, end)
	}
	switch name {
	case "w", "W":
		if at >= end {
			return m, false
		}
		big := name == "W"
		same := func(k int) (from, to int) {
			for from = at; from > start && kind(text, previous(text, from), big) == k; {
				from = previous(text, from)
			}
			for to = at; to < end && kind(text, to, big) == k; {
				to = next(text, to)
			}
			return from, to
		}
		m.from, m.to = same(kind(text, at, big))
		if around {
			to := m.to
			for m.to < end && kind(text, m.to, big) == 0 {
				m.to = next(text, m.to)
			}
			for m.to == to && m.from > start && kind(text, previous(text, m.from), big) == 0 {
				m.from = previous(text, m.from)
			}
		}
		return m, true
	case "\"", "'", "`", "*":
		for from := start; ; {
			open := strings.Index(text[from:end], name)
			if open < 0 {
				return m, false
			}
			open += from
			shut := strings.Index(text[open+1:end], name)
			if shut < 0 {
				return m, false
			}
			shut += open + 1
			if at <= shut {
				m.from, m.to = open+1, shut
				break
			}
			from = shut + 1
		}
	case "(", ")", "b", "[", "]", "{", "}", "B":
		pair := map[string]string{"(": "()", ")": "()", "b": "()", "[": "[]", "]": "[]", "{": "{}", "}": "{}", "B": "{}"}[name]
		depth, open := 0, -1
		for i := min(at, len(text)-1); i >= 0 && open < 0; i-- {
			switch {
			case text[i] == pair[1] && i != at:
				depth++
			case text[i] == pair[0] && depth == 0:
				open = i
			case text[i] == pair[0]:
				depth--
			}
		}
		if open < 0 {
			return m, false
		}
		depth = 0
		for i := open + 1; i < len(text); i++ {
			switch {
			case text[i] == pair[0]:
				depth++
			case text[i] == pair[1] && depth == 0:
				m.from, m.to = open+1, i
				if around {
					m.from, m.to = open, i+1
				}
				return m, true
			case text[i] == pair[1]:
				depth--
			}
		}
		return m, false
	default:
		return m, false
	}
	if around {
		m.from, m.to = m.from-1, m.to+1
	}
	return m, true
}

// command is a finished one, such as 2dw.
type command struct {
	count    int  // 1 if there is none
	counted  bool // it's written out
	operator byte // d, c or y, or 0
	name     string
	char     string // for f, F, t, T and r
}

// parse reports done if nothing more has to be typed.
func parse(keys string, visual bool) (c command, done bool) {
	c.count = 1
	number := func() {
		n := 0
		for len(keys) > 0 && keys[0] >= '0' && keys[0] <= '9' && (n > 0 || keys[0] != '0') {
			n = min(n*10+int(keys[0]-'0'), maxCount)
			keys = keys[1:]
		}
		if n > 0 {
			c.count, c.counted = min(c.count*n, maxCount), true
		}
	}
	number()
	if keys != "" && strings.IndexByte("dcy", keys[0]) >= 0 && !visual {
		c.operator, keys = keys[0], keys[1:]
		number()
		if keys != "" && keys[0] == c.operator {
			c.name = "line"
			return c, true
		}
	}
	if keys == "" {
		return c, false
	}
	first := keys[:1]
	switch {
	case strings.Contains("fFtTr", first):
		c.name, c.char = first, keys[1:]
		return c, c.char != ""
	case first == "g", strings.Contains("ia", first) && (c.operator != 0 || visual):
		c.name = keys
		return c, len(keys) > 1
	}
	c.name = keys
	return c, true
}

// motion finds where a motion leads to, starting at the cursor.
func (e *editor) motion(text string, c command) (m motion, ok bool) {
	at, to := e.cursor, e.cursor
	start, end := lineStart(text, at), lineEnd(text, at)
	inclusive := false
	big := c.name == strings.ToUpper(c.name)
	switch c.name {
	case "h":
		for range c.count {
			to = max(previous(text, to), start)
		}
	case "l", " ":
		for range c.count {
			to = min(next(text, to), end)
		}
	case "w", "W":
		if c.operator == 'c' && at < end && kind(text, at, big) != 0 { // as if it were e
			if to = previous(text, next(text, at)); next(text, at) < end && kind(text, next(text, at), big) == kind(text, at, big) {
				to = e.wordEnd(text, at, big)
			}
			for range c.count - 1 {
				to = e.wordEnd(text, to, big)
			}
			inclusive = true
			break
		}
		for range c.count {
			to = e.wordForward(text, to, big)
		}
		if last := lineStart(text, to); c.operator != 0 && last > at && strings.TrimSpace(text[last:to]) == "" {
			to = max(last-1, at) // the line break stays
		}
	case "e", "E":
		for range c.count {
			to = e.wordEnd(text, to, big)
		}
		inclusive = true
	case "b", "B":
		for range c.count {
			to = e.wordBack(text, to, big)
		}
	case "0":
		to = start
	case "^", "_":
		to = firstLetter(text, at)
	case "$":
		for range c.count - 1 {
			end = lineEnd(text, min(end+1, len(text)))
		}
		to = end
	case "f", "F", "t", "T":
		if to, ok = find(text, at, c.name[0], c.char, c.count); !ok {
			return m, false
		}
		inclusive = c.name == "f" || c.name == "t"
		e.found = c
	case ";", ",":
		again := e.found
		if again.name == "" {
			return m, false
		}
		if c.name == "," {
			again.name = map[string]string{"f": "F", "F": "f", "t": "T", "T": "t"}[again.name]
		}
		found := e.found
		again.count, again.operator = c.count, c.operator
		m, ok = e.motion(text, again)
		e.found = found
		return m, ok
	case "gg", "G":
		m.lines = true
		if to = 0; c.name == "G" && !c.counted {
			to = lineStart(text, len(text))
		}
		if c.counted {
			for range c.count - 1 {
				to = min(lineEnd(text, to)+1, lineStart(text, len(text)))
			}
		}
	case "line", "j", "k":
		m.lines = true
		steps := c.count
		if c.name == "line" {
			steps--
		}
		for range steps {
			if c.name == "k" {
				to = lineStart(text, max(lineStart(text, to)-1, 0))
			} else {
				to = min(lineEnd(text, to)+1, lineStart(text, len(text)))
			}
		}
	default:
		return m, false
	}
	if inclusive && c.operator != 0 {
		to = next(text, to)
	}
	m.from, m.to = at, to
	return m, true
}

// operate deletes, changes or copies a part of the text.
func (u *UI) operate(e *editor, value *string, operator byte, m motion, f Field) {
	text := *value
	from, to := min(m.from, m.to), max(m.from, m.to)
	if m.lines {
		from, to = lineStart(text, from), lineEnd(text, to)
	}
	u.register = register{text[from:to], m.lines}
	switch operator {
	case 'y':
		u.Copy(u.register.text)
		e.move(from, false)
	case 'd':
		if m.lines { // with one line break
			if to < len(text) {
				to++
			} else if from > 0 {
				from--
			}
		}
		e.replace(value, from, to, "", f)
		if m.lines {
			e.move(firstLetter(*value, lineStart(*value, min(from, len(*value)))), false)
		}
	case 'c':
		e.replace(value, from, to, "", f)
		e.move(from, false)
		u.normal = false
	}
}

// vimKey handles a key in a text field. It reports whether that's all there is
// to do about it.
func (u *UI) vimKey(e *editor, value *string, f Field) (used bool) {
	k, text := u.in.key, *value
	key, mod := k.Key(), k.Modifiers()&^tcell.ModShift
	if !u.normal {
		if key != tcell.KeyEscape || text == "" {
			return false
		}
		u.normal = true
		e.move(max(previous(text, e.cursor), lineStart(text, e.cursor)), false)
		return true
	}
	stop := func() { e.keys, e.visual, e.visualLines = "", false, false }
	switch {
	case key == tcell.KeyEscape:
		if e.keys == "" && !e.visual {
			return false
		}
		stop()
		e.move(e.cursor, false)
		return true
	case key == tcell.KeyCtrlR:
		e.step(value, &e.redo, &e.undo)
		return true
	case key == tcell.KeyBackspace && mod == 0:
		e.keys += "h"
	case key == tcell.KeyDelete && mod == 0:
		e.keys += "x"
	case key == tcell.KeyEnter && !f.Submit:
		e.keys += "j"
	case key == tcell.KeyRune && mod == 0:
		e.keys += k.Str()
	default:
		return false
	}
	c, done := parse(e.keys, e.visual)
	if !done {
		return true
	}
	e.keys = ""
	defer func() {
		if u.normal && !e.visual { // the cursor is on a character, not after it
			if at := e.cursor; at > lineStart(*value, at) && at == lineEnd(*value, at) {
				column := e.column
				e.move(previous(*value, at), false)
				e.column = column
			}
		}
	}()
	insert := func(at int) {
		stop()
		e.move(at, false)
		u.normal = false
	}
	if e.visual {
		from, to := e.selected(text)
		m := motion{from, to, e.visualLines}
		if m.lines { // operate does that itself, and to is after the line
			m.to = max(e.cursor, e.anchor)
		}
		switch c.name {
		case "d", "x", "c", "s", "y":
			stop()
			u.operate(e, value, map[string]byte{"d": 'd', "x": 'd', "c": 'c', "s": 'c', "y": 'y'}[c.name], m, f)
			return true
		case "p":
			stop()
			old := u.register
			u.operate(e, value, 'd', motion{from, to, false}, f)
			e.replace(value, from, from, old.text, f)
			u.register = old
			return true
		case "~":
			stop()
			e.replace(value, from, to, swapCase(text[from:to]), f)
			e.move(from, false)
			return true
		case "v", "V":
			if e.visualLines == (c.name == "V") {
				stop()
				e.move(e.cursor, false)
			} else {
				e.visualLines = c.name == "V"
			}
			return true
		case "o":
			e.cursor, e.anchor = e.anchor, e.cursor
			return true
		}
		if len(c.name) == 2 && (c.name[0] == 'i' || c.name[0] == 'a') {
			if m, ok := e.object(text, c.name[0] == 'a', c.name[1:]); ok && m.from < m.to {
				e.anchor, e.cursor = m.from, previous(text, m.to)
			}
			return true
		}
	}
	if c.operator != 0 {
		m, ok := motion{}, false
		if len(c.name) > 1 && c.name != "line" && c.name != "gg" {
			m, ok = e.object(text, c.name[0] == 'a', c.name[1:])
		} else {
			m, ok = e.motion(text, c)
		}
		if ok {
			u.operate(e, value, c.operator, m, f)
		}
		return true
	}
	at, start, end := e.cursor, lineStart(text, e.cursor), lineEnd(text, e.cursor)
	letters := func() int { // that a count is about
		to := at
		for range c.count {
			to = min(next(text, to), end)
		}
		return to
	}
	switch c.name {
	case "i":
		insert(at)
	case "a":
		insert(min(next(text, at), end))
	case "I":
		insert(firstLetter(text, at))
	case "A":
		insert(end)
	case "o", "O":
		if !f.Multiline {
			insert(end)
			break
		}
		if c.name == "o" {
			e.replace(value, end, end, "\n", f)
			insert(e.cursor)
		} else {
			e.replace(value, start, start, "\n", f)
			insert(start)
		}
	case "v", "V":
		e.visual, e.visualLines, e.anchor = true, c.name == "V", at
	case "x":
		u.operate(e, value, 'd', motion{at, letters(), false}, f)
	case "X":
		c.name = "h"
		m, _ := e.motion(text, c)
		u.operate(e, value, 'd', m, f)
	case "s":
		u.operate(e, value, 'c', motion{at, letters(), false}, f)
	case "S":
		u.operate(e, value, 'c', motion{at, at, true}, f)
	case "D":
		u.operate(e, value, 'd', motion{at, end, false}, f)
	case "C":
		u.operate(e, value, 'c', motion{at, end, false}, f)
	case "Y":
		u.operate(e, value, 'y', motion{at, at, true}, f)
	case "r":
		if at < end {
			e.replace(value, at, next(text, at), c.char, f)
			e.move(at, false)
		}
	case "~":
		e.replace(value, at, letters(), swapCase(text[at:letters()]), f)
	case "J":
		if end < len(text) {
			after := end + 1 + len(text[end+1:]) - len(strings.TrimLeft(text[end+1:], " \t"))
			e.replace(value, end, after, " ", f)
			e.move(end, false)
		}
	case "p", "P":
		add := u.register.text
		if add == "" {
			break
		}
		if u.register.lines && f.Multiline {
			if c.name == "p" {
				add = strings.Repeat("\n"+add, c.count)
				e.replace(value, end, end, add, f)
				e.move(end+1, false)
			} else {
				e.replace(value, start, start, strings.Repeat(add+"\n", c.count), f)
				e.move(start, false)
			}
			break
		}
		if c.name == "p" {
			at = min(next(text, at), end)
		}
		e.replace(value, at, at, strings.Repeat(add, c.count), f)
		e.move(previous(*value, e.cursor), false)
	case "u":
		for range c.count {
			e.step(value, &e.undo, &e.redo)
		}
	case "j", "k":
		// As the arrow keys do: by rows on the screen, and from the first and
		// last one to other widgets.
		arrow := tcell.KeyDown
		if c.name == "k" {
			arrow = tcell.KeyUp
		}
		u.in.key, e.steps = tcell.NewEventKey(arrow, "", 0), c.count
		return false
	case "h", "l":
		if edge := map[string]int{"h": 0, "l": previous(text, len(text))}[c.name]; !f.Multiline && at == edge && !e.visual {
			u.in.key = tcell.NewEventKey(map[string]tcell.Key{"h": tcell.KeyLeft, "l": tcell.KeyRight}[c.name], "", 0)
			e.leave = true
			return false
		}
		fallthrough
	default:
		if m, ok := e.motion(text, c); ok {
			e.move(m.to, e.visual)
		}
	}
	return true
}

func swapCase(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsUpper(r) {
			return unicode.ToLower(r)
		}
		return unicode.ToUpper(r)
	}, text)
}
