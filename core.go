package main

import (
	"sync"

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

// coreEvent tells the frontend that a CoreCall, whose ID it carries, has
// reported progress. What it is comes from CoreEvents, as large Wails events
// can crash the webview.
const coreEvent = "core:event"

// coreEvents holds progress until the frontend gets it.
type coreEvents struct {
	mu     sync.Mutex
	byCall map[string][]string
}

// add reports whether the frontend needs to be told.
func (e *coreEvents) add(id string, event []byte) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.byCall == nil {
		e.byCall = map[string][]string{}
	}
	e.byCall[id] = append(e.byCall[id], string(event))
	return len(e.byCall[id]) == 1
}

func (e *coreEvents) take(id string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	events := e.byCall[id]
	delete(e.byCall, id)
	return events
}

// CoreCall runs a core operation natively, where the web build uses WASM.
// With listen, its progress has to be taken from CoreEvents, once more after
// it's done. Returns (output JSON, error message).
func (a *App) CoreCall(id, operation, input string, listen bool) (string, string) {
	output, err := a.core.Call(id, operation, []byte(input), func(event []byte) {
		if listen && a.coreEvents.add(id, event) {
			a.app.Event.Emit(coreEvent, id)
		}
	})
	if err != nil {
		return "", err.Error()
	}
	return string(output), ""
}

// CoreEvents returns the JSON of each progress report of a CoreCall since the
// last time.
func (a *App) CoreEvents(id string) []string { return a.coreEvents.take(id) }

// CoreCancel asks a running CoreCall to stop. Returns false if it isn't
// running.
func (a *App) CoreCancel(id string) bool { return a.core.Cancel(id) }
