package api

import (
	"encoding/json/jsontext"
	"errors"
	"time"

	"charshare/core/data"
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

// stopOthers cancels all calls, as they could save something later, and waits
// for all but the one it runs in.
func (c *Core) stopOthers() error {
	for range 1000 {
		c.runningMu.Lock()
		for _, cancel := range c.running {
			cancel()
		}
		others := len(c.running) - 1
		c.runningMu.Unlock()
		if others == 0 {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("something else is still being saved")
}

func (c *Core) storageOperations() map[string]operation {
	return map[string]operation{
		"storage.status": withStore(c, func(nothing) (vault.Status, error) {
			return c.Vault.Status()
		}),
		// Returns null if the key doesn't exist.
		"storage.get": withStore(c, func(key string) (jsontext.Value, error) {
			var value jsontext.Value
			_, err := c.Vault.Get(key, &value)
			return value, err
		}),
		"storage.set": withStore(c, func(in setInput) (nothing, error) {
			if len(in.Value) == 0 {
				return nothing{}, errors.New("no value to save")
			}
			if in.Key == data.OldChatsKey {
				return nothing{}, c.Data.ReplaceChats(in.Value)
			}
			return nothing{}, c.Vault.Set(in.Key, in.Value)
		}),
		"storage.delete": withStore(c, func(key string) (nothing, error) {
			if key == data.OldChatsKey {
				return nothing{}, c.Data.DeleteAllChats()
			}
			return nothing{}, c.Vault.Delete(key)
		}),
		"storage.unlock":  withStore(c, func(passphrase string) (nothing, error) { return nothing{}, c.Vault.Unlock(passphrase) }),
		"storage.encrypt": withStore(c, func(passphrase string) (nothing, error) { return nothing{}, c.Vault.Enable(passphrase) }),
		"storage.decrypt": withStore(c, func(passphrase string) (nothing, error) { return nothing{}, c.Vault.Disable(passphrase) }),
		"storage.changePassphrase": withStore(c, func(in changePassphraseInput) (nothing, error) {
			return nothing{}, c.Vault.ChangePassphrase(in.Current, in.Next)
		}),
		// Deletes everything, also while locked.
		"storage.erase": withStore(c, func(nothing) (nothing, error) {
			if err := c.stopOthers(); err != nil {
				return nothing{}, err
			}
			return nothing{}, c.Vault.Erase()
		}),
		"storage.import": withStore(c, func(documents map[string]jsontext.Value) (nothing, error) {
			return nothing{}, c.Vault.Import(documents)
		}),
	}
}
