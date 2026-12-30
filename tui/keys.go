package tui

import (
	"slices"
	"strings"

	"github.com/gdamore/tcell/v3"

	"charshare/tui/ui"
)

// shortcut is something to do with a single key, or with Alt and that key
// while typing.
type shortcut struct {
	key, label string
	do         func()
	combo      string // also works everywhere, such as "ctrl+e"
}

// name is what to press now.
func (s shortcut) name(typing bool) string {
	switch {
	case s.key == "", typing && s.combo != "" && s.combo != "ctrl+h" && !strings.HasPrefix(s.combo, "ctrl+shift+"):
		// Many terminals can't tell the others from different keys.
		return caret(s.combo)
	case typing && len(s.key) == 1 && s.key != strings.ToLower(s.key):
		return "Alt+Shift+" + s.key
	case typing && len(s.key) == 1:
		return "Alt+" + s.key
	}
	return s.key
}

// caret writes "ctrl+shift+d" as "^Shift+D".
func caret(combo string) string {
	parts := strings.Split(strings.TrimPrefix(combo, "ctrl+"), "+")
	for i, part := range parts {
		if part != "" {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	return "^" + strings.Join(parts, "+")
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
	everywhere = []shortcut{
		{"/", m("tui_key_search"), func() { a.Focus("nav/search") }, "ctrl+/"},
		{"?", m("tui_key_help"), a.help, "ctrl+h"},
		{"q", m("tui_key_quit"), a.askToQuit, ""},
		{"1", m("navbar_nav_characters"), func() { a.visit(route{page: "characters"}) }, ""},
		{"2", m("navbar_nav_chats"), func() { a.visit(route{page: "chats"}) }, ""},
		{"\\", m("tui_key_chat_list"), a.focusChats, "ctrl+\\"},
		{"n", m("tui_key_new"), func() { a.visit(route{page: "new"}) }, ""},
		{"s", m("navbar_account_settings"), func() { a.openSettings("") }, ""},
		{"r", m("tui_key_refresh"), a.refresh, ""},
	}
	// The page comes first where both use a letter.
	return page, slices.DeleteFunc(everywhere, func(s shortcut) bool {
		return slices.ContainsFunc(page, func(p shortcut) bool { return p.key == s.key })
	})
}

func (a *App) askToQuit() {
	a.confirm(confirmation{title: m("tui_quit_question"), confirm: m("tui_quit"), combo: "ctrl+c", then: func(answer answer) {
		if answer == confirmed {
			a.leave(a.Quit)
		}
	}})
}

// combos handles the keys that text fields don't get.
func (a *App) combos() {
	if !a.Pressed() {
		return
	}
	page, everywhere := a.shortcuts()
	for _, s := range append(page, everywhere...) {
		if s.combo != "" && a.Combo(s.combo) {
			s.do()
			return
		}
	}
	switch { // other ways in which terminals report them
	case a.Hit("ctrl+_", "ctrl+shift+/", "ctrl+?", "ctrl+shift+?"):
		a.Focus("nav/search")
	case a.Hit("ctrl+shift+\\", "ctrl+shift+|", "ctrl+|"):
		a.changeView(func(v *viewSettings) { v.HideChats = !v.HideChats })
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
	case a.phase != ready || !a.Pressed():
		return
	}
	page, everywhere := a.shortcuts()
	for _, s := range append(page, everywhere...) {
		if s.key == "" {
			continue
		}
		if a.Rune(s.key, tcell.ModAlt) || !a.Typing() && a.Rune(s.key, 0) {
			s.do()
			return
		}
	}
	switch {
	case a.Hit("ctrl+c"): // there is nothing to copy
		a.askToQuit()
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
		case r.page == "chats" && r.id != "" && !a.HasFocus():
			a.focusChats()
		case r.page == "chats" && r.id != "" && strings.HasPrefix(a.Current(), "chats/"):
			// There is nothing further back.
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
type helpDialog struct {
	app              *App
	page, everywhere []shortcut // where the keyboard was
}

func (a *App) help() {
	page, everywhere := a.shortcuts()
	a.dialogs = append(a.dialogs, &helpDialog{a, page, everywhere})
}

func (d *helpDialog) draw() {
	a, page, everywhere := d.app, d.page, d.everywhere
	if a.Modal("help", 72, len(page)+len(everywhere)+38, func(c *ui.Column) {
		const keys = 22
		list := func(heading string, shortcuts []shortcut) {
			if len(shortcuts) == 0 {
				return
			}
			c.Heading(heading)
			for _, s := range shortcuts {
				r := c.Row(1)
				if a.row("help/"+s.label, r, false) {
					a.close(d)
					s.do()
				}
				name := s.name(false)
				if s.key != "" && s.combo != "" {
					name += "  " + caret(s.combo)
				}
				a.Print(r.X+2, r.Y, name, ui.Style{Color: a.Theme.Primary, Bold: true})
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
			{"Alt+Enter", "tui_help_line"}, {"^G", "tui_help_editor"}, {"^A  ^C  ^X", "tui_help_copy"}, {"^Z  ^Shift+Z", "tui_help_undo"},
			{"^S", "tui_help_stop"}, {"^K  ^J", "tui_help_messages"}, {"^P  ^N", "tui_help_sent"}, {"^U  ^D  ^End", "tui_help_scroll_chat"}, {"^`  ^Space", "tui_help_expand"},
			{"^Shift+E  ^Shift+Y", "tui_help_draft"}, {"^Shift+\\", "tui_help_sidebar"}, {"^C", "tui_help_quit"},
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

// inNavBar reports whether the keyboard is there, and not on anything in the
// page that keys could be about.
func (a *App) inNavBar() bool { return strings.HasPrefix(a.Current(), "nav/") }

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
		at := x + a.Print(x, r.Y, key, ui.Style{Color: a.Theme.Readable(a.Theme.Primary, a.Theme.Base200), Bold: true})
		a.Print(at, r.Y, label, ui.Style{Color: a.Theme.Readable(a.Theme.Faint(), a.Theme.Base200)})
		x += w + 2
		if a.Clicked(place) {
			do()
		}
		return true
	}
	typing := a.Typing()
	name := func(s shortcut) string {
		if a.Edits(s.combo) {
			s.combo = ""
		}
		return s.name(typing)
	}
	if typing {
		label, escape := m("tui_key_stop_typing"), a.Blur
		switch mode := a.Mode(); mode {
		case "normal", "visual":
			x += a.Print(x, r.Y, m("tui_mode_"+mode), ui.Style{Color: a.Theme.Readable(a.Theme.Accent, a.Theme.Base200), Bold: true}) + 2
			if mode == "visual" {
				label, escape = m("tui_key_normal_mode"), a.Normal
			} else {
				hint("i", m("tui_key_type"), a.Insert)
			}
		case "insert":
			if a.EscapeStays() {
				label, escape = m("tui_key_normal_mode"), a.Normal
			}
		}
		hint("Esc", label, escape)
		hint("Alt+?", m("tui_key_help"), a.help)
	}
	if len(page) > 0 { // the most important one
		if s := page[0]; !hint(name(s), s.label, s.do) {
			return
		}
		page = page[1:]
	}
	if !hint("Tab", m("tui_key_next_area"), a.NextGroup) {
		return
	}
	for _, s := range append(page, everywhere[:min(3, len(everywhere))]...) {
		if typing && s.key == "?" {
			continue
		}
		if !hint(name(s), s.label, s.do) {
			return
		}
	}
}
