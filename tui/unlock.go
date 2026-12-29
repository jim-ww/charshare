package tui

import (
	"errors"

	"charshare/core/vault"
	"charshare/native"
	"charshare/tui/ui"
)

type unlockForm struct {
	passphrase string
	reveal     bool
	remember   bool
	busy       bool
	failure    string
}

// revealLabel is for the button next to a passphrase.
func revealLabel(shown bool) string {
	if shown {
		return m("tui_hide_text")
	}
	return m("tui_show_text")
}

func (a *App) drawUnlock() {
	const field, height = "unlock/passphrase", 16
	screen, f := a.Screen(), &a.unlock
	w := min(60, screen.W)
	box := ui.Rect{X: (screen.W - w) / 2, Y: max((screen.H-height)/2, 0), W: w, H: height}
	a.Box(box, a.Theme.Base200, a.Theme.Border())
	c := a.Column(box.Inset(2, 1))
	c.Heading(m("unlock_gate_title"))
	c.Faint(m("unlock_gate_body"))
	c.Gap(1)
	r := c.Row(1)
	label := revealLabel(f.reveal)
	eye := ui.Rect{X: r.X + r.W - ui.ButtonWidth(label), Y: r.Y, W: ui.ButtonWidth(label), H: 1}
	r.W -= eye.W + 1
	_, entered := a.Edit(field, r, &f.passphrase, ui.Field{Placeholder: m("unlock_gate_placeholder"), Password: !f.reveal, Submit: true})
	if a.Button(field+"/eye", eye, label, ui.Plain) {
		f.reveal = !f.reveal
	}
	a.Explain(field+"/eye", m("passphrase_field_toggle_visibility"))
	if f.failure != "" {
		c.Error(f.failure)
	} else {
		c.Gap(1)
	}
	c.Gap(1)
	if !a.keychainOff {
		byKeyboard := a.Focused("unlock/remember")
		if c.Checkbox("unlock/remember", m("unlock_gate_remember"), &f.remember) && !byKeyboard {
			a.Focus(field) // so that Enter unlocks
		}
		c.Gap(1)
	}
	look := ui.Primary
	if f.passphrase == "" || f.busy {
		look = ui.Disabled
	}
	flow := c.Flow()
	unlock := flow.Button("unlock/go", m("unlock_gate_unlock"), look)
	if flow.Button("unlock/quit", m("tui_quit")+" (Ctrl+Q)", ui.Plain) {
		a.Quit()
	}
	flow.End()
	c.Gap(1)
	c.Faint(m("unlock_gate_forgotten"))
	if unlock || entered && look == ui.Primary {
		a.tryUnlock()
	}
}

func (a *App) tryUnlock() {
	f := &a.unlock
	f.busy, f.failure = true, ""
	passphrase, remember, keychain := f.passphrase, f.remember, !a.keychainOff
	stored(a, func() (struct{}, error) {
		err := a.Vault.Unlock(passphrase)
		if err == nil && keychain { // not having to type it is only a convenience
			native.SetRemembering(remember)
			if remember {
				a.keychain.Save(passphrase)
			}
		}
		return struct{}{}, err
	}, func(_ struct{}, err error) {
		f.busy = false
		switch {
		case errors.Is(err, vault.ErrPassphrase):
			f.passphrase, f.failure = "", m("unlock_gate_wrong_passphrase")
			a.Focus("unlock/passphrase")
		case err != nil:
			f.failure = err.Error()
		default:
			a.unlock = unlockForm{}
			a.phase = opening
			a.reload()
		}
	})
}
