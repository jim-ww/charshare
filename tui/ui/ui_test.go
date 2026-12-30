package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"
	"github.com/mattn/go-sixel"
)

type fixture struct {
	*UI
	term vt.MockTerm
	draw func()
}

func newFixture(t *testing.T, w, h int, draw func(*UI)) *fixture {
	t.Helper()
	term := vt.NewMockTerm(vt.MockOptSize{X: vt.Col(w), Y: vt.Row(h)}, vt.MockOptColors(1<<24))
	screen, err := tcell.NewTerminfoScreenFromTty(term)
	if err != nil {
		t.Fatal(err)
	}
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	u := New(screen)
	f := &fixture{u, term, func() { draw(u) }}
	f.Frame(f.draw)
	return f
}

func (f *fixture) press(keys ...tcell.Key) {
	for _, key := range keys {
		f.Handle(tcell.NewEventKey(key, "", 0), f.draw)
	}
}

func (f *fixture) combine(key tcell.Key, mod tcell.ModMask) {
	f.Handle(tcell.NewEventKey(key, "", mod), f.draw)
}

func (f *fixture) write(text string) {
	for c := range clusters(text) {
		f.Handle(tcell.NewEventKey(tcell.KeyRune, c.text, 0), f.draw)
	}
}

func (f *fixture) mouse(x, y int, buttons tcell.ButtonMask) {
	f.Handle(tcell.NewEventMouse(x, y, buttons, 0), f.draw)
}

func (f *fixture) click(x, y int) {
	f.mouse(x, y, tcell.Button1)
	f.mouse(x, y, 0)
}

func (f *fixture) line(y int) string {
	var out strings.Builder
	for x := 0; x < f.width; {
		text, _, width := f.screen.Get(x, y)
		out.WriteString(text)
		x += max(width, 1)
	}
	return strings.TrimRight(out.String(), " ")
}

func (f *fixture) text() string {
	var lines []string
	for y := range f.height {
		lines = append(lines, f.line(y))
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

func (f *fixture) find(t *testing.T, text string) (x, y int) {
	t.Helper()
	for y := range f.height {
		if before, _, ok := strings.Cut(f.line(y), text); ok {
			return Width(before), y
		}
	}
	t.Fatalf("no %q in\n%s", text, f.text())
	return 0, 0
}

func plain(lines []Line) string {
	var out []string
	for _, line := range lines {
		s := ""
		for _, span := range line {
			s += span.Text
		}
		out = append(out, s)
	}
	return strings.Join(out, "|")
}

func TestWrap(t *testing.T) {
	for _, test := range []struct {
		text  string
		width int
		want  string
	}{
		{"", 5, ""}, {"one two three", 7, "one two|three"}, {"one two three", 8, "one two|three"}, {"abcdefgh", 3, "abc|def|gh"},
		{"a abcdefgh", 4, "a|abcd|efgh"}, {"a\n\nb", 5, "a||b"}, {"日本語", 4, "日本|語"}, {"👨‍👩‍👧 x", 2, "👨‍👩‍👧|x"}, {"a\tb\x1b[31mc", 20, "a b[31mc"},
	} {
		if got := plain(Wrap([]Span{{Text: test.text}}, test.width)); got != test.want {
			t.Errorf("%q in %d: got %q, want %q", test.text, test.width, got, test.want)
		}
	}
	bold := Style{Bold: true}
	if got := fmt.Sprint(len(Wrap([]Span{{Text: "ab "}, {"cd", bold}, {Text: "ef gh"}}, 7))); got != "2" {
		t.Errorf("got %s lines", got)
	}
}

func TestRows(t *testing.T) {
	parts := []string{"a", "b", " ", " ", "\n", "日", "👨‍👩‍👧", "é", "’", "—", "longword", "\t", "\x1b"}
	for range 20000 {
		text := ""
		for range rand.IntN(30) {
			text += parts[rand.IntN(len(parts))]
		}
		width := rand.IntN(14)
		if got, want := Rows(text, width), len(Wrap([]Span{{Text: text}}, width)); got != want {
			t.Fatalf("%q in %d: got %d, want %d", text, width, got, want)
		}
	}
}

func TestRowsKeepAllText(t *testing.T) {
	letters := []string{"a", "b", " ", "\n", "日", "👨‍👩‍👧", "é", "longword"}
	for range 3000 {
		text := ""
		for range rand.IntN(20) {
			text += letters[rand.IntN(len(letters))]
		}
		width := 1 + rand.IntN(12)
		at := 0
		for i, r := range rows(text, width) {
			if i > 0 && r.start != at && text[at:r.start] != "\n" {
				t.Fatalf("%q in %d: lost %q", text, width, text[at:r.start])
			}
			if w := Width(strings.TrimRight(text[r.start:r.end], " ")); w > width && w > 2 {
				t.Fatalf("%q in %d: %q is too wide", text, width, text[r.start:r.end])
			}
			at = r.end
		}
		if at != len(text) {
			t.Fatalf("%q in %d: lost the end", text, width)
		}
	}
}

func TestEditor(t *testing.T) {
	var value string
	field := Field{Multiline: true}
	f := newFixture(t, 20, 6, func(u *UI) { u.Edit("e", Rect{0, 0, 13, 4}, &value, field) })
	f.press(tcell.KeyTab)
	check := func(want string) {
		t.Helper()
		if value != want {
			t.Errorf("got %q, want %q", value, want)
		}
	}
	f.write("hello wörld 👨‍👩‍👧")
	f.press(tcell.KeyBackspace, tcell.KeyBackspace)
	check("hello wörld")
	f.press(tcell.KeyEnter)
	f.write("x")
	f.press(tcell.KeyUp, tcell.KeyHome)
	f.write("[")
	check("hello [wörld\nx")
	f.combine(tcell.KeyCtrlW, tcell.ModCtrl)
	check("wörld\nx")
	f.combine(tcell.KeyCtrlZ, tcell.ModCtrl)
	check("hello [wörld\nx")
	f.combine(tcell.KeyCtrlY, tcell.ModCtrl)
	check("wörld\nx")
	f.combine(tcell.KeyRight, tcell.ModShift)
	f.combine(tcell.KeyRight, tcell.ModShift)
	f.write("W")
	check("Wrld\nx")
	f.Handle(tcell.NewEventPaste(true), f.draw)
	f.Handle(tcell.NewEventKey(tcell.KeyRune, "a", 0), f.draw)
	f.press(tcell.KeyEnter)
	f.Handle(tcell.NewEventKey(tcell.KeyRune, "b", 0), f.draw)
	f.Handle(tcell.NewEventPaste(false), f.draw)
	check("Wa\nbrld\nx")
	f.click(2, 2)
	f.write("!")
	check("Wa\nbrld\nx!")
	f.combine(tcell.KeyCtrlA, tcell.ModCtrl)
	f.press(tcell.KeyDelete)
	check("")
	field = Field{MaxLength: 5}
	f.write("ab😀cdef")
	check("ab😀c")
	field = Field{Submit: true}
	f.press(tcell.KeyEnter)
	check("ab😀c")
}

func TestEditorNeverBreaks(t *testing.T) {
	keys := []tcell.Key{
		tcell.KeyLeft, tcell.KeyRight, tcell.KeyUp, tcell.KeyDown, tcell.KeyHome, tcell.KeyEnd, tcell.KeyBackspace, tcell.KeyDelete, tcell.KeyEnter,
		tcell.KeyCtrlW, tcell.KeyCtrlU, tcell.KeyCtrlK, tcell.KeyCtrlZ, tcell.KeyCtrlY, tcell.KeyCtrlA, tcell.KeyPgUp, tcell.KeyPgDn,
	}
	mods := []tcell.ModMask{0, 0, 0, tcell.ModShift, tcell.ModCtrl, tcell.ModCtrl | tcell.ModShift}
	texts := []string{"a", " ", "日", "👨‍👩‍👧", "e\u0301", "word "}
	var value string
	f := newFixture(t, 14, 5, func(u *UI) { u.Edit("e", Rect{0, 0, 10, 3}, &value, Field{Multiline: true}) })
	f.press(tcell.KeyTab)
	for range 5000 {
		switch rand.IntN(6) {
		case 0, 1, 2:
			f.write(texts[rand.IntN(len(texts))])
		case 3:
			f.click(rand.IntN(14), rand.IntN(5))
			f.Focus("e")
		default:
			f.combine(keys[rand.IntN(len(keys))], mods[rand.IntN(len(mods))])
		}
		if strings.Contains(value, "\uFFFD") || !strings.HasPrefix(value, value[:f.editors["e"].cursor]) {
			t.Fatalf("broken text %q", value)
		}
	}
}

func TestFocusAndPopups(t *testing.T) {
	var log []string
	var modal, checked bool
	choice := 1
	options := []string{"red", "green", "blue"}
	f := newFixture(t, 40, 14, func(u *UI) {
		c := u.Column(u.Screen())
		if u.Button("a", c.Row(1), "First", Plain) {
			log = append(log, "a")
		}
		if u.Button("open", c.Row(1), "Open", Primary) {
			modal = true
		}
		c.Checkbox("check", "Check me", &checked)
		u.Select("select", Rect{0, 4, 12, 1}, options, choice, func(i int) { choice = i })
		u.Print(0, 6, "below", Style{})
		if u.Button("low", Rect{0, 6, 10, 1}, "Low", Plain) {
			log = append(log, "low")
		}
		if modal && u.Modal("m", 20, 6, func(c *Column) {
			if c.Button("yes", c.Row(1), "Yes", Primary) {
				log = append(log, "yes")
				modal = false
			}
		}) {
			modal = false
		}
	})
	f.press(tcell.KeyTab, tcell.KeyEnter)
	f.click(1, 0)
	if got := fmt.Sprint(log); got != "[a a]" {
		t.Errorf("got %s", got)
	}
	log = nil
	f.press(tcell.KeyTab, tcell.KeyEnter)
	if !modal || !f.Focused("yes") {
		t.Fatalf("modal %v, focus on %q", modal, f.focus)
	}
	f.press(tcell.KeyTab)
	if !f.Focused("yes") {
		t.Errorf("focus went below, to %q", f.focus)
	}
	f.press(tcell.KeyEnter)
	if fmt.Sprint(log) != "[yes]" || modal || !f.Focused("open") {
		t.Errorf("got %v, modal %v, focus on %q", log, modal, f.focus)
	}
	f.click(1, 1)
	f.click(1, 0) // outside of it
	if modal || len(log) != 1 {
		t.Errorf("modal %v, got %v", modal, log)
	}
	f.click(1, 1)
	f.press(tcell.KeyEscape)
	if modal {
		t.Error("still open")
	}
	f.click(5, 2)
	if !checked {
		t.Error("not checked")
	}

	log = nil
	f.click(2, 4)
	x, y := f.find(t, "blue")
	if y != 8 {
		t.Errorf("blue is at %d:\n%s", y, f.text())
	}
	f.click(x, y-2) // "red" covers a button
	if choice != 0 || len(log) != 0 {
		t.Errorf("chose %d, got %v", choice, log)
	}
	f.press(tcell.KeyEnter, tcell.KeyDown, tcell.KeyDown, tcell.KeyEnter)
	if choice != 2 || strings.Contains(f.text(), "green") {
		t.Errorf("chose %d:\n%s", choice, f.text())
	}
	f.click(2, 4)
	f.click(2, 4)
	if strings.Contains(f.text(), "green") {
		t.Errorf("still open:\n%s", f.text())
	}
}

func TestScroll(t *testing.T) {
	lines, follow := 30, false
	f := newFixture(t, 20, 10, func(u *UI) {
		u.Scroll("s", Rect{0, 0, 20, 10}, follow, func(c *Column) {
			for i := range lines {
				u.Button(fmt.Sprint(i), c.Row(1), fmt.Sprintf("line %d.", i), Ghost)
			}
		})
	})
	visible := func(first, last int) {
		t.Helper()
		text := f.text()
		if !strings.Contains(f.line(0), fmt.Sprintf("line %d.", first)) || !strings.Contains(f.line(9), fmt.Sprintf("line %d.", last)) {
			t.Errorf("want %d to %d, got\n%s", first, last, text)
		}
	}
	visible(0, 9)
	f.mouse(5, 5, tcell.WheelDown)
	visible(3, 12)
	f.press(tcell.KeyPgDn)
	visible(11, 20)
	f.press(tcell.KeyPgDn, tcell.KeyPgDn, tcell.KeyPgDn)
	visible(20, 29)
	f.press(tcell.KeyTab) // to the first
	visible(0, 9)
	f.press(tcell.KeyBacktab) // to the last
	visible(20, 29)
	f.press(tcell.KeyHome)
	visible(0, 9)
	if !f.Focused("0") {
		t.Errorf("Home leads to %q", f.focus)
	}
	f.press(tcell.KeyEnd)
	visible(20, 29)
	if !f.Focused("29") {
		t.Errorf("End leads to %q", f.focus)
	}
	f.click(19, 0)
	visible(0, 9)
	follow = true
	f.ScrollToStart("s")
	f.Frame(f.draw)
	visible(20, 29)
	lines = 40
	f.Frame(f.draw)
	visible(30, 39)
	f.mouse(5, 5, tcell.WheelUp)
	lines = 50
	f.Frame(f.draw)
	visible(27, 36)
	f.ScrollToEnd("s")
	f.Frame(f.draw)
	visible(40, 49)
	lines = 3
	f.Frame(f.draw)
	if !strings.Contains(f.line(0), "line 0.") {
		t.Errorf("got\n%s", f.text())
	}
}

func TestImages(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for y := range 40 {
		for x := range 40 {
			source.Set(x, y, map[bool]color.Color{true: color.RGBA{255, 0, 0, 255}, false: color.RGBA{0, 0, 255, 255}}[y < 20])
		}
	}
	picture := NewPicture(source)
	popup, y := false, 0
	f := newFixture(t, 20, 12, func(u *UI) {
		u.Image(Rect{0, y, 8, 4}, picture, true, Color{})
		if popup {
			u.Popup(Rect{2, 1, 3, 2}, false, func() { u.Fill(Rect{2, 1, 3, 2}, Color{0, 255, 0}) })
		}
	})
	f.Frame(f.draw)
	for y, want := range map[int]string{0: "#FF0000", 3: "#0000FF"} {
		text, style, _ := f.screen.Get(4, y)
		if got := style.GetForeground().CSS(); text != "▀" || got != want {
			t.Errorf("row %d: got %s in %s", y, text, got)
		}
	}
	sixels := func(want int) {
		t.Helper()
		f.Frame(f.draw)
		if n := len(f.images.shown); n != want {
			t.Errorf("%d sixels", n)
		}
	}
	f.SixelCell.W, f.SixelCell.H = 8, 16
	for y = range 8 { // it's never missing while it moves, also when cut off
		sixels(1)
	}
	y = 0
	popup = true
	sixels(0)
	if text, _, _ := f.screen.Get(7, 0); text != "▀" {
		t.Errorf("got %q next to a popup", text)
	}
	popup = false
	sixels(1)

	f.MovingBlocks = true
	f.Frame(f.draw)
	time.Sleep(settleTime)
	sixels(1)
	y = 1
	sixels(0)
	if text, _, _ := f.screen.Get(4, 1); text != "▀" {
		t.Errorf("got %q while moving", text)
	}
	time.Sleep(settleTime)
	sixels(1)
}

func TestAverage(t *testing.T) {
	want := color.RGBA{200, 100, 50, 255}
	plain := image.NewRGBA(image.Rect(0, 0, 9, 7))
	draw.Draw(plain, plain.Rect, image.NewUniform(want), image.Point{}, draw.Src)
	clear := image.NewNRGBA(plain.Rect)
	draw.Draw(clear, clear.Rect, plain, image.Point{}, draw.Src)
	clear.Pix[3] = 0 // which hides the color of the pixel
	photo := image.NewYCbCr(plain.Rect, image.YCbCrSubsampleRatio420)
	y, cb, cr := color.RGBToYCbCr(want.R, want.G, want.B)
	for part, value := range map[*[]byte]byte{&photo.Y: y, &photo.Cb: cb, &photo.Cr: cr} {
		for i := range *part {
			(*part)[i] = value
		}
	}
	for _, source := range []image.Image{plain, clear, photo} {
		for n, size := range map[int]image.Point{1: {9, 7}, 2: {4, 3}, 3: {3, 2}, 8: {9, 7}} {
			small := average(source, n)
			if got := small.Bounds().Size(); got != size {
				t.Errorf("%T by %d: got %v", source, n, got)
			}
			r, g, b, _ := small.At(1, 1).RGBA()
			if d := max(int(r>>8)-200, 200-int(r>>8), int(g>>8)-100, 100-int(g>>8), int(b>>8)-50, 50-int(b>>8)); d > 2 {
				t.Errorf("%T by %d: got %v", source, n, small.At(1, 1))
			}
		}
	}
	if got := average(clear, 2).At(0, 0); got != (color.RGBA{150, 75, 37, 191}) {
		t.Errorf("got %v", got)
	}
}

type writes struct {
	tcell.Tty
	all []string
}

func (w *writes) Write(b []byte) (int, error) {
	w.all = append(w.all, string(b))
	return len(b), nil
}

func TestTty(t *testing.T) {
	w := &writes{}
	tty := NewTty(w)
	tty.Write([]byte("a"))
	tty.hold()
	tty.Write([]byte("\x1b[?2026htext"))
	tty.Write([]byte("\x1b[?2026l"))
	tty.release("image")
	tty.Write([]byte("b"))
	if want := []string{"a", "\x1b[?2026htextimage\x1b[?2026l", "b"}; !slices.Equal(w.all, want) {
		t.Errorf("got %q", w.all)
	}
}

func BenchmarkImages(b *testing.B) {
	source := image.NewRGBA(image.Rect(0, 0, 1024, 1536))
	for y := range 1536 {
		for x := range 1024 {
			source.Set(x, y, color.RGBA{uint8(x / 4), uint8(y / 6), uint8(x * y >> 12), 255})
		}
	}
	var file bytes.Buffer
	if err := jpeg.Encode(&file, source, nil); err != nil {
		b.Fatal(err)
	}
	photo, err := jpeg.Decode(&file)
	if err != nil {
		b.Fatal(err)
	}
	s := size{width: 26, height: 13, cellW: 10, cellH: 20, cover: true}
	b.Run("first", func(b *testing.B) {
		p := NewPicture(source)
		for b.Loop() {
			clear(p.paletted)
			p.prepare(s)
		}
	})
	b.Run("load", func(b *testing.B) {
		for b.Loop() {
			NewPicture(photo)
		}
	})
	b.Run("characters", func(b *testing.B) {
		p := NewPicture(photo)
		for b.Loop() {
			p.scale(size{width: 26, height: 13, cellW: 1, cellH: 2, cover: true})
		}
	})
	b.Run("cut", func(b *testing.B) {
		p := NewPicture(source)
		for b.Loop() {
			sixel.NewEncoder(io.Discard).Encode(p.prepare(s).SubImage(image.Rect(0, 60, 260, 260)))
		}
	})
}

func TestThemes(t *testing.T) {
	if n := len(ThemeNames()); n < 30 {
		t.Errorf("%d themes", n)
	}
	if got := FindTheme("dracula").Base100; got != (Color{0x28, 0x2a, 0x36}) {
		t.Errorf("got %v", got)
	}
	if FindTheme("junk") == nil {
		t.Error("no theme")
	}
}

func TestArrowKeys(t *testing.T) {
	var value float64
	f := newFixture(t, 40, 10, func(u *UI) {
		u.Button("a", Rect{0, 0, 5, 1}, "a", Plain)
		u.Button("b", Rect{10, 0, 5, 1}, "b", Plain)
		u.Button("wide", Rect{0, 2, 40, 1}, "wide", Plain)
		u.Button("c", Rect{0, 4, 5, 1}, "c", Plain)
		u.Button("d", Rect{12, 4, 5, 1}, "d", Plain)
		u.Slider("slider", Rect{0, 6, 11, 1}, &value, 0, 10, 1)
	})
	for i, step := range []struct {
		key  tcell.Key
		want string
	}{
		{tcell.KeyDown, "a"}, {tcell.KeyRight, "b"}, {tcell.KeyRight, "b"}, {tcell.KeyDown, "wide"}, {tcell.KeyDown, "d"},
		{tcell.KeyLeft, "c"}, {tcell.KeyDown, "slider"}, {tcell.KeyRight, "slider"}, {tcell.KeyUp, "c"}, {tcell.KeyUp, "wide"}, {tcell.KeyUp, "b"},
	} {
		if f.press(step.key); f.focus != step.want {
			t.Fatalf("step %d: on %q, want %q", i, f.focus, step.want)
		}
	}
	if value != 1 {
		t.Errorf("got %v", value)
	}
	f.click(7, 6)
	if value != 7 {
		t.Errorf("got %v", value)
	}
}

func TestArrowKeysScrollFirst(t *testing.T) {
	f := newFixture(t, 30, 8, func(u *UI) {
		u.Button("top", Rect{0, 0, 10, 1}, "top", Plain)
		u.Scroll("list", Rect{0, 1, 30, 4}, false, func(c *Column) {
			for _, id := range []string{"a", "b", "c"} {
				c.Button(id, c.Row(1), id, Plain)
				c.Gap(9)
			}
		})
		u.Button("bottom", Rect{0, 7, 10, 1}, "bottom", Plain)
	})
	f.Focus("top")
	for _, step := range []struct {
		key  tcell.Key
		want string
	}{
		{tcell.KeyDown, "a"}, {tcell.KeyDown, "b"}, {tcell.KeyDown, "c"}, {tcell.KeyDown, "bottom"},
		{tcell.KeyUp, "c"}, {tcell.KeyUp, "b"}, {tcell.KeyUp, "a"}, {tcell.KeyUp, "top"},
	} {
		if f.press(step.key); f.Current() != step.want {
			t.Fatalf("at %s instead of %s", f.Current(), step.want)
		}
	}
}

func TestCollapse(t *testing.T) {
	f := newFixture(t, 30, 6, func(u *UI) {
		c := u.Column(u.Screen())
		c.Collapse("more", "More", false, func(c *Column) { c.Label("inside") })
		c.Label("after")
	})
	if f.line(1) != "after" {
		t.Errorf("got\n%s", f.text())
	}
	f.click(3, 0)
	if f.line(1) != "  inside" || f.line(2) != "after" {
		t.Errorf("got\n%s", f.text())
	}
}

// TestMenuKeys opens a menu from a row that keeps the keyboard.
func TestMenuKeys(t *testing.T) {
	for _, key := range []*tcell.EventKey{tcell.NewEventKey(tcell.KeyEnter, "", 0), tcell.NewEventKey(tcell.KeyRune, " ", 0)} {
		var log []string
		text := ""
		f := newFixture(t, 40, 14, func(u *UI) {
			if u.Button("row", Rect{0, 0, 10, 1}, "Row", Plain) {
				log = append(log, "row")
			}
			u.Edit("field", Rect{0, 1, 10, 1}, &text, Field{})
			end := u.MouseOnly()
			u.Menu("menu", Rect{12, 0, 3, 1}, "⋮", Ghost, []Item{
				{Label: "Rename", Do: func() { log = append(log, "rename") }}, {Label: "Delete", Do: func() { log = append(log, "delete") }},
			})
			end()
			if u.Key(key.Key(), 0) {
				log = append(log, "later")
			}
		})
		for _, focus := range []string{"row", "field"} {
			log = nil
			f.Focus(focus)
			f.Press("menu")
			f.Frame(f.draw)
			f.press(tcell.KeyUp)
			f.Handle(key, f.draw)
			if fmt.Sprint(log) != "[delete]" || !f.Focused(focus) || text != "" || strings.Contains(f.text(), "Rename") {
				t.Errorf("from the %s: got %v, %q and focus on %q:\n%s", focus, log, text, f.focus, f.text())
			}
		}
	}
}

// TestAltEnter gets it as terminals without extended keys send it.
func TestAltEnter(t *testing.T) {
	for _, vim := range []bool{false, true} {
		text := ""
		f := newFixture(t, 20, 6, func(u *UI) { u.Edit("e", Rect{0, 0, 20, 4}, &text, Field{Multiline: true, Submit: true}) })
		f.Vim = vim
		f.Focus("e")
		f.write("a")
		f.Handle(tcell.NewEventKeyEx(tcell.KeyRune, "m", tcell.ModCtrl|tcell.ModAlt, true, 0, 1), f.draw)
		f.write("b")
		if text != "a\nb" {
			t.Errorf("got %q", text)
		}
	}
}

// TestModalFits opens a popup that is as high as its content.
func TestModalFits(t *testing.T) {
	f := newFixture(t, 30, 16, func(u *UI) {
		u.Modal("m", 20, max(u.ScrollHeight("m/scroll"), 1)+2, func(c *Column) {
			for _, text := range []string{"one", "two", "three", "four"} {
				c.Label(text)
			}
		})
	})
	f.Frame(f.draw)
	if !strings.Contains(f.text(), "four") {
		t.Errorf("got\n%s", f.text())
	}
}
