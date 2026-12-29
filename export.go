package main

import (
	"encoding/base64"
	"os"
)

// SaveFile opens a native "Save As" dialog defaulting to filename, then
// writes base64Data to the chosen path. This exists because the webview's
// usual `<a download>`/blob-URL trick has no browser chrome to catch the
// download in Wails' Linux webkit backend, so it silently does nothing.
// Returns whether it was saved, which is false if the user canceled, and an
// error message on failure. The file may contain keys, so others can't read it.
func (a *App) SaveFile(filename string, base64Data string) (bool, string) {
	path, err := a.app.Dialog.SaveFile().SetFilename(filename).PromptForSingleSelection()
	if err != nil {
		return false, err.Error()
	}
	if path == "" {
		return false, ""
	}

	data, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return false, err.Error()
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return false, err.Error()
	}
	return true, ""
}
