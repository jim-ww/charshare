package main

import "charshare/core/api"

// CoreCall runs a core operation natively, where the web build uses WASM.
// Returns (output JSON, error message).
func (a *App) CoreCall(operation, input string) (string, string) {
	output, err := api.Call(operation, []byte(input))
	if err != nil {
		return "", err.Error()
	}
	return string(output), ""
}
