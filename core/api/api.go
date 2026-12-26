// Package api exposes the core as named operations taking and returning JSON,
// for frontends that can't call Go directly.
package api

import (
	"fmt"
	"io"
	"maps"
	"sync"

	"charshare/core/card"
	"charshare/core/data"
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

type nothing struct{}

// Core runs operations on one data store.
type Core struct {
	operations map[string]operation
	openStore  func() (store.Store, error)
	kdf        vault.KDF

	mu    sync.Mutex
	vault *vault.Vault // nil until opened
	data  *data.Data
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
	}
	maps.Copy(c.operations, c.storageOperations())
	maps.Copy(c.operations, c.dataOperations())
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

func (c *Core) open() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.vault != nil {
		return nil
	}
	s, err := c.openStore()
	if err != nil {
		return err
	}
	v, err := vault.Open(s, c.kdf)
	if err != nil {
		if closer, ok := s.(io.Closer); ok {
			closer.Close()
		}
		return err
	}
	c.vault, c.data = v, data.New(v)
	return nil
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
