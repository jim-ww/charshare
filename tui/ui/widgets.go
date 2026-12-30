package ui

import (
	"math"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v3"
)

// Column places things below each other.
type Column struct {
	*UI
	X, Y, W int
}

func (u *UI) Column(r Rect) *Column { return &Column{u, r.X, r.Y, r.W} }

// Row takes the next rows.
func (c *Column) Row(height int) Rect {
	r := Rect{c.X, c.Y, c.W, height}
	c.Y += height
	return r
}

// Line separates what is above from what is below.
func (c *Column) Line() {
	c.Print(c.X, c.Y, strings.Repeat("─", max(c.W, 0)), Style{Color: c.Theme.Base300})
	c.Y++
}

func (c *Column) Gap(height int) { c.Y += height }

// Text writes wrapped text.
func (c *Column) Text(text string, s Style) {
	for _, line := range c.Wrap(text, s, c.W) {
		c.PrintLine(c.X, c.Y, line)
		c.Y++
	}
}

func (c *Column) Label(text string) { c.Text(text, Style{Color: c.Theme.BaseContent}) }
func (c *Column) Faint(text string) { c.Text(text, Style{Color: c.Theme.Faint()}) }

func (c *Column) Heading(text string) {
	c.Text(text, Style{Color: c.Theme.BaseContent, Bold: true})
}

func (c *Column) Error(text string) {
	if text != "" {
		c.Text(text, Style{Color: c.Theme.Readable(c.Theme.Error, c.Theme.Base100)})
	}
}

// Flow places things next to each other, continuing on a new row where they
// don't fit.
type Flow struct {
	c     *Column
	x     int
	h     int
	Space int
}

func (c *Column) Flow() *Flow { return &Flow{c: c, x: c.X, Space: 1} }

func (f *Flow) Next(w, h int) Rect {
	if f.x > f.c.X && f.x+w > f.c.X+f.c.W {
		f.End()
	}
	r := Rect{f.x, f.c.Y, min(w, f.c.W), h}
	f.x += w + f.Space
	f.h = max(f.h, h)
	return r
}

// End continues below.
func (f *Flow) End() {
	f.c.Y += f.h
	f.x, f.h = f.c.X, 0
}

func (f *Flow) Button(id, label string, look Look) bool {
	return f.c.Button(id, f.Next(ButtonWidth(label), 1), label, look)
}

func (f *Flow) Badge(text string, color, background Color) {
	text = OneLine(text)
	r := f.Next(Width(text)+2, 1)
	f.c.Fill(r, background)
	f.c.Print(r.X+1, r.Y, Truncate(text, r.W-2), Style{Color: color})
}

// Look is what a button is for.
type Look int

const (
	Plain Look = iota
	Primary
	Ghost // without a background
	Danger
	Disabled
	Selected
)

func ButtonWidth(label string) int { return Width(label) + 2 }

// pressed reports a click, or Enter or Space with the keyboard on it.
func (u *UI) pressed(id string, r Rect) (focused, pressed bool) {
	focused = !u.mouseOnly && u.focusable(id, r)
	if u.Clicked(r) {
		return focused, true
	}
	if u.pressing == id && u.active() {
		u.pressing, u.again = "", true
		return focused, true
	}
	return focused, focused && (u.Key(tcell.KeyEnter, 0) || u.Rune(" ", 0))
}

// Pressable makes an area work like a button. The caller draws it.
func (u *UI) Pressable(id string, r Rect) (focused, pressed bool) { return u.pressed(id, r) }

// Button returns whether it was pressed.
func (u *UI) Button(id string, r Rect, label string, look Look) bool {
	t := u.Theme
	color, background := t.BaseContent, t.Base300
	switch look {
	case Primary:
		color, background = t.PrimaryContent, t.Primary
	case Danger:
		color, background = t.ErrorContent, t.Error
	case Selected:
		color, background = t.Primary, t.Base300
	case Ghost:
		_, below, _ := u.screen.Get(max(r.X, 0), max(r.Y, 0))
		red, green, blue := below.GetBackground().RGB()
		background = Color{uint8(red), uint8(green), uint8(blue)}
	case Disabled:
		color = t.Border()
	}
	var focused, pressed bool
	if look != Disabled {
		focused, pressed = u.pressed(id, r)
	}
	s := Style{Color: color, Bold: look == Primary || look == Selected}
	if focused {
		// Not in the color of any look, as that would seem to have the keyboard.
		s.Color, background, s.Bold = t.Base100, t.BaseContent, true
	}
	u.Fill(r, background)
	label = Truncate(OneLine(label), r.W)
	if focused && ButtonWidth(label) <= r.W {
		label = "[" + label + "]"
	}
	u.Print(r.X+max(r.W-Width(label), 0)/2, r.Y+r.H/2, label, s)
	return pressed
}

// MouseButton is a small extra that the keyboard skips. It needs a shortcut
// that uses Press.
func (u *UI) MouseButton(id string, r Rect, label string, color Color) bool {
	pressed := u.Clicked(r)
	if u.pressing == id && u.active() {
		u.pressing, u.again, pressed = "", true, true
	}
	u.Print(r.X+max(r.W-Width(label), 0)/2, r.Y, Truncate(label, r.W), Style{Color: color})
	return pressed
}

// Checkbox returns whether it was changed.
func (c *Column) Checkbox(id, label string, value *bool) bool {
	focused, pressed := c.pressed(id, Rect{c.X, c.Y, c.W, len(c.Wrap(label, Style{Color: c.Theme.BaseContent}, c.W-4))})
	if pressed {
		*value = !*value
	}
	mark := Style{Color: c.Theme.BaseContent}
	if *value {
		mark = Style{Color: c.Theme.Primary, Bold: true}
	}
	if focused {
		mark = Style{Color: c.Theme.Base100, Background: &c.Theme.Primary}
	}
	c.checkbox(label, *value, mark, Style{Color: c.Theme.BaseContent})
	return pressed
}

// Radio returns whether it was picked.
func (c *Column) Radio(id, label string, selected bool) bool {
	focused, pressed := c.pressed(id, Rect{c.X, c.Y, c.W, len(c.Wrap(label, Style{Color: c.Theme.BaseContent}, c.W-4))})
	box, mark := "( )", Style{Color: c.Theme.BaseContent}
	if selected {
		box, mark = "(●)", Style{Color: c.Theme.Primary, Bold: true}
	}
	if focused {
		mark = Style{Color: c.Theme.Base100, Background: &c.Theme.Primary}
	}
	c.marked(box, label, mark, Style{Color: c.Theme.BaseContent})
	return pressed && !selected
}

// Collapse is a heading that shows or hides what is drawn below it. It starts
// closed, or open with start.
func (c *Column) Collapse(id, label string, start bool, draw func(*Column)) {
	open, known := c.open[id]
	if !known {
		open = start
	}
	r := c.Row(1)
	focused, pressed := c.pressed(id, r)
	if pressed {
		open = !open
		c.open[id] = open
	}
	arrow := "▸ "
	if open {
		arrow = "▾ "
	}
	s := Style{Color: c.Theme.BaseContent, Bold: true}
	c.Fill(r, c.Theme.Base200)
	if focused {
		s.Color = c.Theme.PrimaryContent
		c.Fill(r, c.Theme.Primary)
	}
	c.Print(r.X+1, r.Y, arrow+Truncate(OneLine(label), r.W-4), s)
	if open {
		inside := &Column{c.UI, c.X + 2, c.Y, max(c.W-3, 1)}
		draw(inside)
		c.Y = inside.Y
	}
}

// Slider returns whether the value was changed.
func (u *UI) Slider(id string, r Rect, value *float64, from, to, step float64) bool {
	before := *value
	focused := u.focusable(id, r)
	if u.Clicked(r) {
		u.dragging = id
	}
	if u.dragging == id && u.active() {
		part := float64(u.mouseX-r.X) / float64(max(r.W-1, 1))
		*value = from + math.Round(part*(to-from)/step)*step
	}
	if focused {
		switch {
		case u.Key(tcell.KeyLeft, 0):
			*value -= step
		case u.Key(tcell.KeyRight, 0):
			*value += step
		case u.Key(tcell.KeyHome, 0):
			*value = from
		case u.Key(tcell.KeyEnd, 0):
			*value = to
		}
	}
	*value = min(max(*value, from), to)
	knob := r.X + int(math.Round((*value-from)/(to-from)*float64(r.W-1)))
	for x := r.X; x < r.X+r.W; x++ {
		color := u.Theme.Border()
		if x < knob {
			color = u.Theme.Primary
		}
		u.Print(x, r.Y, "━", Style{Color: color})
	}
	s := Style{Color: u.Theme.Primary, Bold: true}
	if focused {
		s.Color = u.Theme.BaseContent
	}
	u.Print(knob, r.Y, "●", s)
	return *value != before
}

func (c *Column) DisabledCheckbox(label string, value bool) {
	s := Style{Color: c.Theme.Border()}
	c.checkbox(label, value, s, s)
}

func (c *Column) checkbox(label string, value bool, mark, text Style) {
	box := "[ ]"
	if value {
		box = "[✓]"
	}
	c.marked(box, label, mark, text)
}

func (c *Column) marked(box, label string, mark, text Style) {
	c.Print(c.X, c.Y, box, mark)
	for _, line := range c.Wrap(label, text, c.W-4) {
		c.PrintLine(c.X+4, c.Y, line)
		c.Y++
	}
}

// Tabs returns the index of the tab to show.
func (c *Column) Tabs(id string, labels []string, selected int) int {
	flow := c.Flow()
	for i, label := range labels {
		look := Ghost
		if i == selected {
			look = Selected
		}
		if flow.Button(id+"/"+label, label, look) {
			selected = i
		}
	}
	flow.End()
	return selected
}

type scroll struct {
	offset int
	height int // of the content in the last frame
	view   int
	// atEnd is whether the user was at the end, to stay there as it grows.
	atEnd  bool
	moving int // for ScrollBy
}

// ScrollToEnd goes to the end of an area in the next frame.
func (u *UI) ScrollToEnd(id string) {
	if s := u.scrolls[id]; s != nil {
		s.atEnd = true
	}
}

// ScrollBy moves an area in the next frame.
func (u *UI) ScrollBy(id string, rows int) {
	if s := u.scrolls[id]; s != nil {
		s.moving += rows
	}
}

// ScrollOffset is how many rows are above what can be seen.
func (u *UI) ScrollOffset(id string) int {
	if s := u.scrolls[id]; s != nil {
		return s.offset
	}
	return 0
}

// Reveal makes the scroll area that is being drawn show a part of it.
func (u *UI) Reveal(r Rect) { u.reveal = &r }

// ScrollToStart also applies to areas that weren't drawn yet.
func (u *UI) ScrollToStart(id string) { delete(u.scrolls, id) }

// ScrolledToEnd reports whether there is nothing more below.
func (u *UI) ScrolledToEnd(id string) bool {
	s := u.scrolls[id]
	return s != nil && s.offset >= s.height-s.view
}

// ScrollHeight is how high the content of an area was in the last frame, or 0.
func (u *UI) ScrollHeight(id string) int {
	if s := u.scrolls[id]; s != nil {
		return s.height
	}
	return 0
}

// Scroll draws a column that may be higher than the area. With follow, it
// starts at the end and stays there as the content grows.
func (u *UI) Scroll(id string, r Rect, follow bool, draw func(*Column)) {
	s := u.scrolls[id]
	if s == nil {
		s = &scroll{atEnd: follow}
		u.scrolls[id] = s
	}
	bottom := max(s.height-r.H, 0)
	if s.atEnd && (follow || s.offset > bottom) {
		s.offset = bottom
	}
	s.offset = min(s.offset, bottom)
	inside := u.layer
	focusBefore := u.focusRect
	drawn, height := s.offset, s.height
	column := &Column{u, r.X, r.Y - s.offset, max(r.W-1, 1)}
	first := len(u.focusOrder)
	outer := u.scrolling
	u.scrolling = id
	u.Within(r, func() { draw(column) })
	u.scrolling = outer
	hasFocus := slices.Contains(u.focusOrder[min(first, len(u.focusOrder)):], u.focus)
	s.height, s.view = column.Y-(r.Y-s.offset), r.H
	bottom = max(s.height-r.H, 0)

	move := s.moving
	s.moving = 0
	if inside == u.layer && u.in.wheel != 0 && u.reachable(r) && bottom > 0 {
		move, u.in.wheel = u.in.wheel, 0
	}
	free := !u.Typing() || hasFocus
	if key := u.in.key; hasFocus && key != nil && key.Modifiers() == 0 && u.inGroup == "" {
		// The keyboard goes along to the start or end.
		to := u.focus
		switch key.Key() {
		case tcell.KeyHome:
			to = u.focusOrder[first]
		case tcell.KeyEnd:
			to = u.focusOrder[len(u.focusOrder)-1]
		}
		u.again = u.again || to != u.focus
		u.focus = to
	}
	if hasFocus || id == u.mainScroll || u.mainScroll == "" && free {
		switch {
		case bottom == 0:
		case u.Key(tcell.KeyPgUp, 0):
			move = -max(r.H-2, 1)
		case u.Key(tcell.KeyPgDn, 0):
			move = max(r.H-2, 1)
		case u.Key(tcell.KeyCtrlU, tcell.ModCtrl):
			move = -max(r.H/2, 1)
		case u.Key(tcell.KeyCtrlD, tcell.ModCtrl):
			move = max(r.H/2, 1)
		case free && u.inGroup == "" && u.Key(tcell.KeyHome, 0):
			move = -s.height
		case free && u.inGroup == "" && u.Key(tcell.KeyEnd, 0):
			move = s.height
		// Text that is followed is there to be read, not to move through.
		case follow && u.focus == "" && u.Key(tcell.KeyUp, 0):
			move = -3
		case follow && u.focus == "" && u.Key(tcell.KeyDown, 0):
			move = 3
		}
	}
	if hasFocus && u.focusMoved && u.focusRect != focusBefore {
		// All of a text field, unless only the cursor's part fits.
		u.reveal = &u.focusRect
		if whole := u.focusRects[slices.Index(u.focusOrder, u.focus)]; whole.H < r.H {
			u.reveal = &whole
		}
	}
	if u.reveal != nil {
		if top := u.reveal.Y - r.Y; top < 0 || u.reveal.H >= r.H {
			move = top
		} else if below := top + u.reveal.H - r.H; below > 0 {
			move = below + 1
		}
		u.reveal = nil
	}
	s.offset = min(max(s.offset+move, 0), bottom)
	if move != 0 || !follow {
		s.atEnd = s.offset >= bottom && follow
	} else if s.offset >= bottom {
		s.atEnd = true
	}
	if s.atEnd {
		s.offset = bottom
	}
	if bottom > 0 && r.H > 0 {
		u.scrollbar(id, r, s, bottom)
	}
	// Popups may be as high as what is in them.
	u.again = u.again || s.offset != drawn || !follow && s.height != height
}

func (u *UI) scrollbar(id string, r Rect, s *scroll, bottom int) {
	track := Rect{r.X + r.W - 1, r.Y, 1, r.H}
	if u.Clicked(track) {
		u.dragging = id
	}
	if u.dragging == id && u.active() {
		s.offset = min(max((u.mouseY-r.Y)*bottom/max(r.H-1, 1), 0), bottom)
		s.atEnd = s.offset == bottom
	}
	size := max(r.H*r.H/s.height, 1)
	top := r.Y + s.offset*(r.H-size)/bottom
	for y := r.Y; y < r.Y+r.H; y++ {
		color := u.Theme.Base300
		if y >= top && y < top+size {
			color = u.Theme.Border()
		}
		u.Print(track.X, y, "▐", Style{Color: color})
	}
}

// InModal reports whether something covers the page and takes all keys.
func (u *UI) InModal() bool { return len(u.modalsBefore) > 0 }

// ModalRect is where Modal draws a box.
func (u *UI) ModalRect(width, height int) Rect {
	room := max(u.height-u.Below, 0)
	r := Rect{W: min(width, u.width), H: min(height, room)}
	r.X, r.Y = (u.width-r.W)/2, min((u.height-r.H)/2, room-r.H)
	return r
}

// Modal draws a box in the middle of the screen. It returns whether the user
// wants to close it, with Escape or a click outside.
func (u *UI) Modal(id string, width, height int, draw func(*Column)) (closed bool) {
	r := u.ModalRect(width, height)
	layer, wasOpen := u.modalsBefore[id]
	// Notices don't keep it from closing, but aren't outside either.
	above := u.menuWasOpen || slices.ContainsFunc(u.before, func(a area) bool { return a.modal && a.layer > layer })
	if wasOpen && !above {
		outside := u.in.clicked && !r.Contains(u.mouseX, u.mouseY) &&
			!slices.ContainsFunc(u.before, func(a area) bool { return a.layer > layer && a.rect.Contains(u.mouseX, u.mouseY) })
		field := u.editors[u.focus]
		escape := u.in.key != nil && u.in.key.Key() == tcell.KeyEscape && (field == nil || !field.escape)
		if closed = outside || escape; closed {
			u.in = input{}
		}
	}
	u.Popup(r, true, func() {
		u.modals[id] = u.layer
		u.Box(r, u.Theme.Base100, u.Theme.Border())
		u.Scroll(id+"/scroll", r.Inset(2, 1), false, draw)
	})
	return closed
}

// Item is a choice in a menu.
type Item struct {
	Label    string
	Selected bool
	Do       func()
}

// Menu is a button that opens a list of choices.
func (u *UI) Menu(id string, r Rect, label string, look Look, items []Item) {
	if u.open[id] {
		u.menu(id, r, items)
	}
	if u.Button(id, r, label, look) {
		u.open[id] = true
		u.menuAt = 0
		for i, item := range items {
			if item.Selected {
				u.menuAt = i
			}
		}
	}
}

func (u *UI) menu(id string, button Rect, items []Item) {
	width := button.W
	for _, item := range items {
		width = max(width, Width(item.Label)+5)
	}
	r := Rect{button.X, button.Y + button.H, min(width, u.width), len(items) + 2}
	if below := u.height - r.Y; r.H > below {
		if above := button.Y; above > below {
			r.H = min(r.H, above)
			r.Y = button.Y - r.H
		} else {
			r.H = below
		}
	}
	r.X = max(min(r.X, u.width-r.W), 0)
	u.menuOpen = u.menuOpen || u.active()
	key := u.menuKey
	if key != nil && u.active() {
		u.menuKey = nil
		pressed := key.Key()
		if pressed == tcell.KeyRune && key.Str() == " " {
			pressed = tcell.KeyEnter
		}
		switch pressed {
		case tcell.KeyUp:
			u.menuAt = (u.menuAt + len(items) - 1) % len(items)
		case tcell.KeyDown:
			u.menuAt = (u.menuAt + 1) % len(items)
		case tcell.KeyEnter:
			delete(u.open, id)
			items[u.menuAt].Do()
			return
		case tcell.KeyRune: // go to the next one starting with it
			for i := range items {
				next := (u.menuAt + 1 + i) % len(items)
				if strings.HasPrefix(strings.ToLower(items[next].Label), strings.ToLower(key.Str())) {
					u.menuAt = next
					break
				}
			}
		default:
			delete(u.open, id)
		}
	}
	if u.in.clicked && !r.Contains(u.mouseX, u.mouseY) {
		delete(u.open, id)
		u.in.clicked = !button.Contains(u.mouseX, u.mouseY) // or it would open again
		return
	}
	u.Popup(r, false, func() {
		u.Box(r, u.Theme.Base200, u.Theme.Border())
		view := r.Inset(1, 1)
		s := u.scrolls[id]
		if s == nil {
			s = &scroll{}
			u.scrolls[id] = s
		}
		s.offset = max(min(s.offset, u.menuAt), u.menuAt-view.H+1)
		if u.in.wheel != 0 && u.reachable(r) {
			u.menuAt = min(max(u.menuAt+u.in.wheel, 0), len(items)-1)
			u.in.wheel = 0
		}
		for i := s.offset; i < min(len(items), s.offset+view.H); i++ {
			row := Rect{view.X, view.Y + i - s.offset, view.W, 1}
			style := Style{Color: u.Theme.BaseContent}
			if i == u.menuAt {
				u.Fill(row, u.Theme.Primary)
				style.Color = u.Theme.PrimaryContent
			}
			mark := "  "
			if items[i].Selected {
				mark = "✓ "
			}
			u.Print(row.X, row.Y, mark+Truncate(OneLine(items[i].Label), row.W-2), style)
			if u.Clicked(row) {
				delete(u.open, id)
				items[i].Do()
			}
		}
	})
}

// Select lets the user choose one of the options. It calls choose with the
// index.
func (u *UI) Select(id string, r Rect, options []string, selected int, choose func(int)) {
	label := ""
	if selected >= 0 && selected < len(options) {
		label = options[selected]
	}
	items := make([]Item, len(options))
	for i, option := range options {
		items[i] = Item{option, i == selected, func() { choose(i) }}
	}
	label = Truncate(OneLine(label), r.W-4)
	u.Menu(id, r, " "+label+strings.Repeat(" ", max(r.W-Width(label)-3, 0))+"▾ ", Plain, items)
}

// SelectWidth is enough for all options.
func SelectWidth(options []string) int {
	width := 0
	for _, option := range options {
		width = max(width, Width(option))
	}
	return width + 4
}

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
