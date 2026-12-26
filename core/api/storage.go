package api

import (
	"encoding/json/jsontext"
	"errors"

	"charshare/core/vault"
)

type setInput struct {
	Key   string         `json:"key"`
	Value jsontext.Value `json:"value"`
}

type changePassphraseInput struct {
	Current string `json:"current"`
	Next    string `json:"next"`
}

// withStore opens the store before running f.
func withStore[In, Out any](c *Core, f func(In) (Out, error)) operation {
	return wrap(func(in In) (Out, error) {
		if err := c.open(); err != nil {
			var none Out
			return none, err
		}
		return f(in)
	})
}

func (c *Core) storageOperations() map[string]operation {
	return map[string]operation{
		"storage.status": withStore(c, func(nothing) (vault.Status, error) {
			return c.vault.Status()
		}),
		// Returns null if the key doesn't exist.
		"storage.get": withStore(c, func(key string) (jsontext.Value, error) {
			var value jsontext.Value
			_, err := c.vault.Get(key, &value)
			return value, err
		}),
		"storage.set": withStore(c, func(in setInput) (nothing, error) {
			if len(in.Value) == 0 {
				return nothing{}, errors.New("no value to save")
			}
			return nothing{}, c.vault.Set(in.Key, in.Value)
		}),
		"storage.delete":  withStore(c, func(key string) (nothing, error) { return nothing{}, c.vault.Delete(key) }),
		"storage.unlock":  withStore(c, func(passphrase string) (nothing, error) { return nothing{}, c.vault.Unlock(passphrase) }),
		"storage.encrypt": withStore(c, func(passphrase string) (nothing, error) { return nothing{}, c.vault.Enable(passphrase) }),
		"storage.decrypt": withStore(c, func(passphrase string) (nothing, error) { return nothing{}, c.vault.Disable(passphrase) }),
		"storage.changePassphrase": withStore(c, func(in changePassphraseInput) (nothing, error) {
			return nothing{}, c.vault.ChangePassphrase(in.Current, in.Next)
		}),
		"storage.import": withStore(c, func(documents map[string]jsontext.Value) (nothing, error) {
			return nothing{}, c.vault.Import(documents)
		}),
	}
}
