package social

import (
	"context"
	"errors"
	"slices"

	"charshare/core/data"
	"charshare/core/nostr"
)

// Following returns the public keys the user follows.
func (c *Client) Following(ctx context.Context) ([]string, error) {
	account, err := c.Data.Account()
	if errors.Is(err, data.ErrNoAccount) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := c.own(ctx, account.PublicKey, contactsKind)
	if err != nil && list.event == nil {
		return nil, err
	}
	return follows(list.event), nil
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

// changeContacts keeps the names, relays and content that other apps put in
// the list (NIP-02).
func (c *Client) changeContacts(ctx context.Context, change func([]nostr.Tag) []nostr.Tag) ([]string, error) {
	account, err := c.Data.Account()
	if err != nil {
		return nil, err
	}
	list, err := c.changeOwn(ctx, account, ownChange{kind: contactsKind, name: "contact list", edit: func(t *nostr.Template) (bool, error) {
		before := len(t.Tags)
		t.Tags = change(t.Tags)
		return len(t.Tags) != before, nil
	}})
	if err != nil {
		return nil, err
	}
	return follows(list), nil
}
