//go:build js && wasm

// Command core-wasm runs the core inside the web app's worker.
package main

import (
	"syscall/js"

	"charshare/core/api"
)

func main() {
	js.Global().Set("coreCall", js.FuncOf(func(_ js.Value, args []js.Value) any {
		output, err := api.Call(args[0].String(), []byte(args[1].String()))
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return map[string]any{"output": string(output)}
	}))
	js.Global().Call("coreReady")
	select {}
}
