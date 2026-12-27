package main

import (
	"charshare/core/ai"
	"charshare/core/api"
	"charshare/core/network"
	"charshare/core/nostr"
	"charshare/core/store"
	"charshare/core/vault"
)

func newCore() *api.Core {
	policy := network.NewPolicy(network.Settings{Mode: network.Full})
	return api.New(api.Platform{
		OpenStore: func() (store.Store, error) {
			dir, err := store.DefaultDir()
			if err != nil {
				return nil, err
			}
			return store.OpenFile(dir)
		},
		KDF:       vault.NativeKDF,
		FetchAI:   ai.HTTPFetch(policy.Client(network.AI)),
		DialRelay: nostr.NativeDial(policy.Client(network.Read)),
		Network:   policy,
	})
}

// coreEvent reports progress of a CoreCall.
const coreEvent = "core:event"

type coreEventPayload struct {
	ID    string `json:"id"`
	Event string `json:"event"` // JSON
}

// CoreCall runs a core operation natively, where the web build uses WASM.
// Returns (output JSON, error message).
func (a *App) CoreCall(id, operation, input string) (string, string) {
	output, err := a.core.Call(id, operation, []byte(input), func(event []byte) {
		a.app.Event.Emit(coreEvent, coreEventPayload{id, string(event)})
	})
	if err != nil {
		return "", err.Error()
	}
	return string(output), ""
}

// CoreCancel asks a running CoreCall to stop. Returns false if it isn't
// running.
func (a *App) CoreCancel(id string) bool { return a.core.Cancel(id) }
