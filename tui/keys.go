package tui

import (
	"github.com/gdamore/tcell/v3"

	"charshare/tui/ui"
)

// shortcut is something to do with a single key, or with Alt and that key
// while typing.
type shortcut struct {
	key, label string
	do         func()
}

// withShortcuts are pages that have their own.
type withShortcuts interface {
	shortcuts() []shortcut
}

// press returns what uses a button of the page, if it's there.
func (a *App) press(id string) func() { return func() { a.Press(id) } }

func (a *App) shortcuts() (page, everywhere []shortcut) {
	if p, ok := a.page.(withShortcuts); ok {
		page = p.shortcuts()
	}
	return page, []shortcut{
		{"/", m("tui_key_search"), func() { a.Focus("nav/search") }},
		{"?", m("tui_key_help"), a.help},
		{"q", m("tui_key_quit"), func() { a.leave(a.Quit) }},
		{"1", m("navbar_nav_characters"), func() { a.visit(route{page: "characters"}) }},
		{"2", m("navbar_nav_chats"), func() { a.visit(route{page: "chats"}) }},
		{"n", m("tui_key_new"), func() { a.visit(route{page: "new"}) }},
		{"s", m("navbar_account_settings"), func() { a.openSettings("") }},
		{"r", m("tui_key_refresh"), a.refresh},
	}
}

// keys handles what works everywhere.
func (a *App) keys() {
	switch {
	case a.Key(tcell.KeyCtrlQ, tcell.ModCtrl):
		a.leave(a.Quit)
		return
	case a.phase == waiting && a.Rune("q", 0):
		a.Quit()
		return
	case a.phase != ready:
		return
	}
	page, everywhere := a.shortcuts()
	for _, s := range append(page, everywhere...) {
		if a.Rune(s.key, tcell.ModAlt) || !a.Typing() && a.Rune(s.key, 0) {
			s.do()
			return
		}
	}
	switch {
	case a.Key(tcell.KeyCtrlF, tcell.ModCtrl):
		a.Focus("nav/search")
	case a.Key(tcell.KeyLeft, tcell.ModAlt), !a.Typing() && a.Rune("H", 0):
		a.step(-1)
	case a.Key(tcell.KeyRight, tcell.ModAlt), !a.Typing() && a.Rune("L", 0):
		a.step(1)
	case !a.Typing() && (a.Rune("gt", 0) || a.Rune("gT", 0)), a.Key(tcell.KeyTab, tcell.ModCtrl), a.Key(tcell.KeyTab, tcell.ModCtrl|tcell.ModShift):
		if a.route().page == "characters" {
			a.visit(route{page: "chats"})
		} else {
			a.visit(route{page: "characters"})
		}
	case a.Key(tcell.KeyEscape, 0):
		r := a.route()
		switch typing := a.Typing(); {
		case r.page == "chats" && r.id != "", typing && r.page != "characters" && r.page != "chats":
			a.Blur()
		case r.page == "characters" || r.page == "chats":
			a.FocusHome()
		case a.at > 0:
			a.step(-1)
		default:
			a.visit(route{page: "characters"})
		}
	}
}

// helpDialog lists all keys. What is in it can also be clicked.
type helpDialog struct{ app *App }

func (a *App) help() { a.dialogs = append(a.dialogs, &helpDialog{a}) }

func (d *helpDialog) draw() {
	a := d.app
	page, everywhere := a.shortcuts()
	if a.Modal("help", 72, len(page)+len(everywhere)+28, func(c *ui.Column) {
		const keys = 22
		list := func(heading string, shortcuts []shortcut) {
			if len(shortcuts) == 0 {
				return
			}
			c.Heading(heading)
			for _, s := range shortcuts {
				r := c.Row(1)
				if a.row("help/"+s.key, r, false) {
					a.close(d)
					s.do()
				}
				a.Print(r.X+2, r.Y, s.key, ui.Style{Color: a.Theme.Primary, Bold: true})
				a.Print(r.X+keys, r.Y, ui.Truncate(s.label, r.W-keys), ui.Style{Color: a.Theme.BaseContent})
			}
			c.Gap(1)
		}
		list(m("tui_help_page"), page)
		list(m("tui_help_everywhere"), everywhere)
		c.Faint(m("tui_help_typing"))
		c.Gap(1)
		for _, line := range []struct{ keys, about string }{
			{"↑ ↓ ← →  h j k l", "tui_help_move"}, {"Tab  Shift+Tab", "tui_help_tab"}, {"Enter  Space", "tui_help_enter"},
			{"Escape", "tui_help_escape"}, {"Page Up  Page Down", "tui_help_scroll"}, {"Ctrl+D  Ctrl+U", "tui_help_half"}, {"gg  G", "tui_help_ends"},
			{"Alt+←  Alt+→  H  L", "tui_help_history"}, {"gt", "tui_help_tabs"},
			{"Alt+Enter", "tui_help_line"}, {"Ctrl+E", "tui_help_editor"}, {"Ctrl+A  Ctrl+C  Ctrl+X", "tui_help_copy"}, {"Ctrl+Z  Ctrl+Y", "tui_help_undo"},
		} {
			a.Print(c.X+2, c.Y, line.keys, ui.Style{Color: a.Theme.BaseContent, Bold: true})
			text := &ui.Column{UI: a.UI, X: c.X + 26, Y: c.Y, W: c.W - 26}
			text.Label(m(line.about))
			c.Y = text.Y
		}
		c.Gap(1)
		if a.Vim {
			c.Faint(m("tui_help_vim"))
			c.Gap(1)
		}
		flow := c.Flow()
		if flow.Button("help/close", m("char_form_tag_guidelines_got_it"), ui.Primary) {
			a.close(d)
		}
		if flow.Button("help/about", m("tui_about"), ui.Plain) {
			a.close(d)
			a.visit(route{page: "about"})
		}
		flow.End()
	}) {
		a.close(d)
	}
}

// drawHints shows the keys that fit, which can also be clicked.
func (a *App) drawHints(r ui.Rect) {
	page, everywhere := a.shortcuts()
	x, end := r.X, r.X+r.W
	hint := func(key, label string, do func()) bool {
		label = " " + label
		w := ui.Width(key) + ui.Width(label)
		if x+w > end {
			return false
		}
		place := ui.Rect{X: x, Y: r.Y, W: w, H: 1}
		at := x + a.Print(x, r.Y, key, ui.Style{Color: a.Theme.Primary, Bold: true})
		a.Print(at, r.Y, label, ui.Style{Color: a.Theme.Faint()})
		x += w + 2
		if a.Clicked(place) {
			do()
		}
		return true
	}
	before := ""
	if a.Typing() {
		label, escape := m("tui_key_stop_typing"), a.Blur
		switch mode := a.Mode(); mode {
		case "normal", "visual":
			x += a.Print(x, r.Y, m("tui_mode_"+mode), ui.Style{Color: a.Theme.Accent, Bold: true}) + 2
			if mode == "visual" {
				label, escape = m("tui_key_normal_mode"), a.Normal
			} else {
				hint("i", m("tui_key_write"), a.Insert)
			}
		case "insert":
			if a.EscapeStays() {
				label, escape = m("tui_key_normal_mode"), a.Normal
			}
		}
		hint("Esc", label, escape)
		before = "Alt+"
	}
	if !hint("Tab", m("tui_key_next_area"), a.NextGroup) {
		return
	}
	for _, s := range append(page, everywhere[:3]...) {
		if !hint(before+s.key, s.label, s.do) {
			return
		}
	}
}
