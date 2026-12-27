// Package api exposes the core as named operations taking and returning JSON,
// for frontends that can't call Go directly.
package api

import (
	"context"
	"fmt"
	"io"
	"maps"
	"sync"

	"charshare/core/ai"
	"charshare/core/card"
	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/network"
	"charshare/core/nostr"
	"charshare/core/share"
	"charshare/core/social"
	"charshare/core/store"
	"charshare/core/vault"
)

// operation reports progress with emit, if it has any.
type operation func(ctx context.Context, input []byte, emit func(event []byte)) ([]byte, error)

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
	platform   Platform

	mu     sync.Mutex
	vault  *vault.Vault // nil until opened
	data   *data.Data
	ai     *ai.AI
	social *social.Client

	runningMu sync.Mutex
	running   map[string]context.CancelFunc
}

// Platform is what the core needs from the system it runs on.
type Platform struct {
	// OpenStore is called when data is first needed, and again on the next use
	// if it fails.
	OpenStore func() (store.Store, error)
	KDF       vault.KDF
	FetchAI   ai.Fetch
	DialRelay nostr.Dial
	Network   *network.Policy
}

func New(platform Platform) *Core {
	c := &Core{platform: platform, running: map[string]context.CancelFunc{}}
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
	maps.Copy(c.operations, c.aiOperations())
	maps.Copy(c.operations, c.socialOperations())
	return c
}

// Call runs an operation. Byte slices are base64 strings in the JSON. The ID,
// unique among running calls, is for Cancel.
func (c *Core) Call(id, name string, input []byte, emit func(event []byte)) (output []byte, err error) {
	op, ok := c.operations[name]
	if !ok {
		return nil, fmt.Errorf("unknown operation %q", name)
	}
	defer func() {
		if r := recover(); r != nil {
			output, err = nil, fmt.Errorf("%s: internal error: %v", name, r)
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	c.runningMu.Lock()
	c.running[id] = cancel
	c.runningMu.Unlock()
	defer func() {
		c.runningMu.Lock()
		delete(c.running, id)
		c.runningMu.Unlock()
		cancel()
	}()
	return op(ctx, input, emit)
}

// Cancel asks a call to stop early. The call still returns, once it has saved
// what it has so far. Cancel returns false if there is no such call.
func (c *Core) Cancel(id string) bool {
	c.runningMu.Lock()
	defer c.runningMu.Unlock()
	cancel, ok := c.running[id]
	if ok {
		cancel()
	}
	return ok
}

func (c *Core) open() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.vault != nil {
		return nil
	}
	s, err := c.platform.OpenStore()
	if err != nil {
		return err
	}
	v, err := vault.Open(s, c.platform.KDF)
	if err != nil {
		if closer, ok := s.(io.Closer); ok {
			closer.Close()
		}
		return err
	}
	c.vault, c.data = v, data.New(v)
	c.ai = &ai.AI{Data: c.data, Fetch: c.platform.FetchAI}
	policy := c.platform.Network
	pool := nostr.NewPool(c.platform.DialRelay,
		func() error { return policy.Allow(network.Read) },
		func() error { return policy.Allow(network.Publish) })
	policy.OnChange(pool.Disconnect)
	c.social = social.New(c.data, pool)
	return nil
}

func wrap[In, Out any](f func(In) (Out, error)) operation {
	return wrapCall(func(_ context.Context, in In, _ func([]byte)) (Out, error) { return f(in) })
}

func wrapCall[In, Out any](f func(context.Context, In, func(event []byte)) (Out, error)) operation {
	return func(ctx context.Context, input []byte, emit func([]byte)) ([]byte, error) {
		var in In
		if err := jsonx.Unmarshal(input, &in); err != nil {
			return nil, fmt.Errorf("invalid input: %w", err)
		}
		out, err := f(ctx, in, emit)
		if err != nil {
			return nil, err
		}
		return jsonx.Marshal(out)
	}
}
