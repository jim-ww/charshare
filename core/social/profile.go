package social

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"slices"
	"strconv"

	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/nostr"
)

// Profile returns someone's profile, or nil if there is none.
func (c *Client) Profile(ctx context.Context, pubkey string) (*data.Profile, error) {
	relays, err := c.authorRelays(ctx, pubkey)
	if err != nil {
		return nil, err
	}
	event, _, err := c.latest(ctx, relays, nostr.Filter{Kinds: []uint16{profileKind}, Authors: []string{pubkey}})
	if err != nil || event == nil {
		return nil, err
	}
	return data.ParseProfile(*event), nil
}

// Usernames returns the names of several people, as far as the user's own
// relays know them. Others aren't asked, so it's fine for lists of strangers.
func (c *Client) Usernames(ctx context.Context, pubkeys []string) (map[string]string, error) {
	relays, err := c.configuredRelays()
	if err != nil {
		return nil, err
	}
	newest := map[string]nostr.Event{}
	for batch := range slices.Chunk(pubkeys, 100) {
		if _, err := c.Pool.Query(ctx, relays, nostr.Filter{Kinds: []uint16{profileKind}, Authors: batch}, func(e nostr.Event) {
			if old, ok := newest[e.PubKey]; !ok || e.Newer(old) {
				newest[e.PubKey] = e
			}
		}); err != nil {
			return nil, err
		}
	}
	names := map[string]string{}
	for pubkey, e := range newest {
		if profile := data.ParseProfile(e); profile != nil && profile.Username != "" {
			names[pubkey] = profile.Username
		}
	}
	return names, nil
}

// Register publishes the guest's first profile, making it an account.
func (c *Client) Register(ctx context.Context, fields identity.ProfileFields) (data.Account, error) {
	guest, err := c.Data.Identity()
	if err != nil {
		return data.Account{}, err
	}
	if err := c.publishProfile(ctx, guest.Keyring, fields, !guest.Registered); err != nil {
		return data.Account{}, err
	}
	if err := c.Data.Register(); err != nil {
		return data.Account{}, err
	}
	return c.Data.Identity()
}

// UpdateProfile changes the user's profile.
func (c *Client) UpdateProfile(ctx context.Context, fields identity.ProfileFields) (data.Account, error) {
	account, err := c.Data.Account()
	if err != nil {
		return data.Account{}, err
	}
	if err := c.publishProfile(ctx, account, fields, false); err != nil {
		return data.Account{}, err
	}
	return c.Data.Identity()
}

func (c *Client) publishProfile(ctx context.Context, account identity.Keyring, fields identity.ProfileFields, first bool) error {
	oldName := ""
	_, err := c.changeOwn(ctx, account, ownChange{kind: profileKind, name: "profile", first: first, edit: func(t *nostr.Template) (bool, error) {
		if old := data.ParseProfile(nostr.Event{Content: t.Content}); old != nil {
			oldName = old.Username
		}
		if normalizeUsername(oldName) != normalizeUsername(fields.Username) {
			if err := c.claimUsername(ctx, account, fields.Username); err != nil {
				return false, err
			}
		}
		return true, editProfile(t, fields)
	}})
	if err == nil && normalizeUsername(oldName) != normalizeUsername(fields.Username) {
		// If this fails, the old name just stays reserved.
		c.releaseUsername(ctx, account, oldName)
	}
	return err
}

// editProfile keeps fields and tags that other apps use.
func editProfile(t *nostr.Template, profile identity.ProfileFields) error {
	var fields jsonx.Map[jsontext.Value]
	if jsonx.Unmarshal([]byte(t.Content), &fields) != nil {
		fields = jsonx.Map[jsontext.Value]{} // none yet, or damaged
	}
	set := func(name, value string) {
		if raw, err := jsonx.Marshal(value); err == nil {
			fields.Set(name, raw)
		}
	}
	set("name", profile.Username)
	set("about", profile.Description)
	if profile.ImageURL != "" {
		set("picture", profile.ImageURL)
	} else {
		fields.Delete("picture")
	}
	fields.Delete("charshare_deleted")
	content, err := jsonx.Marshal(fields)
	t.Content = string(content)
	if !slices.ContainsFunc(t.Tags, func(tag nostr.Tag) bool { return len(tag) > 1 && tag[0] == "published_at" }) {
		t.Tags = append(slices.Clip(t.Tags), nostr.Tag{"published_at", strconv.FormatInt(t.CreatedAt, 10)})
	}
	return err
}

// ProfileUpdate is the user's profile as confirmed by a relay.
type ProfileUpdate struct {
	Profile *data.Profile `json:"profile"`
	// RenamedFrom is the username that someone else turned out to have
	// claimed first, if it was just replaced.
	RenamedFrom string `json:"renamedFrom,omitzero"`
}

// FollowProfile keeps the user's profile up to date until ctx ends. First it
// publishes the profile again if relays have lost it.
func (c *Client) FollowProfile(ctx context.Context, emit func(ProfileUpdate)) error {
	account, err := c.Data.Account()
	if err != nil {
		return err
	}
	confirmed := false
	update := func(renamedFrom string) {
		if current, err := c.Data.Identity(); err == nil && current.Keyring == account && current.Profile != nil {
			confirmed = true
			emit(ProfileUpdate{current.Profile, renamedFrom})
		}
	}
	if known, err := c.restoreProfile(ctx, account); err == nil && known {
		update("")
		if oldName := c.resolveUsernameConflict(ctx, account); oldName != "" {
			update(oldName)
		}
	}
	relays, err := c.authorRelays(ctx, account.PublicKey)
	if err != nil {
		return err
	}
	err = c.Pool.Subscribe(ctx, relays, nostr.Filter{Kinds: []uint16{profileKind}, Authors: []string{account.PublicKey}}, func(e nostr.Event) {
		if newer, err := c.Data.SaveOwnEvent(e); err == nil && (newer || !confirmed) {
			update("")
		}
	})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// restoreProfile reports whether relays have the user's profile, if needed
// after publishing the last known version again.
func (c *Client) restoreProfile(ctx context.Context, account identity.Keyring) (bool, error) {
	c.changeMu.Lock()
	defer c.changeMu.Unlock()
	current, err := c.own(ctx, account.PublicKey, profileKind)
	if err != nil {
		return false, err
	}
	if current.onNetwork {
		return true, nil
	}
	if current.event == nil {
		event, err := c.recreateProfile(account, current.missing)
		if event == nil {
			return false, err
		}
		current.event = event
	}
	// An event that was signed before can never replace a newer one.
	if err := c.broadcast(ctx, account, *current.event); err != nil {
		return false, err
	}
	if _, err := c.Data.SaveOwnEvent(*current.event); err != nil {
		return true, err
	}
	if profile := data.ParseProfile(*current.event); profile != nil && !profile.Deleted {
		c.claimUsername(ctx, account, profile.Username) // probably lost as well
	}
	return true, nil
}

// recreateProfile makes an event from a profile that older versions of the
// app or a backup left without one. It gets the profile's time, so that a
// newer version found later wins.
func (c *Client) recreateProfile(account identity.Keyring, missing []error) (*nostr.Event, error) {
	saved, err := c.Data.Identity()
	profile := saved.Profile
	if err != nil || profile == nil || profile.Deleted || len(missing) > 0 {
		return nil, err
	}
	t := nostr.Template{Kind: profileKind, CreatedAt: int64(profile.CreatedAt / 1000)}
	if err := editProfile(&t, identity.ProfileFields{Username: profile.Username, Description: profile.Description, ImageURL: profile.ImageURL}); err != nil {
		return nil, err
	}
	t.CreatedAt = int64(profile.UpdatedAt / 1000)
	event, err := sign(account, t)
	return &event, err
}

// resolveUsernameConflict gives the user another name if someone has claimed
// theirs earlier, which can happen as no server decides. It returns the old
// name if so. Names that were never claimed here, because the user set them
// in another app, are left alone.
func (c *Client) resolveUsernameConflict(ctx context.Context, account identity.Keyring) string {
	current, err := c.Data.Identity()
	if err != nil || current.Keyring != account || current.Profile == nil || current.Profile.Deleted {
		return ""
	}
	profile := *current.Profile
	name := normalizeUsername(profile.Username)
	if name == "" {
		return ""
	}
	claims, err := c.claims(ctx, name)
	if err != nil {
		return ""
	}
	if mine, ok := claims[account.PublicKey]; !ok || mine.deleted || holder(claims) == account.PublicKey {
		return ""
	}
	for range 3 {
		candidate := c.freeUsername(ctx, profile.Username)
		if candidate == "" {
			return ""
		}
		err := c.publishProfile(ctx, account, identity.ProfileFields{Username: candidate, Description: profile.Description, ImageURL: profile.ImageURL}, false)
		if err == nil {
			return profile.Username
		}
		if !errors.Is(err, errUsernameTaken) {
			return ""
		}
	}
	return ""
}
