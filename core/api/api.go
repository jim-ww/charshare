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
	"charshare/core/backup"
	"charshare/core/card"
	"charshare/core/data"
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

type nothing struct{}

// Core runs operations on one data store.
type Core struct {
	operations map[string]operation
	platform   Platform

	mu        sync.Mutex
	*Services // nil until opened

	runningMu sync.Mutex
	running   map[string]context.CancelFunc
}

// Platform is what the core needs from the system it runs on.
type Platform struct {
	// OpenStore is called when data is first needed, and again on the next use
	// if it fails.
	OpenStore func() (store.Store, error)
	KDF       vault.KDF
	GCM       vault.GCM // nil for Go's own
	FetchAI   ai.Fetch
	Engine    ai.Engine // nil if models can't run on this device
	DialRelay nostr.Dial
	Network   *network.Policy
}

// Services are the parts of the core, for frontends that are written in Go.
type Services struct {
	Vault  *vault.Vault
	Data   *data.Data
	AI     *ai.AI
	Social *social.Client
	Backup *backup.Backup
}

func Open(platform Platform) (*Services, error) {
	s, err := platform.OpenStore()
	if err != nil {
		return nil, err
	}
	v, err := vault.OpenWith(s, platform.KDF, platform.GCM)
	if err != nil {
		if closer, ok := s.(io.Closer); ok {
			closer.Close()
		}
		return nil, err
	}
	d := data.New(v)
	policy := platform.Network
	pool := nostr.NewPool(platform.DialRelay,
		func() error { return policy.Allow(network.Read) },
		func() error { return policy.Allow(network.Publish) })
	policy.OnChange(pool.Disconnect)
	client := social.New(d, pool)
	return &Services{
		Vault: v, Data: d, Social: client,
		AI:     &ai.AI{Data: d, Fetch: ai.Starting(platform.Engine, platform.FetchAI), Engine: platform.Engine, Network: policy},
		Backup: &backup.Backup{Data: d, Social: client},
	}, nil
}

func New(platform Platform) *Core {
	c := &Core{platform: platform, running: map[string]context.CancelFunc{}}
	c.operations = map[string]operation{
		"card.parseJSON": wrap(func(in string) (card.Draft, error) { return card.ParseJSON([]byte(in)) }),
		"card.parsePNG":  wrap(card.ParsePNG),
		"card.embedPNG": wrap(func(in embedCardInput) ([]byte, error) {
			return card.EmbedPNG(in.Image, in.Card)
		}),
		// Takes any file that a character can be imported from.
		"card.parseFile": wrap(backup.ParseCharacter),
		"card.parseSiteChat": wrap(func(body string) (card.SiteChat, error) {
			return card.ParseSiteChat([]byte(body))
		}),
		"share.encode": wrap(share.Encode),
		"share.decode": wrap(share.Decode),
		// The ID in a link to a character, or "" for other text.
		"share.characterId": wrap(func(text string) (string, error) { return share.CharacterID(text), nil }),
	}
	maps.Copy(c.operations, c.storageOperations())
	maps.Copy(c.operations, c.dataOperations())
	maps.Copy(c.operations, c.aiOperations())
	maps.Copy(c.operations, c.socialOperations())
	maps.Copy(c.operations, c.characterOperations())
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
	if c.Services != nil {
		return nil
	}
	services, err := Open(c.platform)
	if err != nil {
		return err
	}
	c.Services = services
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
