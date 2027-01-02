//go:build js && wasm

// Command core-wasm runs the core inside the web app's worker.
package main

import (
	"syscall/js"

	"charshare/core/api"
	"charshare/core/network"
	"charshare/core/store"
	"charshare/core/vault"
)

func main() {
	platform := api.Platform{
		OpenStore: func() (store.Store, error) { return browserStore{js.Global().Get("coreStorage")}, nil },
		KDF:       vault.NativeKDF,
		FetchAI:   browserFetch,
		Engine:    newEngine(),
		DialRelay: browserDial,
		Network:   network.NewPolicy(network.Settings{Mode: network.Full}),
	}
	if hasWebCrypto() {
		platform.KDF, platform.GCM = browserKDF, browserGCM{}
	}
	core := api.New(platform)
	js.Global().Set("coreCall", js.FuncOf(func(_ js.Value, args []js.Value) any {
		id, operation, input := args[0].String(), args[1].String(), []byte(args[2].String())
		// Waiting for a promise in the callback itself would deadlock.
		go func() {
			output, err := core.Call(id, operation, input, func(event []byte) {
				js.Global().Call("coreEvent", id, string(event))
			})
			if err != nil {
				js.Global().Call("coreReply", id, js.Undefined(), err.Error())
				return
			}
			js.Global().Call("coreReply", id, string(output))
		}()
		return nil
	}))
	js.Global().Set("coreCancel", js.FuncOf(func(_ js.Value, args []js.Value) any {
		return core.Cancel(args[0].String())
	}))
	js.Global().Call("coreReady")
	select {}
}
