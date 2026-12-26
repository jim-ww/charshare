// Package api exposes the core as named operations taking and returning JSON,
// for frontends that can't call Go directly.
package api

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"sync"

	"charshare/core/card"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/share"
	"charshare/core/store"
	"charshare/core/vault"
)

type operation func(input []byte) ([]byte, error)

type embedCardInput struct {
	Image []byte     `json:"image"`
	Card  card.Draft `json:"card"`
}

type exportBackupInput struct {
	Keyring identity.Keyring        `json:"keyring"`
	Profile *identity.ProfileFields `json:"profile"`
}

type setInput struct {
	Key   string         `json:"key"`
	Value jsontext.Value `json:"value"`
}

type changePassphraseInput struct {
	Current string `json:"current"`
	Next    string `json:"next"`
}

type nothing struct{}

// Core runs operations on one data store.
type Core struct {
	operations map[string]operation
	openStore  func() (store.Store, error)
	kdf        vault.KDF

	mu    sync.Mutex
	vault *vault.Vault
}

// New returns a core that calls openStore when data is first needed, and
// again on the next use if that fails.
func New(openStore func() (store.Store, error), kdf vault.KDF) *Core {
	c := &Core{openStore: openStore, kdf: kdf}
	c.operations = map[string]operation{
		"card.parseJSON": wrap(func(in string) (card.Draft, error) { return card.ParseJSON([]byte(in)) }),
		"card.parsePNG":  wrap(card.ParsePNG),
		"card.embedPNG": wrap(func(in embedCardInput) ([]byte, error) {
			return card.EmbedPNG(in.Image, in.Card)
		}),
		"identity.exportBackup": wrap(func(in exportBackupInput) (string, error) {
			return identity.ExportBackup(in.Keyring, in.Profile)
		}),
		"identity.parseBackup": wrap(identity.ParseBackup),
		"share.encode":         wrap(share.Encode),
		"share.decode":         wrap(share.Decode),
		"storage.status": withVault(c, func(v *vault.Vault, _ nothing) (vault.Status, error) {
			return v.Status()
		}),
		// Returns null if the key doesn't exist.
		"storage.get": withVault(c, func(v *vault.Vault, key string) (jsontext.Value, error) {
			var value jsontext.Value
			_, err := v.Get(key, &value)
			return value, err
		}),
		"storage.set": withVault(c, func(v *vault.Vault, in setInput) (nothing, error) {
			if len(in.Value) == 0 {
				return nothing{}, errors.New("no value to save")
			}
			return nothing{}, v.Set(in.Key, in.Value)
		}),
		"storage.delete":  withVault(c, func(v *vault.Vault, key string) (nothing, error) { return nothing{}, v.Delete(key) }),
		"storage.unlock":  withVault(c, func(v *vault.Vault, passphrase string) (nothing, error) { return nothing{}, v.Unlock(passphrase) }),
		"storage.encrypt": withVault(c, func(v *vault.Vault, passphrase string) (nothing, error) { return nothing{}, v.Enable(passphrase) }),
		"storage.decrypt": withVault(c, func(v *vault.Vault, passphrase string) (nothing, error) { return nothing{}, v.Disable(passphrase) }),
		"storage.changePassphrase": withVault(c, func(v *vault.Vault, in changePassphraseInput) (nothing, error) {
			return nothing{}, v.ChangePassphrase(in.Current, in.Next)
		}),
		"storage.import": withVault(c, func(v *vault.Vault, documents map[string]jsontext.Value) (nothing, error) {
			return nothing{}, v.Import(documents)
		}),
	}
	return c
}

// Call runs an operation. Byte slices are base64 strings in the JSON.
func (c *Core) Call(name string, input []byte) (output []byte, err error) {
	op, ok := c.operations[name]
	if !ok {
		return nil, fmt.Errorf("unknown operation %q", name)
	}
	defer func() {
		if r := recover(); r != nil {
			output, err = nil, fmt.Errorf("%s: internal error: %v", name, r)
		}
	}()
	return op(input)
}

func (c *Core) openVault() (*vault.Vault, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.vault != nil {
		return c.vault, nil
	}
	s, err := c.openStore()
	if err != nil {
		return nil, err
	}
	v, err := vault.Open(s, c.kdf)
	if err != nil {
		if closer, ok := s.(io.Closer); ok {
			closer.Close()
		}
		return nil, err
	}
	c.vault = v
	return v, nil
}

func withVault[In, Out any](c *Core, f func(*vault.Vault, In) (Out, error)) operation {
	return wrap(func(in In) (Out, error) {
		v, err := c.openVault()
		if err != nil {
			var none Out
			return none, err
		}
		return f(v, in)
	})
}

func wrap[In, Out any](f func(In) (Out, error)) operation {
	return func(input []byte) ([]byte, error) {
		var in In
		if err := jsonx.Unmarshal(input, &in); err != nil {
			return nil, fmt.Errorf("invalid input: %w", err)
		}
		out, err := f(in)
		if err != nil {
			return nil, err
		}
		return jsonx.Marshal(out)
	}
}
