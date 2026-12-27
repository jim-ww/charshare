package tui

import "errors"

type settings struct{ tab string }

func (s *settings) draw()              {}
func (s *settings) load()              {}
func (a *App) openSettings(tab string) {}

type imageBackup struct{ app *App }

func readImageBackup(address string) ([]byte, error) { return nil, errors.New("no backup") }
