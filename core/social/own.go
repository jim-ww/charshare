package social

import (
	"context"
	"errors"
	"fmt"

	"charshare/core/identity"
	"charshare/core/nostr"
)

// The user's profile, contact list and relay list are one event each, shared
// by all Nostr apps. Publishing a new version replaces the whole event, so a
// change must be based on the current one and keep what it doesn't know.

// own is the newest known version of such an event.
type own struct {
	event     *nostr.Event // nil if there is none
	onNetwork bool         // a relay has exactly this version
	missing   []error      // relays that didn't answer, and might know better
}

// own looks for the event on relays and in the local copy. If no relay can
// be reached, it returns the local copy and an error.
func (c *Client) own(ctx context.Context, pubkey string, kind uint16) (own, error) {
	local, err := c.Data.OwnEvent(pubkey, kind)
	if err != nil {
		return own{}, err
	}
	found := own{event: local}
	relays, err := c.authorRelays(ctx, pubkey)
	if err != nil {
		return found, err
	}
	remote, missing, err := c.latest(ctx, relays, nostr.Filter{Kinds: []uint16{kind}, Authors: []string{pubkey}})
	if err != nil {
		return found, err
	}
	found.missing = missing
	if remote == nil {
		return found, nil
	}
	if local == nil || remote.Newer(*local) {
		found.event = remote
		if _, err := c.Data.SaveOwnEvent(*remote); err != nil {
			return found, err
		}
	}
	found.onNetwork = found.event.ID == remote.ID
	return found, nil
}

// ownChange describes how to change such an event.
type ownChange struct {
	kind  uint16
	name  string   // for the user
	extra []string // more relays to publish to
	// first means that these keys are new, so relays that don't answer can't
	// know a version either.
	first bool
	// edit gets the current version, with its time, and returns whether to
	// publish what it made of it.
	edit func(*nostr.Template) (bool, error)
}

// changeOwn returns the version that is current afterwards.
func (c *Client) changeOwn(ctx context.Context, account identity.Keyring, change ownChange) (*nostr.Event, error) {
	c.changeMu.Lock()
	defer c.changeMu.Unlock()
	current, err := c.own(ctx, account.PublicKey, change.kind)
	if err != nil {
		return nil, err
	}
	next := nostr.Template{Kind: change.kind, CreatedAt: c.Now().Unix()}
	if current.event != nil {
		next.CreatedAt, next.Tags, next.Content = current.event.CreatedAt, current.event.Tags, current.event.Content
	} else if len(current.missing) > 0 && !change.first {
		return nil, fmt.Errorf("Couldn't check whether you already have a %s, so nothing was changed. Try again, or remove relays that don't work in Settings → Network. (%w)", change.name, errors.Join(current.missing...))
	}
	if changed, err := change.edit(&next); err != nil || !changed {
		return current.event, err
	}
	next.CreatedAt = 0
	published, err := c.publish(ctx, account, next, current.event, change.extra...)
	if err != nil {
		return nil, err
	}
	_, err = c.Data.SaveOwnEvent(published)
	return &published, err
}
