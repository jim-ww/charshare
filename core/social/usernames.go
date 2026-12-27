package social

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"

	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/nostr"
)

// usernameKind is this app's own kind, for claims on usernames. The d tag is
// the normalized name. Relays keep one claim per author, so clients decide
// that the earliest one wins.
const usernameKind = 31334

var errUsernameTaken = errors.New("Username is already taken.")

type claim struct {
	event   nostr.Event
	time    float64 // milliseconds
	deleted bool
}

func normalizeUsername(name string) string {
	return strings.ToLower(jsonx.TrimSpace(name))
}

func parseClaim(e nostr.Event) (claim, bool) {
	var content struct {
		ClaimedAt *float64 `json:"claimed_at"`
		Deleted   *bool    `json:"deleted"`
	}
	if jsonx.Unmarshal([]byte(e.Content), &content) != nil || content.ClaimedAt == nil || content.Deleted == nil {
		return claim{}, false
	}
	return claim{e, *content.ClaimedAt, *content.Deleted}, true
}

// claims returns the current claim of each author on a normalized name.
func (c *Client) claims(ctx context.Context, name string) (map[string]claim, error) {
	relays, err := c.configuredRelays()
	if err != nil {
		return nil, err
	}
	newest := map[string]nostr.Event{}
	_, err = c.Pool.Query(ctx, relays, nostr.Filter{Kinds: []uint16{usernameKind}, Tags: map[string][]string{"d": {name}}}, func(e nostr.Event) {
		// Address uses the first d tag, which is the only one that counts.
		if d, _ := e.Value("d"); d != name {
			return
		}
		if old, ok := newest[e.PubKey]; !ok || e.Newer(old) {
			newest[e.PubKey] = e
		}
	})
	claims := map[string]claim{}
	for author, e := range newest {
		if parsed, ok := parseClaim(e); ok {
			claims[author] = parsed
		}
	}
	return claims, err
}

// holder returns who has the name, or "" if it's free.
func holder(claims map[string]claim) string {
	first := ""
	for author, claim := range claims {
		if claim.deleted {
			continue
		}
		if best := claims[first]; first == "" || claim.time < best.time || claim.time == best.time && author < first {
			first = author
		}
	}
	return first
}

// FindUsername returns the public key of who has the name, or "".
func (c *Client) FindUsername(ctx context.Context, name string) (string, error) {
	if name = normalizeUsername(name); name == "" {
		return "", nil
	}
	claims, err := c.claims(ctx, name)
	return holder(claims), err
}

// claimUsername fails if someone else has the name.
func (c *Client) claimUsername(ctx context.Context, account identity.Keyring, name string) error {
	if name = normalizeUsername(name); name == "" {
		return nil
	}
	claims, err := c.claims(ctx, name)
	if err != nil {
		return err
	}
	switch holder(claims) {
	case account.PublicKey:
		return nil
	case "":
		return c.publishClaim(ctx, account, name, claims, float64(c.Now().UnixMilli()), false)
	}
	return errUsernameTaken
}

// releaseUsername lets others have the name, if the user has claimed it.
func (c *Client) releaseUsername(ctx context.Context, account identity.Keyring, name string) error {
	if name = normalizeUsername(name); name == "" {
		return nil
	}
	claims, err := c.claims(ctx, name)
	if err != nil {
		return err
	}
	mine, ok := claims[account.PublicKey]
	if !ok || mine.deleted {
		return nil
	}
	return c.publishClaim(ctx, account, name, claims, mine.time, true)
}

func (c *Client) publishClaim(ctx context.Context, account identity.Keyring, name string, claims map[string]claim, time float64, deleted bool) error {
	content, err := jsonx.Marshal(struct {
		ClaimedAt float64 `json:"claimed_at"`
		Deleted   bool    `json:"deleted"`
	}{time, deleted})
	if err != nil {
		return err
	}
	var previous *nostr.Event
	if mine, ok := claims[account.PublicKey]; ok {
		previous = &mine.event
	}
	_, err = c.publish(ctx, account, nostr.Template{
		Kind: usernameKind, Tags: []nostr.Tag{{"d", name}}, Content: string(content),
	}, previous)
	return err
}

// freeUsername picks an unused name that starts with base, or returns "".
func (c *Client) freeUsername(ctx context.Context, base string) string {
	for range 8 {
		name := base + strconv.Itoa(1000+rand.IntN(9000))
		if owner, err := c.FindUsername(ctx, name); err == nil && owner == "" {
			return name
		}
	}
	return ""
}
