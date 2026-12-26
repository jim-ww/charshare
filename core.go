package main

import (
	"charshare/core/api"
	"charshare/core/store"
	"charshare/core/vault"
)

func newCore() *api.Core {
	return api.New(func() (store.Store, error) {
		dir, err := store.DefaultDir()
		if err != nil {
			return nil, err
		}
		return store.OpenFile(dir)
	}, vault.NativeKDF)
}

// CoreCall runs a core operation natively, where the web build uses WASM.
// Returns (output JSON, error message).
func (a *App) CoreCall(operation, input string) (string, string) {
	output, err := a.core.Call(operation, []byte(input))
	if err != nil {
		return "", err.Error()
	}
	return string(output), ""
}
