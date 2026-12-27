package tui

import (
	"errors"

	"charshare/core/vault"
	"charshare/tui/ui"
)

type unlockForm struct {
	passphrase string
	remember   bool
	busy       bool
	failure    string
}

func (a *App) drawUnlock() {
	screen, f := a.Screen(), &a.unlock
	w := min(50, screen.W)
	box := ui.Rect{X: (screen.W - w) / 2, Y: max((screen.H-12)/2, 0), W: w, H: 12}
	a.Box(box, a.Theme.Base200, a.Theme.Border())
	c := a.Column(box.Inset(2, 1))
	c.Heading(m("unlock_gate_title"))
	c.Faint(m("unlock_gate_body"))
	c.Gap(1)
	_, entered := a.Edit("unlock/passphrase", c.Row(1), &f.passphrase, ui.Field{Placeholder: m("unlock_gate_placeholder"), Password: true, Submit: true})
	c.Gap(1)
	if !a.keychainOff {
		c.Checkbox("unlock/remember", m("unlock_gate_remember"), &f.remember)
	}
	c.Error(f.failure)
	c.Gap(1)
	look := ui.Primary
	if f.passphrase == "" || f.busy {
		look = ui.Disabled
	}
	if c.Flow().Button("unlock/go", m("unlock_gate_unlock"), look) || entered && look == ui.Primary {
		a.tryUnlock()
	}
}

func (a *App) tryUnlock() {
	f := &a.unlock
	f.busy, f.failure = true, ""
	passphrase, remember := f.passphrase, f.remember && !a.keychainOff
	stored(a, func() (struct{}, error) {
		err := a.Vault.Unlock(passphrase)
		if err == nil && remember {
			a.keychain.Save(passphrase) // not having to type it is only a convenience
		}
		return struct{}{}, err
	}, func(_ struct{}, err error) {
		f.busy = false
		switch {
		case errors.Is(err, vault.ErrPassphrase):
			f.failure = m("unlock_gate_wrong_passphrase")
		case err != nil:
			f.failure = err.Error()
		default:
			f.passphrase = ""
			a.phase = opening
			a.load(func(err error) { a.phase, a.failure = failed, m("storage_open_failed", "message", err.Error()) })
		}
	})
}
