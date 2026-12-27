package ui

import (
	"strings"

	"github.com/gdamore/tcell/v3"
)

var keyNames = map[tcell.Key]string{
	tcell.KeyUp: "up", tcell.KeyDown: "down", tcell.KeyLeft: "left", tcell.KeyRight: "right",
	tcell.KeyHome: "home", tcell.KeyEnd: "end", tcell.KeyEnter: "enter", tcell.KeyEscape: "esc",
}

// keyName is a key as in "ctrl+shift+d", or "" if it has no name here.
// Terminals differ in how they report the ones with Ctrl.
func keyName(k *tcell.EventKey) string {
	name, mod := keyNames[k.Key()], k.Modifiers()
	switch key := k.Key(); {
	case key >= tcell.KeyCtrlA && key <= tcell.KeyCtrlZ:
		name, mod = string(rune('a'+key-tcell.KeyCtrlA)), mod|tcell.ModCtrl
	case key == tcell.KeyRune && mod&(tcell.ModCtrl|tcell.ModAlt) != 0:
		name = strings.ToLower(k.Str())
	case key == tcell.KeyRune:
		name, mod = k.Str(), 0
	}
	if name == "" {
		return ""
	}
	for _, m := range []struct {
		mod  tcell.ModMask
		name string
	}{{tcell.ModShift, "shift+"}, {tcell.ModAlt, "alt+"}, {tcell.ModCtrl, "ctrl+"}} {
		if mod&m.mod != 0 {
			name = m.name + name
		}
	}
	return name
}

// Hit reports whether one of these keys was just pressed, such as
// "ctrl+shift+d" or "up". Used before a widget is drawn, it's not for the
// widget anymore.
func (u *UI) Hit(names ...string) bool {
	if u.in.key == nil || !u.active() || u.menuWasOpen {
		return false
	}
	pressed := keyName(u.in.key)
	for _, name := range names {
		if name != "" && name == pressed {
			u.in.key = nil
			return true
		}
	}
	return false
}
