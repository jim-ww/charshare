package ui

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gdamore/tcell/v3"
)

func TestVim(t *testing.T) {
	value, field, id := "", Field{Multiline: true}, "text"
	f := newFixture(t, 40, 10, func(u *UI) {
		u.Edit("text", Rect{0, 0, 40, 6}, &value, field)
		u.Button("below", Rect{0, 7, 10, 1}, "below", Plain)
	})
	f.Vim = true
	reset := func(text string) {
		at := strings.Index(text, "|")
		value = strings.Replace(text, "|", "", 1)
		f.editors = map[string]*editor{}
		f.register = register{}
		f.Focus(id)
		f.normal = true
		f.Frame(f.draw)
		f.editors[id].move(at, false)
	}
	// ^ stands for Escape.
	run := func(keys string) {
		for c := range clusters(keys) {
			switch c.text {
			case "^":
				f.press(tcell.KeyEscape)
			case "\n":
				f.press(tcell.KeyEnter)
			default:
				f.write(c.text)
			}
		}
	}
	shown := func() string {
		at := f.editors[id].cursor
		return value[:at] + "|" + value[at:]
	}
	for _, test := range []struct{ text, keys, want string }{
		// Motions.
		{"|one two, three", "w", "one |two, three"},
		{"|one two, three", "3w", "one two, |three"},
		{"|one two, three", "2W", "one two, |three"},
		{"|one two", "e", "on|e two"},
		{"|one two", "ee", "one tw|o"},
		{"one two|", "b", "one |two"},
		{"one, tw|o", "bb", "one|, two"},
		{"one, tw|o", "BB", "|one, two"},
		{"  one tw|o", "0", "|  one two"},
		{"  one tw|o", "^^", "  one tw|o"},
		{"o|ne two", "$", "one tw|o"},
		{"o|ne\ntwo\nthree", "G", "one\ntwo\n|three"},
		{"one\ntwo\nth|ree", "gg", "|one\ntwo\nthree"},
		{"|one\ntwo\nthree", "2G", "one\n|two\nthree"},
		{"o|ne\ntwo\nthree", "j", "one\nt|wo\nthree"},
		{"o|ne\ntwo\nthree", "2j", "one\ntwo\nt|hree"},
		{"one\ntwo\nt|hree", "2k", "o|ne\ntwo\nthree"},
		{"|a.b.c.d", "f.", "a|.b.c.d"},
		{"|a.b.c.d", "2f.", "a.b|.c.d"},
		{"|a.b.c.d", "f.;", "a.b|.c.d"},
		{"|a.b.c.d", "f.;,", "a|.b.c.d"},
		{"a.b.c.|d", "F.", "a.b.c|.d"},
		{"|a.b.c.d", "t.", "|a.b.c.d"},
		{"one tw|o", "fx", "one tw|o"},
		{"on|e\ntwo", "l", "on|e\ntwo"},
		{"one\n|two", "h", "one\n|two"},
		// Changes.
		{"|one two three", "dw", "|two three"},
		{"|one two three", "2dw", "|three"},
		{"|one two three", "d2w", "|three"},
		{"one |two\nthree", "dw", "one| \nthree"},
		{"|one two", "de", "| two"},
		{"one two| three", "db", "one | three"},
		{"one |two three", "d$", "one| "},
		{"one |two three", "D", "one| "},
		{"one |two", "d0", "|two"},
		{"one\nt|wo\nthree", "dd", "one\n|three"},
		{"one\nt|wo\nthree", "2dd", "|one"},
		{"o|ne", "dd", "|"},
		{"one\nt|wo\nthree", "dk", "|three"},
		{"one\nt|wo\nthree", "dG", "|one"},
		{"one\nt|wo\nthree", "dgg", "|three"},
		{"|one two", "cwsix^", "si|x two"},
		{"|one", "cwa^", "|a"},
		{"|a b", "cwx^", "|x b"},
		{"one |two", "Cx^", "one |x"},
		{"one\nt|wo\nthree", "ccx^", "one\n|x\nthree"},
		{"|one", "x", "|ne"},
		{"on|e", "x", "o|n"},
		{"|one", "2x", "|e"},
		{"on|e", "X", "o|e"},
		{"|one", "sx^", "|xne"},
		{"|one", "rx", "|xne"},
		{"|one", "~", "O|ne"},
		{"o|ne\n  two", "J", "one| two"},
		{"|one", "ix^", "|xone"},
		{"|one", "ax^", "o|xne"},
		{"o|ne", "Ax^", "one|x"},
		{"  o|ne", "Ix^", "  |xone"},
		{"o|ne\ntwo", "ox^", "one\n|x\ntwo"},
		{"one\nt|wo", "Ox^", "one\n|x\ntwo"},
		// Text objects.
		{"one t|wo three", "diw", "one | three"},
		{"one t|wo three", "daw", "one |three"},
		{"one tw|o", "daw", "on|e"},
		{"say \"he|llo\" now", "di\"", "say \"|\" now"},
		{"say \"he|llo\" now", "ci\"x^", "say \"|x\" now"},
		{"*sm|iles* hi", "da*", "| hi"},
		{"a (b (c|) d) e", "di(", "a (b (|) d) e"},
		{"a (b| (c) d) e", "da(", "a | e"},
		{"a b|c", "di(", "a b|c"},
		// Copying.
		{"|one two", "yiwP", "on|eone two"},
		{"one\nt|wo", "yyp", "one\ntwo\n|two"},
		{"o|ne\ntwo", "yyP", "|one\none\ntwo"},
		{"|ab", "xp", "b|a"},
		{"o|ne\ntwo", "ddp", "two\n|one"},
		{"|a", "yl3p", "aaa|a"},
		// Visual mode.
		{"|one two", "vex", "| two"},
		{"|one two", "vlcx^", "|xe two"},
		{"o|ne\ntwo\nthree", "Vjd", "|three"},
		{"o|ne two", "viwd", "| two"},
		{"|one", "vl^", "o|ne"},
		{"|one", "vlovlx", "o|e"},
		{"|one", "v$~", "|ONE"},
		{"|one two", "ywwvep", "one one| "},
		// History.
		{"|one two", "dwu", "|one two"},
		{"|one", "xxu", "|ne"},
		// Unfinished and unknown commands do nothing.
		{"|one", "d^x", "|ne"},
		{"|one", "Qzx", "|ne"},
		{"|日本 語", "x", "|本 語"},
	} {
		reset(test.text)
		run(test.keys)
		if got := shown(); got != test.want {
			t.Errorf("%q with %s: got %q instead of %q", test.text, test.keys, got, test.want)
		}
		if !f.normal {
			t.Errorf("%q with %s: still inserting", test.text, test.keys)
		}
	}

	reset("|one\ntwo")
	run("jj")
	if !f.Focused("below") {
		t.Error("j doesn't leave the last line")
	}
	run("k")
	if !f.Focused(id) || f.Mode() != "normal" {
		t.Errorf("k leads to %q in mode %q", f.focus, f.Mode())
	}
	run("^")
	if f.Mode() != "normal" || f.EscapeStays() { // the app decides what a second one does
		t.Error("Escape doesn't leave")
	}

	field = Field{MaxLength: 5}
	reset("|abc")
	run("Oxyz^")
	if value != "abcxy" {
		t.Errorf("got %q in a short field", value)
	}
}

func TestVimNeverBreaks(t *testing.T) {
	value := ""
	f := newFixture(t, 14, 6, func(u *UI) { u.Edit("text", Rect{0, 0, 14, 4}, &value, Field{Multiline: true}) })
	f.Vim = true
	keys := strings.Split("h j k l w b e W B E 0 ^ $ g G f F t T ; , d c y D C Y x X s S r ~ J i a I A o O v V p P u 2 3 9 ( ) \" * . Q", " ")
	texts := []string{"a", " ", "日", "👩‍👩‍👧", "\n", "é", "(", "\"", "*"}
	for range 15_000 {
		f.focus = "text"
		switch n := rand.IntN(20); {
		case n < 13:
			f.write(keys[rand.IntN(len(keys))])
		case n < 16:
			f.write(texts[rand.IntN(len(texts))])
		case n < 17:
			f.press([]tcell.Key{tcell.KeyEnter, tcell.KeyBackspace, tcell.KeyDelete, tcell.KeyUp, tcell.KeyDown, tcell.KeyHome, tcell.KeyEnd}[rand.IntN(7)])
		case n < 18:
			f.combine(tcell.KeyCtrlR, tcell.ModCtrl)
		default:
			f.press(tcell.KeyEscape)
		}
		if e := f.editors["text"]; !utf8.ValidString(value) || e.cursor > len(value) || e.anchor > len(value) {
			t.Fatalf("%q with the cursor at %d and %d", value, e.cursor, e.anchor)
		}
		if len(value) > 300 {
			value = ""
		}
	}
}

// TestVimAfterModal leaves a field in normal mode in a popup, which isn't
// about the one below.
func TestVimAfterModal(t *testing.T) {
	below, inside, open := "", "x", false
	f := newFixture(t, 40, 12, func(u *UI) {
		u.Edit("below", Rect{0, 0, 20, 1}, &below, Field{Multiline: true})
		if open && u.Modal("modal", 30, 8, func(c *Column) {
			u.Edit("inside", c.Row(1), &inside, Field{Multiline: true})
			c.Button("button", c.Row(1), "Button", Plain)
		}) {
			open = false
		}
	})
	f.Vim = true
	f.Focus("below")
	open = true
	f.Frame(f.draw)
	f.Focus("inside")
	f.Frame(f.draw)
	f.press(tcell.KeyEscape)
	if f.Mode() != "normal" {
		t.Fatalf("in mode %q", f.Mode())
	}
	x, y := f.focusRects[1].X+1, f.focusRects[1].Y
	f.Handle(tcell.NewEventMouse(x, y, tcell.Button1, 0), f.draw)
	f.Handle(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0), f.draw)
	f.press(tcell.KeyEscape)
	f.write("hi")
	if open || below != "hi" {
		t.Errorf("open: %v, got %q", open, below)
	}
}
