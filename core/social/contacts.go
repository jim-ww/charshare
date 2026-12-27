package social

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/nostr"
)

// The contact list (NIP-02) is one event with everyone the user follows, in
// any Nostr app. Each change replaces it completely, so a change must never
// be based on an incomplete list.

// Following returns the public keys the user follows.
func (c *Client) Following(ctx context.Context) ([]string, error) {
	account, err := c.Data.Account()
	if errors.Is(err, data.ErrNoAccount) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	list, _, err := c.contacts(ctx, account.PublicKey)
	if err != nil && list == nil {
		return nil, err
	}
	return follows(list), nil
}

// Follow adds someone to the contact list, and Unfollow removes them. Both
// return the new list.
func (c *Client) Follow(ctx context.Context, pubkey string) ([]string, error) {
	return c.changeContacts(ctx, func(tags []nostr.Tag) []nostr.Tag {
		if slices.ContainsFunc(tags, isContact(pubkey)) {
			return tags
		}
		return append(slices.Clip(tags), nostr.Tag{"p", pubkey}) // new ones go last
	})
}

func (c *Client) Unfollow(ctx context.Context, pubkey string) ([]string, error) {
	return c.changeContacts(ctx, func(tags []nostr.Tag) []nostr.Tag {
		return slices.DeleteFunc(slices.Clone(tags), isContact(pubkey))
	})
}

func isContact(pubkey string) func(nostr.Tag) bool {
	return func(tag nostr.Tag) bool { return len(tag) > 1 && tag[0] == "p" && tag[1] == pubkey }
}

func follows(list *nostr.Event) []string {
	pubkeys := []string{}
	if list == nil {
		return pubkeys
	}
	for _, tag := range list.Tags {
		if len(tag) > 1 && tag[0] == "p" && !slices.Contains(pubkeys, tag[1]) {
			pubkeys = append(pubkeys, tag[1])
		}
	}
	return pubkeys
}

// contacts returns the newest list from relays or the local copy, even if
// there is an error reaching relays.
func (c *Client) contacts(ctx context.Context, pubkey string) (list *nostr.Event, missing []error, err error) {
	raw, err := c.Data.Contacts(pubkey)
	if err != nil {
		return nil, nil, err
	}
	var local nostr.Event
	if raw != nil && jsonx.Unmarshal(raw, &local) == nil && local.PubKey == pubkey && local.Verify() {
		list = &local
	}
	relays, err := c.authorRelays(ctx, pubkey)
	if err != nil {
		return list, nil, err
	}
	remote, missing, err := c.latest(ctx, relays, nostr.Filter{Kinds: []uint16{contactsKind}, Authors: []string{pubkey}})
	if err != nil {
		return list, nil, err
	}
	if remote != nil && (list == nil || remote.Newer(*list)) {
		list = remote
		if err := c.Data.SaveContacts(pubkey, remote); err != nil {
			return list, missing, err
		}
	}
	return list, missing, nil
}

func (c *Client) changeContacts(ctx context.Context, change func([]nostr.Tag) []nostr.Tag) ([]string, error) {
	c.contactsMu.Lock()
	defer c.contactsMu.Unlock()
	account, err := c.Data.Account()
	if err != nil {
		return nil, err
	}
	list, missing, err := c.contacts(ctx, account.PublicKey)
	if err != nil {
		return nil, err
	}
	if list == nil && len(missing) > 0 {
		return nil, fmt.Errorf("Couldn't check whether you already follow people, so nothing was changed. Try again, or remove relays that don't work in Settings → Network. (%w)", errors.Join(missing...))
	}
	next := nostr.Template{Kind: contactsKind}
	if list != nil {
		next.Tags, next.Content = list.Tags, list.Content // some apps keep data there
	}
	before := len(next.Tags)
	next.Tags = change(next.Tags)
	if len(next.Tags) == before {
		return follows(list), nil
	}
	published, err := c.publish(ctx, account, next, list)
	if err != nil {
		return nil, err
	}
	return follows(&published), c.Data.SaveContacts(account.PublicKey, published)
}
