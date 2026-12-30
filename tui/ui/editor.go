package ui

import (
	"maps"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v3"
)

// Field describes a text field.
type Field struct {
	Placeholder string
	Password    bool
	// Multiline lets the user break lines with Enter, or with Alt+Enter if
	// Submit is set.
	Multiline bool
	// Submit reports Enter.
	Submit bool
	// Brief fields are left with a single Escape, also with vim keys.
	Brief bool
	// MaxLength is in UTF-16 units, as browsers count.
	MaxLength int
}

func (f Field) plain() bool { return f.Password || f.Brief }

type edit struct {
	text   string
	cursor int
}

// editor is the state of a text field. Positions are in bytes.
type editor struct {
	cursor int
	anchor int // the other end of the selection
	column int // where moving up and down wants to be, or -1
	offset int // first visible row, or cell for a single line
	undo   []edit
	redo   []edit
	typed  bool // so that a word is undone as a whole
	reveal bool // the cursor, as it was moved
	filled bool // there is text
	enter  bool // is for more than a new line

	// For vim keys.
	plain       bool
	keys        string // of an unfinished command
	visual      bool
	visualLines bool
	found       command // the last f, F, t or T
	steps       int     // for the arrow key that a command has become
	leave       bool    // to the next widget with it
	escape      bool    // it's going to use Escape
}

type row struct{ start, end int }

// rows wraps text without losing any of it, so that every position is
// somewhere on the screen. Spaces may go past the edge.
func rows(text string, width int) (out []row) {
	width = max(width, 1)
	start, afterSpace, x, at := 0, 0, 0, 0
	for c := range clusters(text) {
		next := at + len(c.text)
		if c.text == "\n" || c.text == "\r\n" {
			out = append(out, row{start, at})
			start, afterSpace, x, at = next, next, 0, next
			continue
		}
		for x+c.width > width && c.text != " " && at > start {
			cut := at
			if afterSpace > start {
				cut = afterSpace
			}
			out = append(out, row{start, cut})
			start, x = cut, Width(text[cut:at])
		}
		x += c.width
		at = next
		if c.text == " " {
			afterSpace = at
		}
	}
	return append(out, row{start, len(text)})
}

type rowsKey struct {
	text  string
	width int
}

// rows is like the function, which takes a while for long texts, and remembers
// the last ones.
func (u *UI) rows(text string, width int) []row {
	key := rowsKey{text, width}
	out, ok := u.rowsOf[key]
	if !ok {
		if len(u.rowsOf) >= 16 {
			clear(u.rowsOf)
		}
		out = rows(text, width)
		u.rowsOf[key] = out
	}
	return out
}

// FieldHeight returns how many rows a text needs in a multiline field.
func (u *UI) FieldHeight(text string, width int) int { return len(u.rows(text, width-3)) }

// previous and next return the position one character away.
func previous(text string, at int) int {
	if at == 0 {
		return 0
	}
	// Characters can be long, but hardly ever go over a line break.
	start := strings.LastIndexByte(text[:at-1], '\n') + 1
	last := start
	for c := range clusters(text[start:at]) {
		last = start
		start += len(c.text)
	}
	return last
}

func next(text string, at int) int {
	for c := range clusters(text[at:]) {
		return at + len(c.text)
	}
	return at
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '\'' }

func previousWord(text string, at int) int {
	at = len(strings.TrimRightFunc(text[:at], func(r rune) bool { return !isWord(r) }))
	return len(strings.TrimRightFunc(text[:at], isWord))
}

func nextWord(text string, at int) int {
	rest := strings.TrimLeftFunc(text[at:], func(r rune) bool { return !isWord(r) })
	return len(text) - len(strings.TrimLeftFunc(rest, isWord))
}

func utf16Length(s string) (n int) {
	for _, r := range s {
		if n++; r > 0xffff {
			n++
		}
	}
	return n
}

func (e *editor) selected(text string) (from, to int) {
	from, to = min(e.cursor, e.anchor), max(e.cursor, e.anchor)
	switch {
	case e.visualLines:
		return lineStart(text, from), lineEnd(text, to)
	case e.visual:
		return from, next(text, to)
	}
	return from, to
}

func (e *editor) move(to int, selecting bool) {
	e.cursor = to
	if !selecting {
		e.anchor = to
	}
	e.column, e.typed, e.reveal = -1, false, true
}

// replace puts text in place of a part.
func (e *editor) replace(value *string, from, to int, text string, f Field) {
	if !f.Multiline {
		text = OneLine(text)
	}
	if f.MaxLength > 0 {
		left := f.MaxLength - utf16Length((*value)[:from]+(*value)[to:])
		end := 0
		for c := range clusters(text) {
			if left -= utf16Length(c.text); left < 0 {
				break
			}
			end += len(c.text)
		}
		text = text[:end]
	}
	if from == to && text == "" {
		return
	}
	typing := from == to && len(text) <= 4 && text != " " && text != "\n"
	if !typing || !e.typed {
		if e.undo = append(e.undo, edit{*value, e.cursor}); len(e.undo) > 200 {
			e.undo = e.undo[1:]
		}
	}
	e.redo = nil
	*value = (*value)[:from] + text + (*value)[to:]
	e.move(from+len(text), false)
	e.typed = typing
}

// step goes back or forward in the history.
func (e *editor) step(value *string, from, to *[]edit) {
	if len(*from) == 0 {
		return
	}
	last := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, edit{*value, e.cursor})
	*value = last.text
	e.move(min(last.cursor, len(last.text)), false)
}

func rowAt(lines []row, at int) int {
	for i := len(lines) - 1; i > 0; i-- {
		if at >= lines[i].start {
			return i
		}
	}
	return 0
}

// position returns the place in a row that is closest to a cell.
func position(text string, r row, x int) int {
	at := r.start
	for c := range clusters(text[r.start:r.end]) {
		if x -= c.width; x < 0 {
			break
		}
		at += len(c.text)
	}
	return at
}

// Cursor returns where in the text the cursor of a field is, or -1 if text is
// selected or the field doesn't have the keyboard.
func (u *UI) Cursor(id string) int {
	e := u.editors[id]
	if e == nil || u.focus != id || e.cursor != e.anchor {
		return -1
	}
	return e.cursor
}

// Forget drops the state of widgets whose ID starts with a prefix, for when
// they are about something else from now on.
func (u *UI) Forget(prefix string) {
	maps.DeleteFunc(u.editors, func(id string, _ *editor) bool { return strings.HasPrefix(id, prefix) })
	maps.DeleteFunc(u.scrolls, func(id string, _ *scroll) bool { return strings.HasPrefix(id, prefix) })
	maps.DeleteFunc(u.open, func(id string, _ bool) bool { return strings.HasPrefix(id, prefix) })
	if prefix == "" {
		u.register = register{}
	}
}

// CursorToEnd is for after changing the text of a field.
func (u *UI) CursorToEnd(id string) {
	if e := u.editors[id]; e != nil {
		e.move(1<<30, false)
	}
}

// Replace changes the whole text of a field, which can be undone.
func (u *UI) Replace(id string, value *string, text string) {
	if e := u.editors[id]; e != nil {
		e.replace(value, 0, len(*value), text, Field{Multiline: true})
		return
	}
	*value = text
}

// Edit is a text field. It returns whether the text changed, and whether the
// user pressed Enter in a field with Submit.
func (u *UI) Edit(id string, r Rect, value *string, f Field) (changed, submitted bool) {
	e := u.editors[id]
	if e == nil {
		e = &editor{plain: f.plain(), cursor: len(*value), anchor: len(*value), column: -1}
		u.editors[id] = e
	}
	e.cursor, e.anchor = min(e.cursor, len(*value)), min(e.anchor, len(*value))
	before := *value
	inner := Rect{r.X + 1, r.Y, max(r.W-2, 1), r.H}
	if f.Multiline {
		inner.W-- // for the scroll bar
	}
	layout := func() []row {
		if f.Multiline {
			return u.rows(*value, inner.W)
		}
		return []row{{0, len(*value)}}
	}
	lines := layout()
	focused := u.focusable(id, r)
	clicked := u.Clicked(r)
	if clicked {
		u.dragging, u.normal = id, false
	}
	if !focused || !u.Vim || !u.normal {
		e.keys, e.visual, e.visualLines = "", false, false
	}
	if u.dragging == id && u.active() {
		x, y := u.mouseX-inner.X, 0
		if f.Multiline {
			y = min(max(u.mouseY-inner.Y+e.offset, 0), len(lines)-1)
		} else {
			x += e.offset
		}
		shown := *value
		if f.Password {
			shown = mask(*value)
		}
		at := position(shown, lines[min(y, len(lines)-1)], x)
		if f.Password {
			at = unmask(*value, at)
		}
		e.move(at, !clicked)
	}
	if focused {
		submitted = u.editKeys(e, value, lines, f)
		if u.in.text != "" {
			from, to := e.selected(*value)
			e.replace(value, from, to, u.in.text, f)
			u.in.text = ""
		}
		lines = layout()
	}
	if f.Multiline && u.in.wheel != 0 && len(lines) > inner.H && u.reachable(r) {
		e.offset = min(max(e.offset+u.in.wheel, 0), len(lines)-inner.H)
		u.in.wheel = 0
	} else if e.reveal || focused && u.focusMoved {
		e.show(*value, lines, inner, f)
		u.focusMoved = u.focusMoved || focused
	}
	e.reveal, e.filled, e.enter = false, *value != "", f.Submit
	e.escape = focused && u.Vim && !f.plain() && *value != "" && (!u.normal || e.visual || e.keys != "")
	u.drawEdit(e, r, inner, *value, lines, focused, f)
	return *value != before, submitted
}

// show scrolls to the cursor.
func (e *editor) show(value string, lines []row, view Rect, f Field) {
	at, size := rowAt(lines, e.cursor), view.H
	if !f.Multiline {
		at, size = Width(value[:e.cursor]), view.W
	}
	e.offset = max(min(e.offset, at), at-size+1, 0)
}

func mask(s string) string {
	var out strings.Builder
	for range clusters(s) {
		out.WriteByte('*')
	}
	return out.String()
}

func unmask(s string, count int) int {
	at := 0
	for c := range clusters(s) {
		if count--; count < 0 {
			break
		}
		at += len(c.text)
	}
	return at
}

func (u *UI) drawEdit(e *editor, r, inner Rect, value string, lines []row, focused bool, f Field) {
	t := u.Theme
	background := t.Base200
	if background == t.Base100 {
		background = t.Base300
	}
	u.Fill(r, background)
	edge := t.Border()
	if focused {
		edge = t.Primary
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		u.Print(r.X, y, "▎", Style{Color: edge})
	}
	if value == "" {
		u.Within(r, func() {
			for i, line := range u.Wrap(f.Placeholder, Style{Color: t.Faint().Mix(background, 0.3)}, inner.W) {
				if i == 0 || f.Multiline {
					u.PrintLine(inner.X, inner.Y+i, line)
				}
			}
		})
	}
	from, to := e.selected(value)
	if !focused {
		to = from
	}
	draw := func(text string, x, y, at int) {
		for c := range clusters(text) {
			s := Style{Color: t.BaseContent}
			if at >= from && at < to {
				s = Style{Color: t.PrimaryContent, Background: &t.Primary}
			}
			x += u.Print(x, y, c.text, s)
			at += len(c.text)
		}
	}
	cursorX, cursorY := 0, 0
	u.Within(inner, func() {
		if !f.Multiline {
			shown := value
			cursorX = Width(value[:e.cursor])
			if f.Password {
				shown = mask(value)
				cursorX = Width(mask(value[:e.cursor]))
				from, to = 0, 0
			}
			draw(shown, inner.X-e.offset, inner.Y, 0)
			cursorX -= e.offset
			return
		}
		for i := e.offset; i < min(len(lines), e.offset+inner.H); i++ {
			draw(value[lines[i].start:lines[i].end], inner.X, inner.Y+i-e.offset, lines[i].start)
		}
		at := rowAt(lines, e.cursor)
		cursorX, cursorY = min(Width(value[lines[at].start:e.cursor]), inner.W), at-e.offset
	})
	if f.Multiline && len(lines) > inner.H && inner.H > 0 {
		size := max(inner.H*inner.H/len(lines), 1)
		top := e.offset * (inner.H - size) / max(len(lines)-inner.H, 1)
		for y := range inner.H {
			if y >= top && y < top+size {
				u.Print(r.X+r.W-1, r.Y+y, "▐", Style{Color: t.Border()})
			}
		}
	}
	place := Rect{inner.X + cursorX, inner.Y + cursorY, 1, 1}
	if focused {
		u.focusRect = place
	}
	if focused && cursorY >= 0 && cursorY < inner.H && !place.Intersect(u.clip).Empty() && !u.covered(place) {
		style := tcell.CursorStyleDefault
		if u.Vim {
			style = tcell.CursorStyleSteadyBar
			if u.normal && !f.plain() {
				style = tcell.CursorStyleSteadyBlock
			}
		}
		u.screen.SetCursorStyle(style)
		u.screen.ShowCursor(place.X, place.Y)
	}
}

// covered reports whether a popup was over the area in the last frame.
func (u *UI) covered(r Rect) bool {
	for _, a := range u.before {
		if a.layer > u.layer && !a.rect.Intersect(r).Empty() {
			return true
		}
	}
	return false
}

func (u *UI) editKeys(e *editor, value *string, lines []row, f Field) (submitted bool) {
	k := u.in.key
	if k == nil {
		return false
	}
	normal := false
	e.steps, e.leave = 1, false
	if u.Vim && !f.plain() {
		if u.vimKey(e, value, f) {
			u.in.key = nil
			return false
		}
		k, normal = u.in.key, u.normal
	}
	text := *value
	from, to := e.selected(text)
	mod := k.Modifiers()
	shift, word := mod&tcell.ModShift != 0 || e.visual, mod&(tcell.ModCtrl|tcell.ModAlt) != 0
	at := rowAt(lines, e.cursor)
	vertical := func(by int) {
		if e.column < 0 {
			e.column = Width(text[lines[at].start:e.cursor])
		}
		column := e.column
		switch to := at + by; {
		case to < 0:
			e.move(0, shift)
		case to >= len(lines) && normal:
			e.move(position(text, lines[len(lines)-1], column), shift)
		case to >= len(lines):
			e.move(len(text), shift)
		default:
			e.move(position(text, lines[to], column), shift)
		}
		e.column = column
	}
	switch key := k.Key(); {
	case e.leave:
		return false
	case keyName(k) == "ctrl+shift+z":
		e.step(value, &e.redo, &e.undo)
		u.in.key = nil
		return false
	case keyName(k) == "ctrl+shift+a":
		e.anchor, e.cursor, e.typed = 0, len(text), false
		u.in.key = nil
		return false
	case normal && (key == tcell.KeyCtrlU || key == tcell.KeyCtrlW || key == tcell.KeyCtrlK):
		return false
	}
	used := true
	switch key := k.Key(); key {
	case tcell.KeyRune:
		if mod&^tcell.ModShift != 0 {
			return false
		}
		e.replace(value, from, to, k.Str(), f)
	case tcell.KeyEnter:
		switch {
		case f.Submit && mod == 0:
			submitted = true
		case f.Multiline:
			e.replace(value, from, to, "\n", f)
		default:
			return false
		}
	case tcell.KeyBackspace, tcell.KeyCtrlW:
		if from == to {
			if word || key == tcell.KeyCtrlW {
				from = previousWord(text, from)
			} else {
				from = previous(text, from)
			}
		}
		e.replace(value, from, to, "", f)
	case tcell.KeyDelete:
		if from == to {
			if word {
				to = nextWord(text, to)
			} else {
				to = next(text, to)
			}
		}
		e.replace(value, from, to, "", f)
	case tcell.KeyLeft:
		switch {
		case mod&tcell.ModAlt != 0:
			return false
		case !f.Multiline && mod == 0 && from == to && e.cursor == 0:
			return false // goes on to what is next to it
		case word:
			e.move(previousWord(text, e.cursor), shift)
		case from != to && !shift:
			e.move(from, false)
		default:
			e.move(previous(text, e.cursor), shift)
		}
	case tcell.KeyRight:
		switch {
		case mod&tcell.ModAlt != 0:
			return false
		case !f.Multiline && mod == 0 && from == to && e.cursor == len(text):
			return false
		case word:
			e.move(nextWord(text, e.cursor), shift)
		case from != to && !shift:
			e.move(to, false)
		default:
			e.move(next(text, e.cursor), shift)
		}
	case tcell.KeyHome, tcell.KeyEnd:
		target := lines[at].start
		if key == tcell.KeyEnd {
			target = lines[at].end
			// The end of a wrapped row is the start of the next one.
			if at+1 < len(lines) && lines[at+1].start == target {
				target = previous(text, target)
			}
		}
		if word {
			target = 0
			if key == tcell.KeyEnd {
				target = len(text)
			}
		}
		e.move(target, shift)
	case tcell.KeyUp, tcell.KeyDown:
		// At the edge they go on to the next widget.
		atEdge := key == tcell.KeyUp && e.cursor == 0 || key == tcell.KeyDown && e.cursor == len(text)
		if normal && !e.visual {
			atEdge = key == tcell.KeyUp && at == 0 || key == tcell.KeyDown && at == len(lines)-1
		}
		if !f.Multiline || mod&^tcell.ModShift != 0 || atEdge && from == to {
			return false
		}
		if key == tcell.KeyUp {
			vertical(-e.steps)
		} else {
			vertical(e.steps)
		}
	case tcell.KeyCtrlA:
		e.anchor, e.cursor, e.typed = 0, len(text), false
	case tcell.KeyCtrlC, tcell.KeyCtrlX:
		if from == to || f.Password {
			return false
		}
		u.Copy(text[from:to])
		if key == tcell.KeyCtrlX {
			e.replace(value, from, to, "", f)
		}
	case tcell.KeyCtrlU:
		e.replace(value, lines[at].start, max(to, e.cursor), "", f)
	case tcell.KeyCtrlK:
		e.replace(value, e.cursor, max(lines[at].end, e.cursor), "", f)
	case tcell.KeyCtrlZ:
		e.step(value, &e.undo, &e.redo)
	case tcell.KeyCtrlY:
		e.step(value, &e.redo, &e.undo)
	case tcell.KeyCtrlG:
		if !f.Multiline {
			return false
		}
		if edited, err := u.editExternally(text); err == nil && edited != text {
			e.replace(value, 0, len(text), edited, f)
		}
	default:
		used = false
	}
	if used {
		u.in.key = nil
	}
	return submitted
}
