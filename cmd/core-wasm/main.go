//go:build js && wasm

// Command core-wasm runs the core inside the web app's worker.
package main

import (
	"syscall/js"

	"charshare/core/api"
	"charshare/core/store"
)

func main() {
	core := api.New(func() (store.Store, error) { return browserStore{js.Global().Get("coreStorage")}, nil }, browserKDF)
	js.Global().Set("coreCall", js.FuncOf(func(_ js.Value, args []js.Value) any {
		id, operation, input := args[0], args[1].String(), []byte(args[2].String())
		// Waiting for a promise in the callback itself would deadlock.
		go func() {
			output, err := core.Call(operation, input)
			if err != nil {
				js.Global().Call("coreReply", id, js.Undefined(), err.Error())
				return
			}
			js.Global().Call("coreReply", id, string(output))
		}()
		return nil
	}))
	js.Global().Call("coreReady")
	select {}
}
