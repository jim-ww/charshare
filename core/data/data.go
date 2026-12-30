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
)

// Data reads and writes the vault on every call, as another browser tab may
// have changed it.
type Data struct {
	vault *vault.Vault
	now   func() time.Time
	mu    sync.Mutex
	// batch holds the documents used in a Batch, by key. It's nil outside.
	batch map[string]*batched
}

type batched struct {
	items   collection
	changed bool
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
	if known := d.batch[key]; known != nil {
		return known.items.Clone(), nil
	}
	items, err := vault.Read[collection](d.vault, key)
	if d.batch != nil && err == nil {
		d.batch[key] = &batched{items: items}
	}
	return items.Clone(), err
}

// Batch lets f change many chats, personas or characters, and saves them all at
// once at the end, also if f fails. Meanwhile nothing else can be changed, so f
// must not wait for the network, and only use the Data it's given.
func (d *Data) Batch(f func(*Data) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	batch := &Data{vault: d.vault, now: d.now, batch: map[string]*batched{}}
	err := f(batch)
	for key, document := range batch.batch {
		if !document.changed {
			continue
		}
		if saveErr := d.save(key, document.items); saveErr != nil {
			return errors.Join(err, saveErr)
		}
	}
	return err
}

// save doesn't parse the items again, as that would take most of the time.
func (d *Data) save(key string, items collection) error {
	if d.batch != nil {
		d.batch[key] = &batched{items, true}
		return nil
	}
	size := 2
	for id, raw := range items.All() {
		size += len(id) + len(raw) + 8
	}
	out := append(make([]byte, 0, size), '{')
	for id, raw := range items.All() {
		name, err := jsonx.Marshal(id)
		if err != nil {
			return err
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(append(append(out, name...), ':'), raw...)
	}
	return vault.Write(d.vault, key, append(out, '}'), items)
}

// put saves one item without changing any other.
func put(d *Data, key, id string, item any) error {
	items, err := d.load(key)
	if err != nil {
		return err
	}
	return d.putIn(items, key, id, item)
}

// putIn is put for a document that is already loaded.
func (d *Data) putIn(items collection, key, id string, item any) error {
	raw, err := jsonx.Marshal(item)
	if err != nil {
		return err
	}
	items.Set(id, raw)
	return d.save(key, items)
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
	return result, d.save(key, items)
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
