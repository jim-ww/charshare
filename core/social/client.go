// Package social is what the app does on Nostr.
package social

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/nostr"
)

const (
	profileKind   = 0     // NIP-01
	contactsKind  = 3     // NIP-02
	deletionKind  = 5     // NIP-09
	relayListKind = 10002 // NIP-65
)

// maxAuthorRelays limits how many relays an author can make us connect to.
// NIP-65 asks for lists of two to four per category.
const maxAuthorRelays = 5

type Client struct {
	Data *data.Data
	Pool *nostr.Pool
	Now  func() time.Time

	mu         sync.Mutex
	relayLists map[string]RelayList // by public key, for this session
	feed       *feed

	changeMu sync.Mutex // held while changing replaceable events
}

func New(d *data.Data, pool *nostr.Pool) *Client {
	return &Client{Data: d, Pool: pool, Now: time.Now, relayLists: map[string]RelayList{}}
}

// configuredRelays returns the user's relays. Without any, the app stays
// offline.
func (c *Client) configuredRelays() ([]string, error) {
	preferences, err := c.Data.Preferences()
	if err != nil {
		return nil, err
	}
	if len(preferences.Relays) == 0 {
		return nil, nostr.ErrNoRelays
	}
	return preferences.Relays, nil
}

// latest returns the current version of a replaceable event, or nil if there
// is none. missing lists relays that didn't answer, and might know better.
func (c *Client) latest(ctx context.Context, relays []string, filter nostr.Filter) (found *nostr.Event, missing []error, err error) {
	missing, err = c.Pool.Query(ctx, relays, filter, func(e nostr.Event) {
		if found == nil || e.Newer(*found) {
			found = &e
		}
	})
	return found, missing, err
}

// publish signs an event and sends it to the author's relays, and the extra
// ones. It's dated now unless the template has a time, but always after the
// previous version, as relays drop it otherwise.
func (c *Client) publish(ctx context.Context, account identity.Keyring, t nostr.Template, previous *nostr.Event, extra ...string) (nostr.Event, error) {
	if t.CreatedAt == 0 {
		t.CreatedAt = c.Now().Unix()
	}
	if previous != nil {
		t.CreatedAt = max(t.CreatedAt, previous.CreatedAt+1)
	}
	event, err := sign(account, t)
	if err != nil {
		return nostr.Event{}, err
	}
	return event, c.broadcast(ctx, account, event, extra...)
}

func (c *Client) broadcast(ctx context.Context, account identity.Keyring, event nostr.Event, extra ...string) error {
	relays, err := c.authorRelays(ctx, account.PublicKey)
	if err != nil {
		return err
	}
	return c.Pool.Publish(ctx, addPublicRelays(relays, extra), event)
}

// requestDeletion asks relays to delete the user's events (NIP-09).
func (c *Client) requestDeletion(ctx context.Context, account identity.Keyring, kind uint16, createdAt int64, targets []nostr.Tag, extra ...string) error {
	tags := append(slices.Clone(targets), nostr.Tag{"k", strconv.Itoa(int(kind))})
	_, err := c.publish(ctx, account, nostr.Template{Kind: deletionKind, CreatedAt: createdAt, Tags: tags}, nil, extra...)
	return err
}

func sign(account identity.Keyring, t nostr.Template) (nostr.Event, error) {
	secret, err := hex.DecodeString(account.SecretKey)
	if err != nil || len(secret) != 32 {
		return nostr.Event{}, errors.New("the saved account key is damaged")
	}
	return nostr.Sign(t, [32]byte(secret))
}
