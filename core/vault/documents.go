package vault

import (
	"bytes"
	"errors"
	"hash/maphash"
	"slices"
	"sync"

	"charshare/core/store"
)

// parallelReads matters in browsers, where each one waits for IndexedDB.
const parallelReads = 16

// Document is a stored document, which is only decrypted if needed.
type Document struct {
	// Value is what was remembered for it, or nil if it has changed since.
	// Everyone shares it, so it must not be changed.
	Value any

	vault     *Vault
	key       string
	stored    []byte
	hash      uint64
	encrypted bool
	secret    []byte
}

// Documents reads several documents. Missing ones are nil.
func (v *Vault) Documents(keys ...string) ([]*Document, error) {
	if slices.Contains(keys, metaKey) {
		return nil, errReserved
	}
	v.mu.Lock()
	if err := v.refresh(); err != nil {
		v.mu.Unlock()
		return nil, err
	}
	encrypted, secret := v.meta != nil, slices.Clone(v.key)
	v.mu.Unlock()
	if encrypted && secret == nil {
		return nil, ErrLocked
	}
	out, failures := make([]*Document, len(keys)), make([]error, len(keys))
	var wg sync.WaitGroup
	for worker := range min(parallelReads, len(keys)) {
		wg.Go(func() {
			for i := worker; i < len(keys); i += parallelReads {
				data, err := v.store.Get(keys[i])
				if failures[i] = err; data != nil {
					out[i] = &Document{
						vault: v, key: keys[i], stored: data, hash: maphash.Bytes(hashSeed, data), encrypted: encrypted, secret: secret,
					}
				}
			}
		})
	}
	wg.Wait()
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, d := range out {
		if d == nil {
			continue
		}
		if known, ok := v.decoded[d.key]; ok && known.hash == d.hash {
			d.Value = known.value
		}
	}
	return out, nil
}

// Plain returns the JSON.
func (d *Document) Plain() ([]byte, error) {
	if !d.encrypted {
		return d.stored, nil
	}
	return d.vault.decryptWith(d.secret, d.stored)
}

// Remember keeps a value for as long as the document doesn't change and the
// vault isn't locked.
func (d *Document) Remember(value any) {
	d.vault.mu.Lock()
	defer d.vault.mu.Unlock()
	if !d.encrypted || bytes.Equal(d.secret, d.vault.key) {
		d.vault.remember(d.key, d.hash, value)
	}
}

// Replace changes what is remembered for a document, if anything is.
func (v *Vault) Replace(key string, change func(any) any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if known, ok := v.decoded[key]; ok {
		v.remember(key, known.hash, change(known.value))
	}
}

// Keys returns the keys of all documents.
func (v *Vault) Keys() ([]string, error) { return v.store.Keys() }

// Content is a new version of a document.
type Content struct {
	JSON  []byte
	Value any // to remember, or nil
}

// Change is applied completely or not at all.
type Change struct {
	Put    map[string]Content
	Delete []string
	// Expect holds what the change is based on, or nil for documents that didn't
	// exist. Apply returns store.ErrChanged if any is different by now.
	Expect map[string]*Document
}

func (v *Vault) Apply(change Change) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.refresh(); err != nil {
		return err
	}
	if v.meta != nil && v.key == nil {
		return ErrLocked
	}
	batch := store.Batch{Put: make(map[string][]byte, len(change.Put)), Delete: change.Delete, Expect: map[string][]byte{}}
	for key, content := range change.Put {
		if key == metaKey {
			return errReserved
		}
		data := content.JSON
		if v.meta != nil {
			var err error
			if data, err = v.encrypt(v.key, data); err != nil {
				return err
			}
		}
		batch.Put[key] = data
	}
	if slices.Contains(change.Delete, metaKey) {
		return errReserved
	}
	for key, document := range change.Expect {
		var stored []byte
		if document != nil {
			stored = document.stored
		}
		current, err := v.store.Get(key)
		if err != nil {
			return err
		}
		if (current == nil) != (stored == nil) || !bytes.Equal(current, stored) {
			return store.ErrChanged
		}
		batch.Expect[key] = stored
	}
	if err := v.store.Write(batch); err != nil {
		return err
	}
	for _, key := range change.Delete {
		delete(v.decoded, key)
	}
	for key, content := range change.Put {
		if content.Value != nil {
			v.remember(key, maphash.Bytes(hashSeed, batch.Put[key]), content.Value)
		} else {
			delete(v.decoded, key)
		}
	}
	return nil
}
