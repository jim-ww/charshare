package social

import (
	"context"
	"slices"
	"strconv"

	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/nostr"
)

const reactionKind = 7 // NIP-25

// LikeTarget is a character, or a comment if it has an author.
type LikeTarget struct {
	ID     string `json:"id"`
	Author string `json:"author"` // of a comment
}

type Likes struct {
	Liked bool `json:"liked"` // by the user
	Count *int `json:"count"` // nil if no relay can count
}

// filter finds reactions. Those to a character refer to its address, as every
// version is a new event.
func (t LikeTarget) filter() nostr.Filter {
	name, value := "e", t.ID
	if t.Author == "" {
		name, value = "a", characterAddress(t.ID)
	}
	return nostr.Filter{Kinds: []uint16{reactionKind}, Tags: map[string][]string{name: {value}}}
}

// Likes returns what is known about a target.
func (c *Client) Likes(ctx context.Context, target LikeTarget) (Likes, error) {
	var likes Likes
	relays, err := c.configuredRelays()
	if err != nil {
		return likes, err
	}
	counted := make(chan struct{})
	go func() {
		defer close(counted)
		if n, ok := c.Pool.Count(ctx, relays, target.filter()); ok {
			likes.Count = &n
		}
	}()
	var own []string
	if account, accountErr := c.Data.Account(); accountErr == nil {
		own, err = c.ownLikes(ctx, account, target)
	}
	<-counted
	likes.Liked = len(own) > 0
	return likes, err
}

// ownLikes returns the user's likes of the target that they haven't taken
// back.
func (c *Client) ownLikes(ctx context.Context, account identity.Keyring, target LikeTarget) ([]string, error) {
	relays, err := c.authorRelays(ctx, account.PublicKey)
	if err != nil {
		return nil, err
	}
	filter := target.filter()
	filter.Authors = []string{account.PublicKey}
	var likes []string
	_, err = c.Pool.Query(ctx, relays, filter, func(e nostr.Event) {
		if e.Content == "+" || e.Content == "" {
			likes = append(likes, e.ID)
		}
	})
	if err != nil || len(likes) == 0 {
		return nil, err
	}
	deletions := nostr.Filter{Kinds: []uint16{deletionKind}, Authors: filter.Authors, Tags: map[string][]string{"e": slices.Clone(likes)}}
	_, err = c.Pool.Query(ctx, relays, deletions, func(e nostr.Event) {
		likes = slices.DeleteFunc(likes, func(id string) bool {
			return slices.ContainsFunc(e.Tags, func(tag nostr.Tag) bool { return len(tag) > 1 && tag[0] == "e" && tag[1] == id })
		})
	})
	return likes, err
}

// ToggleLike likes the target or takes that back.
func (c *Client) ToggleLike(ctx context.Context, target LikeTarget) (Likes, error) {
	c.changeMu.Lock()
	defer c.changeMu.Unlock()
	account, err := c.Data.Account()
	if err != nil {
		return Likes{}, err
	}
	likes, err := c.ownLikes(ctx, account, target)
	if err != nil {
		return Likes{}, err
	}
	if len(likes) > 0 {
		var tags []nostr.Tag
		for _, id := range likes {
			tags = append(tags, nostr.Tag{"e", id})
		}
		err = c.requestDeletion(ctx, account, reactionKind, 0, tags)
	} else {
		err = c.like(ctx, account, target)
	}
	if err != nil {
		return Likes{}, err
	}
	result := Likes{Liked: len(likes) == 0}
	if relays, err := c.configuredRelays(); err == nil {
		if n, ok := c.Pool.Count(ctx, relays, target.filter()); ok {
			result.Count = &n
		}
	}
	return result, nil
}

func (c *Client) like(ctx context.Context, account identity.Keyring, target LikeTarget) error {
	id, author, kind := target.ID, target.Author, commentKind
	var address []nostr.Tag
	if author == "" {
		event, err := c.characterEvent(ctx, target.ID)
		if err != nil {
			return err
		}
		if event == nil {
			return data.ErrCharacterNotFound
		}
		id, author, kind = event.ID, event.PubKey, characterKind
		address = []nostr.Tag{{"a", event.Address(), c.relayHint(ctx, author), author}}
	}
	hint := c.relayHint(ctx, author)
	tags := append([]nostr.Tag{{"e", id, hint, author}, {"p", author, hint}}, address...)
	tags = append(tags, nostr.Tag{"k", strconv.Itoa(kind)})
	relays, err := c.threadRelays(ctx, author)
	if err != nil {
		return err
	}
	_, err = c.publish(ctx, account, nostr.Template{Kind: reactionKind, Tags: tags, Content: "+"}, nil, relays...)
	return err
}
