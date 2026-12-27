// Package ui is a small immediate-mode toolkit for the terminal. The app draws
// everything again for each frame, and widgets return what the user did with
// them. State that only matters to a widget, such as its scroll position, is
// kept by its ID.
package ui

import (
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
)

type Rect struct{ X, Y, W, H int }

func (r Rect) Contains(x, y int) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

func (r Rect) Intersect(o Rect) Rect {
	x, y := max(r.X, o.X), max(r.Y, o.Y)
	return Rect{x, y, max(min(r.X+r.W, o.X+o.W)-x, 0), max(min(r.Y+r.H, o.Y+o.H)-y, 0)}
}

func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }

func (r Rect) Inset(x, y int) Rect {
	return Rect{r.X + x, r.Y + y, max(r.W-2*x, 0), max(r.H-2*y, 0)}
}

// input is what happened since the last frame. Widgets clear what they use.
type input struct {
	key     *tcell.EventKey
	text    string // pasted
	clicked bool
	wheel   int
}

type popup struct {
	rect  Rect
	modal bool
	draw  func()
}

type area struct {
	rect  Rect
	layer int
	modal bool
}

type UI struct {
	Theme *Theme
	// SixelCell is the size of a cell in pixels, or zero to draw images with
	// characters.
	SixelCell struct{ W, H int }

	screen tcell.Screen
	width  int
	height int
	clip   Rect
	in     input

	mouseX, mouseY int
	mouseDown      bool
	dragging       string // ID of what the mouse went down on
	pasting        *strings.Builder

	layer  int
	popups []popup // of this frame, still to be drawn
	areas  []area  // where popups are
	before []area  // where they were in the last frame

	focus       string
	focusOrder  []string // of the topmost layer with a popup that blocks others
	focusLayer  int
	focusBefore []string // for each open modal popup, what to go back to
	focusMoved  bool     // so that scroll areas show it
	focusRect   Rect
	again       bool // something only shows in another frame

	scrolls              map[string]*scroll
	editors              map[string]*editor
	open                 map[string]bool // popups of menus and selects
	menuAt               int             // the choice the keyboard is on
	wrapped              map[wrapKey][]Line
	modals, modalsBefore map[string]int // layers of open ones, in this frame and the last
	images               imageDrawer

	jobs chan func()
	quit bool
}

func New(screen tcell.Screen) *UI {
	return &UI{
		Theme: FindTheme("dracula"), screen: screen,
		scrolls: map[string]*scroll{}, editors: map[string]*editor{}, open: map[string]bool{},
		wrapped: map[wrapKey][]Line{}, jobs: make(chan func(), 1000),
	}
}

// Do runs f before the next frame. It may be called from any goroutine, and
// is how work in the background shows its results.
func (u *UI) Do(f func()) { u.jobs <- f }

func (u *UI) Quit() { u.quit = true }

// frames counts the steps of animations.
func (u *UI) frames() int { return int(time.Now().UnixMilli() / 120) }

// Run draws frames as things happen, until Quit.
func (u *UI) Run(draw func()) {
	tick := time.NewTicker(120 * time.Millisecond)
	defer tick.Stop()
	u.Frame(draw)
	for !u.quit {
		select {
		case event, ok := <-u.screen.EventQ():
			if !ok {
				return
			}
			u.Handle(event, draw)
			continue
		case job := <-u.jobs:
			job()
		case <-tick.C:
			if !u.images.animating {
				continue
			}
		}
		// Many can come at once, such as parts of an answer.
		for waiting := true; waiting; {
			select {
			case job := <-u.jobs:
				job()
			default:
				waiting = false
			}
		}
		u.Frame(draw)
	}
}

// Handle passes on an event and draws the result.
func (u *UI) Handle(event tcell.Event, draw func()) {
	u.in = input{}
	switch event := event.(type) {
	case *tcell.EventPaste:
		if event.Start() {
			u.pasting = &strings.Builder{}
			return
		}
		if u.pasting == nil {
			return
		}
		u.in.text = strings.ReplaceAll(strings.ReplaceAll(u.pasting.String(), "\r\n", "\n"), "\r", "\n")
		u.pasting = nil
	case *tcell.EventKey:
		if !event.Pressed() {
			return
		}
		if u.pasting != nil {
			switch event.Key() {
			case tcell.KeyRune:
				u.pasting.WriteString(event.Str())
			case tcell.KeyEnter, tcell.KeyLF:
				u.pasting.WriteString("\n")
			case tcell.KeyTab:
				u.pasting.WriteString("\t")
			}
			return
		}
		u.in.key = event
	case *tcell.EventMouse:
		u.mouseX, u.mouseY = event.Position()
		buttons := event.Buttons()
		down := buttons&tcell.Button1 != 0
		u.in.clicked = down && !u.mouseDown
		if moved := down == u.mouseDown && buttons&(tcell.WheelUp|tcell.WheelDown) == 0 && !down; moved {
			return // nothing reacts to hovering
		}
		u.mouseDown = down
		if !down {
			u.dragging = ""
		}
		if buttons&tcell.WheelUp != 0 {
			u.in.wheel = -3
		}
		if buttons&tcell.WheelDown != 0 {
			u.in.wheel = 3
		}
	case *tcell.EventResize:
		u.images.shown = nil
		u.screen.Sync()
	}
	u.frame(draw)
	// Once more, as the event may have changed something drawn earlier.
	u.in = input{}
	u.Frame(draw)
}

// Frame draws without any new input.
func (u *UI) Frame(draw func()) {
	u.in = input{}
	for range 3 {
		moved := u.focusMoved
		u.frame(draw)
		if moved { // scroll areas have reacted, which only shows now
			u.focusMoved = false
			u.frame(draw)
		}
		// Images and the cursor go by where popups were.
		if !u.focusMoved && !u.again && slices.Equal(u.areas, u.before) {
			break
		}
	}
	u.screen.Show()
	u.images.show(u)
}

func (u *UI) frame(draw func()) {
	u.width, u.height = u.screen.Size()
	u.clip = u.Screen()
	u.before, u.areas = u.areas, nil
	u.popups, u.layer, u.again = nil, 0, false
	u.images.wanted, u.images.animating = nil, false
	u.modals, u.modalsBefore = map[string]int{}, u.modals
	u.focusOrder, u.focusLayer = nil, 0
	for _, a := range u.before {
		if a.modal {
			u.focusLayer = a.layer
		}
	}
	u.screen.HideCursor()
	u.screen.Fill(' ', tcell.StyleDefault.Background(u.Theme.Base100.tcell()).Foreground(u.Theme.BaseContent.tcell()))
	draw()
	for len(u.popups) > 0 {
		p := u.popups[0]
		u.popups = u.popups[1:]
		u.layer++
		u.areas = append(u.areas, area{p.rect, u.layer, p.modal})
		u.clip = u.Screen()
		p.draw()
	}
	u.moveFocus()
}

// moveFocus follows Tab, and popups as they open and close.
func (u *UI) moveFocus() {
	modals, layer := 0, 0
	for _, a := range u.areas {
		if a.modal {
			modals, layer = modals+1, a.layer
		}
	}
	for len(u.focusBefore) > modals {
		last := len(u.focusBefore) - 1
		u.focus, u.focusBefore = u.focusBefore[last], u.focusBefore[:last]
	}
	for len(u.focusBefore) < modals {
		u.focusBefore = append(u.focusBefore, u.focus)
		u.focus = ""
	}
	if modals > 0 && u.focus == "" && layer == u.focusLayer && len(u.focusOrder) > 0 {
		u.focus = u.focusOrder[0]
	}
	key := u.in.key
	if key == nil || len(u.focusOrder) == 0 {
		return
	}
	step := 0
	switch {
	case key.Key() == tcell.KeyBacktab, key.Key() == tcell.KeyTab && key.Modifiers()&tcell.ModShift != 0:
		step = -1
	case key.Key() == tcell.KeyTab && key.Modifiers() == 0:
		step = 1
	default:
		return
	}
	u.in.key = nil
	i := slices.Index(u.focusOrder, u.focus)
	if i < 0 && step < 0 {
		i = 0
	}
	u.Focus(u.focusOrder[(i+step+len(u.focusOrder))%len(u.focusOrder)])
}

func (u *UI) Screen() Rect { return Rect{0, 0, u.width, u.height} }

// Focus moves the keyboard to a widget.
func (u *UI) Focus(id string) { u.focus, u.focusMoved = id, true }

func (u *UI) Focused(id string) bool { return u.focus == id }

// Typing reports whether a text field has the keyboard.
func (u *UI) Typing() bool {
	return u.editors[u.focus] != nil && slices.Contains(u.focusOrder, u.focus)
}

// active reports whether the current layer gets input at all.
func (u *UI) active() bool { return u.layer >= u.focusLayer }

// reachable reports whether the mouse is on this layer's part of the area.
func (u *UI) reachable(r Rect) bool {
	if !u.active() || !r.Intersect(u.clip).Contains(u.mouseX, u.mouseY) {
		return false
	}
	for _, a := range u.before {
		if a.layer > u.layer && a.rect.Contains(u.mouseX, u.mouseY) {
			return false
		}
	}
	return true
}

// Clicked reports whether an area was just clicked.
func (u *UI) Clicked(r Rect) bool {
	if !u.in.clicked || !u.reachable(r) {
		return false
	}
	u.in.clicked = false
	return true
}

// Key reports whether a key was just pressed that no widget has used. Letters
// are given as themselves.
func (u *UI) Key(key tcell.Key, mod tcell.ModMask) bool {
	k := u.in.key
	if k == nil || !u.active() || k.Key() != key || k.Modifiers() != mod {
		return false
	}
	u.in.key = nil
	return true
}

func (u *UI) Rune(r string, mod tcell.ModMask) bool {
	k := u.in.key
	if k == nil || !u.active() || k.Key() != tcell.KeyRune || k.Str() != r || k.Modifiers()&^tcell.ModShift != mod {
		return false
	}
	u.in.key = nil
	return true
}

// focusable makes a widget reachable with Tab. It returns whether it has the
// keyboard.
func (u *UI) focusable(id string, r Rect) bool {
	if !u.active() {
		return false
	}
	u.focusOrder = append(u.focusOrder, id)
	if u.in.clicked && u.reachable(r) {
		u.focus = id
	}
	if u.focus != id {
		return false
	}
	u.focusRect = r
	return true
}

// Popup draws something above everything else at the end of the frame. While a
// modal one is there, nothing below it gets input.
func (u *UI) Popup(r Rect, modal bool, draw func()) {
	u.popups = append(u.popups, popup{r, modal, draw})
}

func (u *UI) style(s Style, x, y int) tcell.Style {
	out := tcell.StyleDefault.Foreground(s.Color.tcell()).Bold(s.Bold).Italic(s.Italic).StrikeThrough(s.Strike)
	if s.Underline {
		out = out.Underline(true)
	}
	if s.Background != nil {
		return out.Background(s.Background.tcell())
	}
	_, below, _ := u.screen.Get(x, y)
	return out.Background(below.GetBackground())
}

// Print writes one line of text, as far as it's visible. It returns its width.
func (u *UI) Print(x, y int, text string, s Style) int {
	start := x
	visible := y >= u.clip.Y && y < u.clip.Y+u.clip.H
	for c := range clusters(text) {
		if visible && x >= u.clip.X && x+c.width <= u.clip.X+u.clip.W && c.width > 0 {
			u.screen.Put(x, y, c.text, u.style(s, x, y))
		}
		x += c.width
	}
	return x - start
}

// Fill colors an area.
func (u *UI) Fill(r Rect, c Color) {
	r = r.Intersect(u.clip)
	u.screen.FillArea(r.X, r.Y, r.W, r.H, ' ', tcell.StyleDefault.Background(c.tcell()).Foreground(u.Theme.BaseContent.tcell()))
}

// Box fills an area and draws a border in it.
func (u *UI) Box(r Rect, fill, border Color) {
	u.Fill(r, fill)
	if r.W < 2 || r.H < 2 {
		return
	}
	s := Style{Color: border}
	line := strings.Repeat("─", r.W-2)
	u.Print(r.X, r.Y, "╭"+line+"╮", s)
	u.Print(r.X, r.Y+r.H-1, "╰"+line+"╯", s)
	for y := r.Y + 1; y < r.Y+r.H-1; y++ {
		u.Print(r.X, y, "│", s)
		u.Print(r.X+r.W-1, y, "│", s)
	}
}

// Within draws with everything outside of the area cut off.
func (u *UI) Within(r Rect, draw func()) {
	clip := u.clip
	u.clip = clip.Intersect(r)
	draw()
	u.clip = clip
}

// Copy puts text in the clipboard of the terminal.
func (u *UI) Copy(text string) { u.screen.SetClipboard([]byte(text)) }

type wrapKey struct {
	text  string
	style Style
	width int
}

func (u *UI) wrap(text string, s Style, width int) []Line {
	key := wrapKey{text, s, width}
	lines, ok := u.wrapped[key]
	if !ok {
		if len(u.wrapped) > 5000 {
			clear(u.wrapped)
		}
		lines = Wrap([]Span{{text, s}}, width)
		u.wrapped[key] = lines
	}
	return lines
}

func (u *UI) PrintLine(x, y int, line Line) {
	for _, span := range line {
		x += u.Print(x, y, span.Text, span.Style)
	}
}
