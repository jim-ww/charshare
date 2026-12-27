// Package social is what the app does on Nostr.
package social

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/nostr"
)

const (
	contactsKind  = 3     // NIP-02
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

	contactsMu sync.Mutex // held while changing the contact list
}

func New(d *data.Data, pool *nostr.Pool) *Client {
	return &Client{Data: d, Pool: pool, Now: time.Now, relayLists: map[string]RelayList{}}
}

// RelayList is where someone publishes and expects to be mentioned (NIP-65).
type RelayList struct {
	Read  []string `json:"read"`
	Write []string `json:"write"`
}

func parseRelayList(e nostr.Event) RelayList {
	var list RelayList
	for _, tag := range e.Tags {
		if len(tag) < 2 || tag[0] != "r" {
			continue
		}
		address, err := nostr.NormalizeURL(tag[1])
		if err != nil {
			continue
		}
		marker := ""
		if len(tag) > 2 {
			marker = tag[2]
		}
		if marker != "write" && !slices.Contains(list.Read, address) {
			list.Read = append(list.Read, address)
		}
		if marker != "read" && !slices.Contains(list.Write, address) {
			list.Write = append(list.Write, address)
		}
	}
	return list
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

func (c *Client) relayList(ctx context.Context, pubkey string, configured []string) RelayList {
	c.mu.Lock()
	list, ok := c.relayLists[pubkey]
	c.mu.Unlock()
	if ok {
		return list
	}
	event, missing, err := c.latest(ctx, configured, nostr.Filter{Kinds: []uint16{relayListKind}, Authors: []string{pubkey}})
	if event != nil {
		list = parseRelayList(*event)
	}
	if err == nil && (event != nil || len(missing) == 0) {
		c.mu.Lock()
		c.relayLists[pubkey] = list
		c.mu.Unlock()
	}
	return list
}

// authorRelays returns where to find what someone published: the user's
// relays and those the author writes to.
func (c *Client) authorRelays(ctx context.Context, pubkey string) ([]string, error) {
	relays, err := c.configuredRelays()
	if err != nil {
		return nil, err
	}
	relays = slices.Clone(relays)
	added := 0
	for _, address := range c.relayList(ctx, pubkey, relays).Write {
		if added < maxAuthorRelays && isPublicRelay(address) && !slices.Contains(relays, address) {
			relays = append(relays, address)
			added++
		}
	}
	return relays, nil
}

// isPublicRelay keeps other people from making the app connect to devices in
// the user's home network.
func isPublicRelay(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "wss" {
		return false
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	return strings.Contains(host, ".") && !strings.HasSuffix(host, ".local") &&
		!strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".internal")
}

// publish signs an event and sends it to the author's relays. An event that
// replaces previous gets a later time, as relays drop it otherwise.
func (c *Client) publish(ctx context.Context, account identity.Keyring, t nostr.Template, previous *nostr.Event) (nostr.Event, error) {
	t.CreatedAt = c.Now().Unix()
	if previous != nil {
		t.CreatedAt = max(t.CreatedAt, previous.CreatedAt+1)
	}
	secret, err := hex.DecodeString(account.SecretKey)
	if err != nil || len(secret) != 32 {
		return nostr.Event{}, fmt.Errorf("the saved account key is damaged")
	}
	event, err := nostr.Sign(t, [32]byte(secret))
	if err != nil {
		return nostr.Event{}, err
	}
	relays, err := c.authorRelays(ctx, account.PublicKey)
	if err != nil {
		return nostr.Event{}, err
	}
	return event, c.Pool.Publish(ctx, relays, event)
}
