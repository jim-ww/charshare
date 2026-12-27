package tui

import "charshare/tui/ui"

type browser struct {
	app       *App
	query     string
	tags      []string
	searching bool
}

func (b *browser) show(route)                 {}
func (b *browser) search()                    {}
func (b *browser) leave()                     {}
func (b *browser) draw(ui.Rect)               {}
func newCharacterPage(a *App, id string) page { return &a.browser }
func newFormPage(a *App, id string) page      { return &a.browser }
func (a *App) showProfile(pubkey string)      {}

type settings struct{ tab string }

func (s *settings) draw()              {}
func (a *App) openSettings(tab string) {}

type mediaBackup struct{ app *App }
