// Package data holds the user's chats, personas and preferences, and the
// rules for changing them.
package data

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"sync"
	"time"

	"charshare/core/jsonx"
	"charshare/core/store"
	"charshare/core/vault"
)

const (
	chatsKey       = store.Prefix + "chats"
	personasKey    = store.Prefix + "personas"
	preferencesKey = store.Prefix + "preferences"
	profileKey     = store.Prefix + "own-profile"
)

// Data reads and writes the vault on every call, as another browser tab may
// have changed it.
type Data struct {
	vault *vault.Vault
	now   func() time.Time
	mu    sync.Mutex
}

func New(v *vault.Vault) *Data { return &Data{vault: v, now: time.Now} }

// Time is a JavaScript timestamp in milliseconds. Imported data may hold
// fractions.
type Time = float64

func (d *Data) timestamp() Time { return Time(d.now().UnixMilli()) }

// Ref is a string that is null in JSON when empty.
type Ref string

func (r Ref) MarshalJSONTo(e *jsontext.Encoder) error {
	if r == "" {
		return e.WriteToken(jsontext.Null)
	}
	return e.WriteToken(jsontext.String(string(r)))
}

func (r *Ref) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	return json.UnmarshalDecode(d, (*string)(r)) // null becomes ""
}

// collection is a document of items by ID. Items stay undecoded until needed,
// so one that can't be read never affects the others.
type collection = jsonx.Map[jsontext.Value]

func (d *Data) load(key string) (collection, error) {
	var items collection
	_, err := d.vault.Get(key, &items)
	return items, err
}

// put saves one item without changing any other.
func put(d *Data, key, id string, item any) error {
	items, err := d.load(key)
	if err != nil {
		return err
	}
	raw, err := jsonx.Marshal(item)
	if err != nil {
		return err
	}
	items.Set(id, raw)
	return d.vault.Set(key, items)
}

// Restored is the outcome of restoring an item from a backup.
type Restored string

const (
	Added   Restored = "added"
	Updated Restored = "updated"
	Skipped Restored = "skipped" // identical to the existing one
	// Conflict means that a different item with the same ID exists. Nothing
	// was changed; the user has to decide.
	Conflict Restored = "conflict"
)

func restore(d *Data, key, id string, item any, replace bool) (Restored, error) {
	if id == "" {
		return "", errors.New("the backup has an item without an ID")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	items, err := d.load(key)
	if err != nil {
		return "", err
	}
	raw, err := jsonx.Marshal(item)
	if err != nil {
		return "", err
	}
	result := Added
	if existing, ok := items.Get(id); ok {
		if sameJSON(existing, raw) {
			return Skipped, nil
		}
		if !replace {
			return Conflict, nil
		}
		result = Updated
	}
	items.Set(id, raw)
	return result, d.vault.Set(key, items)
}

func sameJSON(a, b jsontext.Value) bool {
	a, b = a.Clone(), b.Clone()
	options := []jsontext.Options{jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true)}
	return a.Canonicalize(options...) == nil && b.Canonicalize(options...) == nil && string(a) == string(b)
}

func decode(raw jsontext.Value, what string, out any) error {
	if err := jsonx.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("this %s can't be read: %w", what, err)
	}
	return nil
}
