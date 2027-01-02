// Package native has what the desktop apps need from the system.
package native

import (
	"charshare/core/ai"
	"charshare/core/api"
	"charshare/core/network"
	"charshare/core/nostr"
	"charshare/core/store"
	"charshare/core/vault"
)

// Platform keeps data in the user's data folder, and connects to where policy
// allows. Its engine has to be stopped in the end.
func Platform(policy *network.Policy) api.Platform {
	return api.Platform{
		OpenStore: func() (store.Store, error) {
			dir, err := store.DefaultDir()
			if err != nil {
				return nil, err
			}
			return store.OpenFile(dir)
		},
		KDF:       vault.NativeKDF,
		FetchAI:   ai.HTTPFetch(policy.Client(network.AI)),
		Engine:    NewOllama(policy),
		DialRelay: nostr.NativeDial(policy.Client(network.Read)),
		Network:   policy,
	}
}
