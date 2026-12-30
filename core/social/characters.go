package social

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"uuid"

	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/nostr"
)

// characterKind is this app's own addressable kind (NIP-01). The d tag stays
// the same for all versions of a character.
const characterKind = 31333

var (
	errNotAuthor = errors.New("Only the author can change this character.")
	errOldKeys   = errors.New("This character belongs to another account.")
)

// characterContent is the event's content. What relays should be able to
// search for is in tags instead.
type characterContent struct {
	Name               *string      `json:"name"` // the one field that must be there
	Description        string       `json:"description"`
	Personality        string       `json:"personality"`
	Scenario           string       `json:"scenario"`
	SystemPrompt       string       `json:"system_prompt"`
	FirstMessage       string       `json:"first_message"`
	AlternateGreetings []string     `json:"alternate_greetings"`
	ExampleDialogues   []string     `json:"example_dialogues"`
	Media              []data.Media `json:"media"`
	CommentsEnabled    bool         `json:"comments_enabled"`
	SlideshowEnabled   bool         `json:"slideshow_enabled"`
	Version            float64      `json:"version"`
	Language           string       `json:"language"`
	Deleted            bool         `json:"deleted"`
	DeletedAt          *data.Time   `json:"deleted_at"`
}

func characterTemplate(c *data.Character) (nostr.Template, error) {
	_, name := data.SplitCharacterID(c.ID)
	if name == "" {
		return nostr.Template{}, data.ErrCharacterNotFound
	}
	tags := []nostr.Tag{{"d", name}}
	for _, word := range nameWords(c.Name) {
		tags = append(tags, nostr.Tag{"n", word})
	}
	for _, tag := range c.Tags {
		tags = append(tags, nostr.Tag{"t", tag})
	}
	// Relays only keep the newest version, so this is when the first was made.
	tags = append(tags, nostr.Tag{"published_at", strconv.FormatInt(int64(c.CreatedAt/1000), 10)})
	if c.NSFW {
		tags = append(tags, nostr.Tag{"content-warning", "nsfw"})
	}
	if address := characterAddress(string(c.ForkedFrom)); address != "" {
		tags = append(tags, nostr.Tag{"a", address})
	}
	content, err := jsonx.Marshal(characterContent{
		&c.Name, c.Description, c.Personality, c.Scenario, c.SystemPrompt, c.FirstMessage, c.AlternateGreetings, c.ExampleDialogues,
		c.Media, c.CommentsEnabled, c.SlideshowEnabled, c.Version, c.Language, c.Deleted, c.DeletedAt,
	})
	return nostr.Template{Kind: characterKind, Tags: tags, Content: string(content)}, err
}

// parseCharacter returns nil if the event isn't a valid character. Who made
// it and when only ever comes from what the signature covers in the event
// itself.
func parseCharacter(e nostr.Event) *data.Character {
	name, _ := e.Value("d")
	published, _ := e.Value("published_at")
	seconds, err := strconv.ParseInt(published, 10, 64)
	var content characterContent
	if e.Kind != characterKind || name == "" || err != nil || seconds < 0 ||
		jsonx.Unmarshal([]byte(e.Content), &content) != nil || content.Name == nil {
		return nil
	}
	c := &data.Character{
		ID: data.CharacterID(e.PubKey, name), Version: content.Version,
		CharacterFields: data.CharacterFields{
			Name: *content.Name, Description: content.Description, Personality: content.Personality, Scenario: content.Scenario,
			SystemPrompt: content.SystemPrompt, FirstMessage: content.FirstMessage, AlternateGreetings: content.AlternateGreetings,
			ExampleDialogues: content.ExampleDialogues, CommentsEnabled: content.CommentsEnabled, SlideshowEnabled: content.SlideshowEnabled,
			Language: content.Language,
		},
		Author: e.PubKey,
		// A later date would keep it at the top of the list.
		CreatedAt: data.Time(min(seconds, e.CreatedAt)) * 1000, UpdatedAt: data.Time(e.CreatedAt) * 1000,
		Deleted: content.Deleted, DeletedAt: content.DeletedAt,
	}
	for _, item := range content.Media {
		if item.Type == "image" || item.Type == "video" {
			c.Media = append(c.Media, item)
		}
	}
	for _, tag := range e.Tags {
		switch {
		case len(tag) == 0:
		case tag[0] == "content-warning":
			c.NSFW = true
		case len(tag) < 2:
		case tag[0] == "t":
			c.Tags = append(c.Tags, tag[1])
		case tag[0] == "a" && c.ForkedFrom == "":
			c.ForkedFrom = data.Ref(characterFromAddress(tag[1]))
		}
	}
	c.Normalize()
	return c
}

// characterAddress is how other events refer to a character (NIP-01). It's
// empty for an invalid ID.
func characterAddress(id string) string {
	author, name := data.SplitCharacterID(id)
	if name == "" {
		return ""
	}
	return strconv.Itoa(characterKind) + ":" + author + ":" + name
}

func characterFromAddress(address string) string {
	id, ok := strings.CutPrefix(address, strconv.Itoa(characterKind)+":")
	if author, name := data.SplitCharacterID(id); !ok || author == "" || name == "" {
		return ""
	}
	return id
}

// nameWords splits a name into what it can be searched by.
func nameWords(name string) []string {
	var words []string
	for _, word := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		if !slices.Contains(words, word) {
			words = append(words, word)
		}
	}
	return words
}

func characterFilter(id string) nostr.Filter {
	author, name := data.SplitCharacterID(id)
	return nostr.Filter{Kinds: []uint16{characterKind}, Authors: []string{author}, Tags: map[string][]string{"d": {name}}}
}

// characterEvent finds the version relays have, or nil.
func (c *Client) characterEvent(ctx context.Context, id string) (*nostr.Event, error) {
	author, name := data.SplitCharacterID(id)
	if name == "" {
		return nil, nil
	}
	relays, err := c.authorRelays(ctx, author)
	if err != nil {
		return nil, err
	}
	event, _, err := c.latest(ctx, relays, characterFilter(id))
	return event, err
}

// Character returns what relays have, or nil.
func (c *Client) Character(ctx context.Context, id string) (*data.Character, error) {
	event, err := c.characterEvent(ctx, id)
	if err != nil || event == nil {
		return nil, err
	}
	return parseCharacter(*event), nil
}

// CharacterUpdate is a character as published. Nil means that no relay has
// it, or not as a valid character.
type CharacterUpdate struct {
	Character *data.Character `json:"character"`
}

// FollowCharacter reports the published version and all later ones until ctx
// ends. It also updates local copies.
func (c *Client) FollowCharacter(ctx context.Context, id string, emit func(CharacterUpdate)) error {
	author, name := data.SplitCharacterID(id)
	if name == "" {
		emit(CharacterUpdate{})
		return nil
	}
	var current *nostr.Event
	receive := func(e nostr.Event) {
		if current != nil && !e.Newer(*current) {
			return
		}
		current = &e
		character := parseCharacter(e)
		if character != nil {
			c.Data.UpdateSavedCharacter(character)
			c.updateOwn(e)
		}
		emit(CharacterUpdate{character})
	}
	if found, err := c.characterEvent(ctx, id); found != nil {
		receive(*found)
	} else if err == nil {
		emit(CharacterUpdate{})
	}
	relays, err := c.authorRelays(ctx, author)
	if err != nil {
		return err
	}
	if err := c.Pool.Subscribe(ctx, relays, characterFilter(id), receive); !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// isNewer reports whether a published version is newer than what is saved.
func isNewer(e nostr.Event, own *data.OwnCharacter) bool {
	if own.Event != nil {
		return e.Newer(*own.Event)
	}
	return own.Character == nil || data.Time(e.CreatedAt)*1000 >= own.Character.UpdatedAt
}

// updateOwn saves a published version of one of the user's characters if it's
// newer. It returns nil if nothing changed.
func (c *Client) updateOwn(e nostr.Event) *data.OwnCharacter {
	character := parseCharacter(e)
	if character == nil {
		return nil
	}
	changed := false
	own, err := c.Data.ChangeOwnCharacter(character.ID, func(own *data.OwnCharacter) bool {
		changed = !own.Published || isNewer(e, own)
		if changed {
			own.Published, own.Character, own.Event = true, character, &e
		}
		return changed
	})
	if err != nil || !changed {
		return nil
	}
	return own
}

// CharacterDraft is a new character without an ID, or an edited one.
type CharacterDraft struct {
	ID string `json:"id"`
	data.CharacterFields
}

// SaveCharacter saves a new or edited character. It's published unless
// localOnly, or if it was published before.
func (c *Client) SaveCharacter(ctx context.Context, draft CharacterDraft, localOnly bool) (*data.OwnCharacter, error) {
	user, err := c.Data.Identity()
	if err != nil {
		return nil, err
	}
	var own *data.OwnCharacter
	if draft.ID != "" {
		if own, err = c.Data.OwnCharacter(draft.ID); err != nil {
			return nil, err
		}
		if own == nil || own.Published {
			return c.revise(ctx, draft.ID, func(character *data.Character) {
				character.CharacterFields = draft.CharacterFields
				character.Deleted, character.DeletedAt = false, nil
			})
		}
		if own.Character == nil {
			return nil, data.ErrCharacterNotFound
		}
	} else {
		own = c.newCharacter(user.Keyring)
	}
	own.Character.CharacterFields = draft.CharacterFields
	own.Character.Normalize()
	own.Character.Version++
	own.Character.UpdatedAt = c.wholeSeconds()
	if localOnly {
		return own, c.Data.SaveOwnCharacter(own)
	}
	return c.publishFirst(ctx, own)
}

func (c *Client) wholeSeconds() data.Time { return data.Time(c.Now().Unix()) * 1000 }

func (c *Client) newCharacter(author identity.Keyring) *data.OwnCharacter {
	id := data.CharacterID(author.PublicKey, uuid.NewV4().String())
	return &data.OwnCharacter{ID: id, Character: &data.Character{ID: id, Author: author.PublicKey, CreatedAt: c.wholeSeconds()}}
}

// ForkCharacter makes an unpublished copy that belongs to the user.
func (c *Client) ForkCharacter(source *data.Character) (*data.OwnCharacter, error) {
	user, err := c.Data.Identity()
	if err != nil {
		return nil, err
	}
	fork := c.newCharacter(user.Keyring)
	fork.Character.CharacterFields = source.CharacterFields
	fork.Character.ForkedFrom = data.Ref(source.ID)
	fork.Character.Version = 1
	fork.Character.UpdatedAt = fork.Character.CreatedAt
	fork.Character.Normalize()
	return fork, c.Data.SaveOwnCharacter(fork)
}

// publishFirst publishes a character that was only local.
func (c *Client) publishFirst(ctx context.Context, own *data.OwnCharacter) (*data.OwnCharacter, error) {
	account, err := c.Data.Account()
	if err != nil {
		return nil, err
	}
	if own.Character == nil {
		return nil, data.ErrCharacterNotFound
	}
	if own.Character.Author != account.PublicKey {
		return nil, errOldKeys // forking works
	}
	return c.publishCharacter(ctx, account, own.Character, nil)
}

func (c *Client) publishCharacter(ctx context.Context, account identity.Keyring, character *data.Character, previous *nostr.Event) (*data.OwnCharacter, error) {
	t, err := characterTemplate(character)
	if err != nil {
		return nil, err
	}
	event, err := c.publish(ctx, account, t, previous)
	if err != nil {
		return nil, err
	}
	published := parseCharacter(event)
	if published == nil {
		return nil, errors.New("the character is invalid")
	}
	own, err := c.Data.OwnCharacter(published.ID)
	if err != nil {
		return nil, err
	}
	if own == nil {
		own = &data.OwnCharacter{ID: published.ID}
	}
	if !own.Published {
		own.KeepPublished = new(true)
	}
	own.Published, own.Character, own.Event = true, published, &event
	return own, c.Data.SaveOwnCharacter(own)
}

// revise publishes a new version of the user's published character, based on
// the newest one known.
func (c *Client) revise(ctx context.Context, id string, change func(*data.Character)) (*data.OwnCharacter, error) {
	account, err := c.Data.Account()
	if err != nil {
		return nil, err
	}
	if author, _ := data.SplitCharacterID(id); author != account.PublicKey {
		return nil, errNotAuthor
	}
	own, event, err := c.newestOwn(ctx, account, id)
	if err != nil {
		return nil, err
	}
	change(own.Character)
	own.Character.Version++
	return c.publishCharacter(ctx, account, own.Character, event)
}

// newestOwn returns the newest version of the user's published character that
// relays or the local copy have.
func (c *Client) newestOwn(ctx context.Context, account identity.Keyring, id string) (*data.OwnCharacter, *nostr.Event, error) {
	own, err := c.Data.OwnCharacter(id)
	if err != nil {
		return nil, nil, err
	}
	found, err := c.characterEvent(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if own == nil {
		own = &data.OwnCharacter{ID: id}
	}
	if found != nil && isNewer(*found, own) {
		if character := parseCharacter(*found); character != nil {
			own.Character, own.Event = character, found
		}
	}
	if own.Character == nil {
		return nil, nil, data.ErrCharacterNotFound
	}
	own.Published = true
	event, err := ownEvent(account, own)
	return own, event, err
}

// ownEvent returns the event of a published character. If it wasn't kept, it's
// made again with the same time, so that it can't replace a newer version.
func ownEvent(account identity.Keyring, own *data.OwnCharacter) (*nostr.Event, error) {
	if own.Event != nil && own.Event.Verify() {
		return own.Event, nil
	}
	if own.Character.Author != account.PublicKey {
		return nil, errOldKeys
	}
	t, err := characterTemplate(own.Character)
	if err != nil {
		return nil, err
	}
	t.CreatedAt = int64(own.Character.UpdatedAt / 1000)
	event, err := sign(account, t)
	return &event, err
}

// PublishCharacter publishes a local character. One that is published already
// gets sent to all relays again as it is.
func (c *Client) PublishCharacter(ctx context.Context, id string) (*data.OwnCharacter, error) {
	account, err := c.Data.Account()
	if err != nil {
		return nil, err
	}
	own, err := c.Data.OwnCharacter(id)
	if err != nil {
		return nil, err
	}
	if own == nil {
		return nil, data.ErrCharacterNotFound
	}
	if !own.Published {
		return c.publishFirst(ctx, own)
	}
	own, event, err := c.newestOwn(ctx, account, id)
	if err != nil {
		return nil, err
	}
	if err := c.broadcast(ctx, account, *event); err != nil {
		return nil, err
	}
	own.Event, own.KeepPublished = event, new(true)
	return own, c.Data.SaveOwnCharacter(own)
}

// DeleteCharacter removes a local character. A published one is replaced by a
// version marked as deleted, which RestoreCharacter can undo unless removeLocal
// drops the user's copy as well. Others may still keep theirs. One that is
// marked already only loses the user's copy, and nothing is published.
func (c *Client) DeleteCharacter(ctx context.Context, id string, removeLocal bool) (*data.OwnCharacter, error) {
	own, err := c.Data.OwnCharacter(id)
	if err != nil {
		return nil, err
	}
	if own != nil && !own.Published {
		return nil, c.Data.RemoveOwnCharacter(id)
	}
	if own != nil && own.Character != nil && own.Character.Deleted {
		if !removeLocal {
			return own, nil
		}
		return nil, c.Data.RemoveOwnCharacter(id)
	}
	own, err = c.revise(ctx, id, func(character *data.Character) {
		now := data.Time(c.Now().UnixMilli())
		character.Deleted, character.DeletedAt = true, &now
	})
	if err != nil {
		return nil, err
	}
	// Relays delete everything up to the request's time (NIP-09). The marked
	// version is one second newer, so it stays to tell others.
	if account, err := c.Data.Account(); err == nil {
		c.requestDeletion(ctx, account, characterKind, own.Event.CreatedAt-1, []nostr.Tag{{"a", characterAddress(id)}}) // optional
	}
	if removeLocal {
		return nil, c.Data.RemoveOwnCharacter(id)
	}
	return own, nil
}

// RestoreCharacter undoes DeleteCharacter. The ID stays the same, and with it
// the comments.
func (c *Client) RestoreCharacter(ctx context.Context, id string) (*data.OwnCharacter, error) {
	return c.revise(ctx, id, func(character *data.Character) { character.Deleted, character.DeletedAt = false, nil })
}

// KeepPublished sets whether to publish the character again when relays lose
// it.
func (c *Client) KeepPublished(id string, keep bool) (*data.OwnCharacter, error) {
	return c.Data.ChangeOwnCharacter(id, func(own *data.OwnCharacter) bool {
		own.KeepPublished = &keep
		return true
	})
}

// ImportedCharacter is one of the user's characters in a backup.
type ImportedCharacter struct {
	*data.Character
	KeepPublished bool
}

// ImportCharacters restores characters from a backup with the same IDs, as
// opposed to importing someone's shared character, which makes a new one. If
// one fails, the ones before it are restored.
func (c *Client) ImportCharacters(ctx context.Context, characters []ImportedCharacter, replace bool) ([]data.Restored, error) {
	user, err := c.Data.Identity()
	if err != nil {
		return nil, err
	}
	published, err := c.publishedVersions(ctx, user, characters)
	if err != nil {
		return nil, err
	}
	var results []data.Restored
	return results, c.Data.Batch(func(d *data.Data) error {
		for _, character := range characters {
			result, err := importCharacter(d, user.Keyring.PublicKey, published, character.Character, character.KeepPublished, replace)
			if err != nil {
				return err
			}
			results = append(results, result)
		}
		return nil
	})
}

// publishedVersions asks relays about the characters that aren't here. If they
// can't be reached, SyncCharacters finds out later.
func (c *Client) publishedVersions(ctx context.Context, user data.Account, characters []ImportedCharacter) (map[string]nostr.Event, error) {
	found := map[string]nostr.Event{}
	if !user.Registered {
		return found, nil
	}
	own, err := c.Data.OwnCharacters()
	if err != nil {
		return nil, err
	}
	here := map[string]bool{}
	for _, o := range own {
		here[o.ID] = o.Character != nil || o.Published
	}
	var names []string
	for _, character := range characters {
		if author, name := data.SplitCharacterID(character.ID); author == user.Keyring.PublicKey && name != "" && !here[character.ID] {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return found, nil
	}
	relays, err := c.authorRelays(ctx, user.Keyring.PublicKey)
	if err != nil {
		return found, nil
	}
	for batch := range slices.Chunk(names, 50) {
		c.Pool.Query(ctx, relays, nostr.Filter{
			Kinds: []uint16{characterKind}, Authors: []string{user.Keyring.PublicKey}, Tags: map[string][]string{"d": batch},
		}, keepNewest(found))
	}
	return found, nil
}

func importCharacter(d *data.Data, user string, published map[string]nostr.Event, character *data.Character, keepPublished, replace bool) (data.Restored, error) {
	if character.Author != user {
		// The user couldn't change it.
		return ImportSavedCharacter(d, character)
	}
	if author, name := data.SplitCharacterID(character.ID); author != character.Author || name == "" {
		return "", errors.New("the backup has an invalid character")
	}
	character.Normalize()
	own, err := d.OwnCharacter(character.ID)
	if err != nil {
		return "", err
	}
	result := data.Updated
	switch {
	case own == nil || own.Character == nil && !own.Published:
		own, result = &data.OwnCharacter{ID: character.ID}, data.Added
		if event, ok := published[characterAddress(character.ID)]; ok {
			if newest := parseCharacter(event); newest != nil {
				own.Published, own.Event, character = true, &event, newest
			}
		}
	case own.Published || character.Version < own.Character.Version || character.Same(own.Character):
		return data.Skipped, nil
	case character.Version == own.Character.Version && !replace:
		return data.Conflict, nil
	}
	own.Character = character
	if keepPublished {
		own.KeepPublished = new(true)
	}
	return result, d.SaveOwnCharacter(own)
}

// ImportSavedCharacter restores a saved copy of someone's character.
func ImportSavedCharacter(d *data.Data, character *data.Character) (data.Restored, error) {
	existing, err := d.SavedCharacters()
	if err != nil {
		return "", err
	}
	result := data.Added
	if slices.ContainsFunc(existing, func(saved *data.SavedCharacter) bool { return saved.Character.ID == character.ID }) {
		result = data.Updated
	}
	_, err = d.SaveCharacter(character, false)
	return result, err
}

// SyncCharacters updates the user's characters from relays, and publishes the
// ones that relays have lost. It reports those that changed.
func (c *Client) SyncCharacters(ctx context.Context, emit func(*data.OwnCharacter)) error {
	account, err := c.Data.Account()
	if errors.Is(err, data.ErrNoAccount) {
		return nil
	}
	if err != nil {
		return err
	}
	all, err := c.Data.OwnCharacters()
	if err != nil {
		return err
	}
	names := map[string][]string{} // by author, as backups can have others
	for _, own := range all {
		author, name := data.SplitCharacterID(own.ID)
		if name != "" && (own.Published || author == account.PublicKey) {
			names[author] = append(names[author], name)
		}
	}
	found := map[string]nostr.Event{}
	var failures []error
	unreachable := map[string]bool{} // their characters only look lost
	for author, names := range names {
		relays, err := c.authorRelays(ctx, author)
		if err != nil {
			return err
		}
		for batch := range slices.Chunk(names, 50) {
			filter := nostr.Filter{Kinds: []uint16{characterKind}, Authors: []string{author}, Tags: map[string][]string{"d": batch}}
			_, err := c.Pool.Query(ctx, relays, filter, keepNewest(found))
			if err != nil {
				failures = append(failures, err)
				unreachable[author] = true
			}
		}
	}
	var lost []*data.OwnCharacter
	for _, own := range all {
		if event, ok := found[characterAddress(own.ID)]; ok {
			if updated := c.updateOwn(event); updated != nil {
				emit(updated)
			}
			if own.Event == nil || !own.Event.Newer(event) {
				continue
			}
		}
		if own.Published && own.Character != nil && own.Character.Author == account.PublicKey &&
			!own.Character.Deleted && (own.KeepPublished == nil || *own.KeepPublished) {
			lost = append(lost, own)
		}
	}
	if len(lost) == 0 || unreachable[account.PublicKey] {
		return errors.Join(failures...)
	}
	deleted, err := c.deletedAddresses(ctx, account.PublicKey)
	if err != nil {
		return err
	}
	for _, own := range lost {
		event, err := ownEvent(account, own)
		if err != nil {
			continue
		}
		if at, ok := deleted[event.Address()]; ok && at >= event.CreatedAt {
			// Deleted on another device.
			updated, err := c.Data.ChangeOwnCharacter(own.ID, func(own *data.OwnCharacter) bool {
				time := data.Time(at) * 1000
				own.Character.Deleted, own.Character.DeletedAt = true, &time
				return true
			})
			if err == nil {
				emit(updated)
			}
			continue
		}
		if err := c.broadcast(ctx, account, *event); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// keepNewest collects the newest version of each event by address.
func keepNewest(newest map[string]nostr.Event) func(nostr.Event) {
	return func(e nostr.Event) {
		if old, ok := newest[e.Address()]; !ok || e.Newer(old) {
			newest[e.Address()] = e
		}
	}
}

// deletedAddresses returns up to when the author has requested the deletion
// of which replaceable events (NIP-09).
func (c *Client) deletedAddresses(ctx context.Context, author string) (map[string]int64, error) {
	relays, err := c.authorRelays(ctx, author)
	if err != nil {
		return nil, err
	}
	deleted := map[string]int64{}
	_, err = c.Pool.Query(ctx, relays, nostr.Filter{Kinds: []uint16{deletionKind}, Authors: []string{author}}, func(e nostr.Event) {
		for _, tag := range e.Tags {
			if len(tag) > 1 && tag[0] == "a" && strings.Contains(tag[1], ":"+author+":") {
				deleted[tag[1]] = max(deleted[tag[1]], e.CreatedAt)
			}
		}
	})
	return deleted, err
}
