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

	// Vim adds normal and visual mode to text fields.
	Vim bool
	// MovingBlocks draws images with characters while they move.
	MovingBlocks bool
	// Below is how many rows at the end of the screen dialogs don't cover.
	Below int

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

	menuKey     *tcell.EventKey // for the open menu
	menuOpen    bool            // in this frame
	menuWasOpen bool            // in the last one
	mouseOnly   bool            // the widgets being drawn
	drawnBefore []string        // the focusOrder of the last frame
	reveal      *Rect
	normal      bool // mode of text fields, with Vim
	prefix      bool // the last key was g
	register    register
	inGroup     string // the group with the keyboard in the last frame
	pressing    string // the button that Press is about
	home        string // where the keyboard goes first
	mainScroll  string // the area that keys scroll from anywhere
	focus       string
	focusOrder  []string // of the topmost layer with a popup that blocks others
	focusRects  []Rect
	focusScroll []string          // the scroll area that each is in, or ""
	scrolling   string            // the scroll area being drawn
	focusGroups []string          // what Tab treats as one, or "" for a widget of its own
	group       string            // being drawn
	groupStart  map[string]string // where Tab enters a group the first time
	groupFocus  map[string]string // what had the keyboard last in each group
	autoFocus   bool              // the keyboard is at home until the user does something
	focusLayer  int
	focusBefore []string // for each open modal popup, what to go back to
	focusMoved  bool     // so that scroll areas show it
	focusRect   Rect
	again       bool   // something only shows in another frame
	tip         string // of the widget with the keyboard

	scrolls              map[string]*scroll
	editors              map[string]*editor
	open                 map[string]bool // popups of menus and selects
	menuAt               int             // the choice the keyboard is on
	wrapped              map[wrapKey][]Line
	rowsOf               map[rowsKey][]row
	modals, modalsBefore map[string]int // layers of open ones, in this frame and the last
	images               imageDrawer

	jobs    chan func()
	held    *hold
	waiting []tcell.Event // for held to end
	quit    bool
}

func New(screen tcell.Screen) *UI {
	return &UI{
		Theme: FindTheme("dracula"), screen: screen,
		groupFocus: map[string]string{}, scrolls: map[string]*scroll{}, editors: map[string]*editor{}, open: map[string]bool{},
		wrapped: map[wrapKey][]Line{}, rowsOf: map[rowsKey][]row{}, jobs: make(chan func(), 1000),
	}
}

// Do runs f before the next frame. It may be called from any goroutine, and
// is how work in the background shows its results.
func (u *UI) Do(f func()) { u.jobs <- f }

// Hold keeps the last frame on the screen, for something that is about to be
// ready. Input waits for it, so that it isn't lost. Both end when release is
// called, or after the given times.
func (u *UI) Hold(frame, input time.Duration) (release func()) {
	h := &hold{frame: true}
	u.held = h
	end := func() {
		if u.held == h {
			u.held = nil
		}
	}
	time.AfterFunc(frame, func() { u.Do(func() { h.frame = false }) })
	time.AfterFunc(input, func() { u.Do(end) })
	return end
}

type hold struct{ frame bool }

func (u *UI) holdsFrame() bool { return u.held != nil && u.held.frame }

func (u *UI) Quit() { u.quit = true }

// Quitting reports whether this was the last frame.
func (u *UI) Quitting() bool { return u.quit }

// frames counts the steps of animations.
func (u *UI) frames() int { return int(time.Now().UnixMilli() / 120) }

// Discard ignores all functions given to Do from now on. It's for after Run.
func (u *UI) Discard() {
	go func() {
		for range u.jobs {
		}
	}()
}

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
		u.catchUp(draw)
	}
}

// Handle passes on an event and draws the result.
func (u *UI) Handle(event tcell.Event, draw func()) {
	if _, resized := event.(*tcell.EventResize); !resized && (u.held != nil || len(u.waiting) > 0) {
		u.waiting = append(u.waiting, event)
		return
	}
	u.handle(event, draw)
}

// catchUp passes on what has waited, until something holds it again.
func (u *UI) catchUp(draw func()) {
	for u.held == nil && len(u.waiting) > 0 {
		event := u.waiting[0]
		u.waiting = u.waiting[1:]
		u.handle(event, draw)
	}
}

func (u *UI) handle(event tcell.Event, draw func()) {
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
		if event.Key() == tcell.KeyRune && event.Str() == "m" && event.Modifiers() == tcell.ModCtrl|tcell.ModAlt {
			// Most terminals send the same for Alt+Enter, which is what it's
			// more likely to be.
			event = tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModAlt)
		}
		if u.in.key = u.translate(event); u.in.key == nil {
			return
		}
		u.autoFocus = false
	case *tcell.EventMouse:
		u.mouseX, u.mouseY = event.Position()
		buttons := event.Buttons()
		down := buttons&tcell.Button1 != 0
		u.in.clicked = down && !u.mouseDown
		u.autoFocus = u.autoFocus && !down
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
	if u.holdsFrame() {
		return
	}
	// Once more, as the event may have changed something drawn earlier.
	u.in = input{}
	u.Frame(draw)
}

// Frame draws without any new input.
func (u *UI) Frame(draw func()) {
	u.in = input{}
	if u.holdsFrame() {
		return
	}
	for range 3 {
		moved := u.focusMoved
		u.frame(draw)
		if u.holdsFrame() {
			return
		}
		if moved { // scroll areas have reacted, which only shows now
			u.focusMoved = false
			u.frame(draw)
		}
		// Images and the cursor go by where popups were.
		if !u.focusMoved && !u.again && slices.Equal(u.areas, u.before) {
			break
		}
	}
	if u.images.wait() {
		u.frame(draw)
	}
	u.pressing = ""
	u.showFrame()
}

func (u *UI) frame(draw func()) {
	u.width, u.height = u.screen.Size()
	u.clip = u.Screen()
	u.before, u.areas = u.areas, nil
	u.popups, u.layer, u.again = nil, 0, false
	u.menuWasOpen, u.menuOpen, u.mouseOnly, u.reveal = u.menuOpen, false, false, nil
	if u.menuKey = nil; u.menuWasOpen { // so that nothing drawn before the menu uses it
		u.menuKey, u.in.key = u.in.key, nil
	}
	u.images.wanted, u.images.animating = nil, false
	u.images.pending, u.images.drawn = nil, map[*Picture]bool{}
	u.images.since, u.images.sinceBefore = map[spot]time.Time{}, u.images.since
	u.modals, u.modalsBefore = map[string]int{}, u.modals
	u.focusGroups, u.group, u.groupStart = nil, "", map[string]string{}
	u.drawnBefore = u.focusOrder
	u.focusScroll, u.scrolling = nil, ""
	u.focusOrder, u.focusRects, u.focusLayer, u.tip, u.home, u.mainScroll = nil, nil, 0, "", "", ""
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
		u.clip, u.group, u.scrolling = u.Screen(), "", ""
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
		u.focus, u.focusBefore, u.normal = u.focusBefore[last], u.focusBefore[:last], false
	}
	for len(u.focusBefore) < modals {
		u.focusBefore = append(u.focusBefore, u.focus)
		u.focus = ""
	}
	if modals > 0 && u.focus == "" && layer == u.focusLayer && len(u.focusOrder) > 0 {
		u.focus = u.focusOrder[0]
		if u.Reachable(u.home) {
			u.focus = u.home
		}
	}
	if u.autoFocus && u.focus != u.home && u.Reachable(u.home) {
		u.focus, u.again = u.home, true // without scrolling there
	}
	u.inGroup = ""
	if i := slices.Index(u.focusOrder, u.focus); i >= 0 && u.focusGroups[i] != "" {
		u.inGroup = u.focusGroups[i]
		u.groupFocus[u.inGroup] = u.focus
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
	case (key.Key() == tcell.KeyHome || key.Key() == tcell.KeyEnd) && u.inGroup != "":
		u.in.key = nil
		at := slices.Index(u.focusGroups, u.inGroup)
		for i, group := range u.focusGroups {
			if key.Key() == tcell.KeyEnd && group == u.inGroup {
				at = i
			}
		}
		u.Focus(u.focusOrder[at])
		return
	default:
		u.moveFocusTowards(key)
		return
	}
	u.in.key = nil
	u.Focus(u.nextStop(step))
}

// nextStop is what Tab goes to: another widget, or where the keyboard was
// last in another group.
func (u *UI) nextStop(step int) string {
	i, n := slices.Index(u.focusOrder, u.focus), len(u.focusOrder)
	if i < 0 {
		if u.Reachable(u.home) {
			return u.home
		}
		if step < 0 {
			i = 0
		}
	}
	group := ""
	if i >= 0 {
		group = u.focusGroups[i]
	}
	for range n {
		i = (i + step + n) % n
		if g := u.focusGroups[i]; g == "" || g != group {
			break
		}
	}
	group = u.focusGroups[i]
	if group == "" {
		return u.focusOrder[i]
	}
	for _, id := range []string{u.groupStart[group], u.groupFocus[group]} {
		if at := slices.Index(u.focusOrder, id); at >= 0 && u.focusGroups[at] == group {
			return id
		}
	}
	return u.focusOrder[slices.Index(u.focusGroups, group)]
}

// StartGroup sets where the keyboard enters a group. Otherwise Tab goes to
// where it was last, and arrow keys to what is closest.
func (u *UI) StartGroup(group, id string) { u.groupStart[group] = id }

// NextGroup does what Tab does.
func (u *UI) NextGroup() {
	if len(u.focusOrder) > 0 {
		u.Focus(u.nextStop(1))
	}
}

// Group makes Tab treat the widgets drawn until the returned function is
// called as one. Arrow keys move between them.
func (u *UI) Group(id string) (end func()) {
	before := u.group
	u.group = id
	return func() { u.group = before }
}

// moveFocusTowards goes to the nearest widget in the direction of an arrow key.
func (u *UI) moveFocusTowards(key *tcell.EventKey) {
	if key.Modifiers() != 0 {
		return
	}
	var dx, dy int
	switch key.Key() {
	case tcell.KeyLeft:
		dx = -1
	case tcell.KeyRight:
		dx = 1
	case tcell.KeyUp:
		dy = -1
	case tcell.KeyDown:
		dy = 1
	default:
		return
	}
	u.in.key = nil
	defer func(normal bool) { u.normal = normal }(u.normal)
	at := slices.Index(u.focusOrder, u.focus)
	if at < 0 {
		if u.Reachable(u.home) {
			u.Focus(u.home)
		} else {
			u.Focus(u.focusOrder[0])
		}
		return
	}
	// The distance between two ranges, or how far apart their middles are if
	// they overlap, which only matters between equals.
	apart := func(a, aSize, b, bSize int) int {
		if gap := max(b-a-aSize, a-b-bSize) + 1; gap > 0 {
			return gap * 100
		}
		return min(max(b+bSize/2-a-aSize/2, a+aSize/2-b-bSize/2), 99)
	}
	from, best, bestAt := u.focusRects[at], 1<<30, -1
	for i, r := range u.focusRects {
		var ahead, aside int
		switch {
		case i == at:
			continue
		case dx > 0:
			ahead, aside = r.X-from.X-from.W+1, apart(from.Y, from.H, r.Y, r.H)
		case dx < 0:
			ahead, aside = from.X-r.X-r.W+1, apart(from.Y, from.H, r.Y, r.H)
		case dy > 0:
			ahead, aside = r.Y-from.Y-from.H+1, apart(from.X, from.W, r.X, r.W)
		default:
			ahead, aside = from.Y-r.Y-r.H+1, apart(from.X, from.W, r.X, r.W)
		}
		// Going sideways stays in the row.
		if ahead <= 0 || dx != 0 && aside >= 100 {
			continue
		}
		distance := ahead*300 + aside
		if area := u.focusScroll[at]; dy != 0 && area != "" && area != u.focusScroll[i] {
			distance += 1 << 24 // only once there is nothing more to scroll to
		}
		if distance < best {
			best, bestAt = distance, i
		}
	}
	if bestAt < 0 {
		return
	}
	to := u.focusOrder[bestAt]
	if group := u.focusGroups[bestAt]; group != u.focusGroups[at] && u.Reachable(u.groupStart[group]) {
		to = u.groupStart[group]
	}
	u.Focus(to)
}

func (u *UI) Screen() Rect { return Rect{0, 0, u.width, u.height} }

// Focus moves the keyboard to a widget.
func (u *UI) Focus(id string) {
	u.focus, u.focusMoved, u.autoFocus, u.normal = id, true, false, false
}

// FocusHome gives the keyboard to what Home names, even if that only appears
// or changes later, until the user does something.
func (u *UI) FocusHome() { u.focus, u.autoFocus, u.normal = "", true, false }

func (u *UI) Focused(id string) bool { return u.focus == id }

// Current is the widget with the keyboard, or "".
func (u *UI) Current() string { return u.focus }

// Reachable is whether a widget that can have the keyboard is shown.
func (u *UI) Reachable(id string) bool { return slices.Contains(u.focusOrder, id) }

// MouseOnly makes the keyboard skip the buttons drawn until the returned
// function is called. They need shortcuts that use Press.
func (u *UI) MouseOnly() (end func()) {
	before := u.mouseOnly
	u.mouseOnly = true
	return func() { u.mouseOnly = before }
}

// Press uses a button in the next frame, if it's shown and enabled.
func (u *UI) Press(id string) { u.pressing = id }

// Home sets where the keyboard starts in this frame.
func (u *UI) Home(id string) { u.home = id }

// MainScroll sets which area keys scroll in this frame, unless the keyboard is
// in another one.
func (u *UI) MainScroll(id string) { u.mainScroll = id }

// HasFocus reports whether any widget has the keyboard.
func (u *UI) HasFocus() bool { return slices.Contains(u.focusOrder, u.focus) }

// Idle reports whether no widget has the keyboard, also before they are drawn.
func (u *UI) Idle() bool {
	return u.focus == "" || !u.HasFocus() && !slices.Contains(u.drawnBefore, u.focus)
}

// Selecting reports whether vim's visual mode is on.
func (u *UI) Selecting() bool {
	e := u.editors[u.focus]
	return e != nil && e.visual
}

// Blur takes the keyboard from all widgets.
func (u *UI) Blur() { u.focus, u.autoFocus, u.normal = "", false, false }

// Explain sets what Tip returns while a widget has the keyboard.
func (u *UI) Explain(id, text string) {
	if u.focus == id && u.active() {
		u.tip = text
	}
}

// Tip explains the widget that has the keyboard, once all are drawn.
func (u *UI) Tip() string { return u.tip }

// Visible reports whether any part of an area, extended by a number of rows
// above and below, can be seen.
func (u *UI) Visible(r Rect, rows int) bool {
	return r.Y+r.H+rows > u.clip.Y && r.Y-rows < u.clip.Y+u.clip.H
}

// Typing reports whether a text field has the keyboard.
func (u *UI) Typing() bool {
	return u.editors[u.focus] != nil && slices.Contains(u.focusOrder, u.focus)
}

// InField is like Typing, also before the field is drawn, as dialogs are last.
func (u *UI) InField() bool { return u.editors[u.focus] != nil && !u.Idle() }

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

// Pressed reports whether there is a key that no widget has used.
func (u *UI) Pressed() bool { return u.in.key != nil }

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
	u.focusOrder, u.focusRects, u.focusGroups = append(u.focusOrder, id), append(u.focusRects, r), append(u.focusGroups, u.group)
	u.focusScroll = append(u.focusScroll, u.scrolling)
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

// Print writes one line of text, as far as it's visible. It returns its width.
func (u *UI) Print(x, y int, text string, s Style) int {
	start := x
	if y < u.clip.Y || y >= u.clip.Y+u.clip.H {
		return Width(text)
	}
	style := tcell.StyleDefault.Foreground(s.Color.tcell()).Bold(s.Bold).Italic(s.Italic).StrikeThrough(s.Strike)
	if s.Underline {
		style = style.Underline(true)
	}
	if s.Background != nil {
		style = style.Background(s.Background.tcell())
	}
	for c := range clusters(text) {
		if x >= u.clip.X && x+c.width <= u.clip.X+u.clip.W && c.width > 0 {
			if s.Background == nil {
				_, below, _ := u.screen.Get(x, y)
				style = style.Background(below.GetBackground())
			}
			u.screen.Put(x, y, c.text, style)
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

// Tint blends a color over what is in an area, from 0 to 1.
func (u *UI) Tint(r Rect, c Color, part float64) {
	if part >= 1 {
		u.Fill(r, c)
		return
	}
	r = r.Intersect(u.clip)
	mix := func(old tcell.Color) tcell.Color {
		red, green, blue := old.RGB()
		return Color{uint8(red), uint8(green), uint8(blue)}.Mix(c, part).tcell()
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			text, style, _ := u.screen.Get(x, y)
			u.screen.Put(x, y, text, style.Foreground(mix(style.GetForeground())).Background(mix(style.GetBackground())))
		}
	}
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

// Wrap is like the function, and remembers the lines.
func (u *UI) Wrap(text string, s Style, width int) []Line {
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
