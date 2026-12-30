package data

import (
	"encoding/json/jsontext"
	"errors"
	"reflect"
	"strings"

	"charshare/core/jsonx"
	"charshare/core/nostr"
	"charshare/core/store"
)

const (
	ownCharactersKey   = store.Prefix + "my-characters"
	savedCharactersKey = store.Prefix + "saved-characters"
)

var ErrCharacterNotFound = errors.New("Character not found.")

type Media struct {
	URL  string `json:"url"`
	Type string `json:"type"` // image or video
}

// CharacterFields are what the author writes.
type CharacterFields struct {
	Name               string   `json:"name"`
	Media              []Media  `json:"media"`
	Description        string   `json:"description"`
	Personality        string   `json:"personality"`
	Scenario           string   `json:"scenario"`
	Tags               []string `json:"tags"`
	NSFW               bool     `json:"nsfw"`
	Language           string   `json:"language"` // ISO 639-1 code
	SystemPrompt       string   `json:"system_prompt"`
	FirstMessage       string   `json:"first_message"`
	AlternateGreetings []string `json:"alternate_greetings"`
	ExampleDialogues   []string `json:"example_dialogues"`
	CommentsEnabled    bool     `json:"comments_enabled"`
	SlideshowEnabled   bool     `json:"slideshow_enabled"`
}

type Character struct {
	ID      string  `json:"id"`      // see CharacterID
	Version float64 `json:"version"` // goes up with every edit
	CharacterFields
	ForkedFrom Ref    `json:"forked_from"`
	Author     string `json:"author"` // public key
	CreatedAt  Time   `json:"created_at"`
	UpdatedAt  Time   `json:"updated_at"`
	Deleted    bool   `json:"deleted"`
	DeletedAt  *Time  `json:"deleted_at"`
}

// CharacterID combines the author's public key and a name that is unique
// among their characters.
func CharacterID(author, name string) string { return author + ":" + name }

// SplitCharacterID returns empty strings if the ID isn't valid.
func SplitCharacterID(id string) (author, name string) {
	author, name, ok := strings.Cut(id, ":")
	if !ok || !nostr.IsPublicKey(author) {
		return "", ""
	}
	return author, name
}

// Normalize fills in fields that older versions of the app didn't save.
func (c *Character) Normalize() {
	c.Media = append([]Media{}, c.Media...)
	c.Tags = append([]string{}, c.Tags...)
	c.AlternateGreetings = append([]string{}, c.AlternateGreetings...)
	c.ExampleDialogues = append([]string{}, c.ExampleDialogues...)
}

// Same reports whether two characters have the same contents.
func (c *Character) Same(other *Character) bool {
	a, b := *c, *other
	a.Normalize()
	b.Normalize()
	return reflect.DeepEqual(a, b)
}

// OwnCharacter is a character that the user made, or restored from a backup.
type OwnCharacter struct {
	ID        string `json:"id"`
	Published bool   `json:"published"`
	// Character is the last known version if published.
	Character *Character `json:"character,omitzero"`
	// KeepPublished is whether to publish it again when relays lose it. The
	// user hasn't decided if it's nil.
	KeepPublished *bool `json:"keepPublished,omitzero"`
	// Event is what was published. Older versions of the app didn't keep it.
	Event   *nostr.Event   `json:"event,omitzero"`
	Unknown jsontext.Value `json:",embed"`
}

func decodeOwnCharacter(raw jsontext.Value) (*OwnCharacter, error) {
	var own OwnCharacter
	if err := decode(raw, "character", &own); err != nil {
		return nil, err
	}
	if own.Character != nil {
		own.Character.Normalize()
	}
	return &own, nil
}

// OwnCharacters returns all readable ones in the order they were added.
func (d *Data) OwnCharacters() ([]*OwnCharacter, error) {
	items, err := d.load(ownCharactersKey)
	if err != nil {
		return nil, err
	}
	all := []*OwnCharacter{}
	for _, raw := range items.All() {
		if own, err := decodeOwnCharacter(raw); err == nil {
			all = append(all, own)
		}
	}
	return all, nil
}

// OwnCharacter returns nil if there is none with this ID.
func (d *Data) OwnCharacter(id string) (*OwnCharacter, error) {
	items, err := d.load(ownCharactersKey)
	if err != nil {
		return nil, err
	}
	raw, ok := items.Get(id)
	if !ok {
		return nil, nil
	}
	return decodeOwnCharacter(raw)
}

func (d *Data) SaveOwnCharacter(own *OwnCharacter) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return put(d, ownCharactersKey, own.ID, own)
}

// ChangeOwnCharacter saves the character if change returns true. It returns
// ErrCharacterNotFound if it's gone.
func (d *Data) ChangeOwnCharacter(id string, change func(*OwnCharacter) bool) (*OwnCharacter, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	own, err := d.OwnCharacter(id)
	if err != nil {
		return nil, err
	}
	if own == nil {
		return nil, ErrCharacterNotFound
	}
	if !change(own) {
		return own, nil
	}
	return own, put(d, ownCharactersKey, id, own)
}

func (d *Data) RemoveOwnCharacter(id string) error { return d.remove(ownCharactersKey, id) }

func (d *Data) remove(key, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	items, err := d.load(key)
	if err != nil {
		return err
	}
	items.Delete(id)
	return d.save(key, items)
}

// SavedCharacter is a copy of someone else's character, which stays usable if
// the author deletes it or no relay has it.
type SavedCharacter struct {
	Character *Character `json:"character"`
	// Auto means that it was saved for a chat, not by the user.
	Auto    bool           `json:"auto"`
	Unknown jsontext.Value `json:",embed"`
}

func (d *Data) SavedCharacters() ([]*SavedCharacter, error) {
	items, err := d.load(savedCharactersKey)
	if err != nil {
		return nil, err
	}
	all := []*SavedCharacter{}
	for _, raw := range items.All() {
		if saved := decodeSaved(raw); saved != nil {
			all = append(all, saved)
		}
	}
	return all, nil
}

// decodeSaved returns nil if it can't be read.
func decodeSaved(raw jsontext.Value) *SavedCharacter {
	var saved SavedCharacter
	if decode(raw, "character", &saved) != nil || saved.Character == nil {
		return nil
	}
	saved.Character.Normalize()
	return &saved
}

// IsSaved is whether there is a readable copy of the character.
func (d *Data) IsSaved(id string) (bool, error) {
	items, err := d.load(savedCharactersKey)
	if err != nil {
		return false, err
	}
	raw, ok := items.Get(id)
	return ok && decodeSaved(raw) != nil, nil
}

// SaveCharacter saves a copy or updates it. Once saved by the user, it stays
// that way.
func (d *Data) SaveCharacter(character *Character, auto bool) (*SavedCharacter, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	normalized := *character // the caller's one may be in use
	normalized.Normalize()
	saved := &SavedCharacter{Character: &normalized, Auto: auto}
	items, err := d.load(savedCharactersKey)
	if err != nil {
		return nil, err
	}
	var existing SavedCharacter
	if raw, ok := items.Get(character.ID); ok && jsonx.Unmarshal(raw, &existing) == nil {
		saved.Auto = auto && existing.Auto
	}
	return saved, d.putIn(items, savedCharactersKey, character.ID, saved)
}

// UpdateSavedCharacter replaces the copy, if there is one, with a newer
// version.
func (d *Data) UpdateSavedCharacter(character *Character) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	items, err := d.load(savedCharactersKey)
	if err != nil {
		return err
	}
	var saved SavedCharacter
	raw, ok := items.Get(character.ID)
	if !ok || jsonx.Unmarshal(raw, &saved) != nil {
		return nil
	}
	if saved.Character != nil && (saved.Character.UpdatedAt > character.UpdatedAt || saved.Character.Same(character)) {
		return nil
	}
	saved.Character = character
	return d.putIn(items, savedCharactersKey, character.ID, &saved)
}

func (d *Data) RemoveSavedCharacter(id string) error { return d.remove(savedCharactersKey, id) }

const deletedCommentsKey = store.Prefix + "comment-delete-requests"

// DeletedComments returns when the user asked relays to delete which of their
// comments, as relays may not do it.
func (d *Data) DeletedComments() (map[string]Time, error) {
	deleted := map[string]Time{}
	_, err := d.vault.Get(deletedCommentsKey, &deleted)
	return deleted, err
}

func (d *Data) SaveDeletedComment(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return put(d, deletedCommentsKey, id, d.timestamp())
}
