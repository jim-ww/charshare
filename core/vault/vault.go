// Package vault adds optional passphrase encryption to a store.
//
// A random data key encrypts every document with AES-256-GCM. The data key is
// itself encrypted with a key derived from the passphrase, so changing the
// passphrase doesn't rewrite any data. The format is the web app's.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"hash/maphash"
	"reflect"
	"strings"
	"sync"

	"charshare/core/jsonx"
	"charshare/core/store"
)

const (
	metaKey = store.Prefix + "encryption-meta"

	metaVersion   = 1
	iterations    = 250_000
	maxIterations = 10_000_000
	keySize       = 32
	saltSize      = 16
	nonceSize     = 12
)

var (
	ErrLocked     = errors.New("Data is locked — unlock it first")
	ErrPassphrase = errors.New("Incorrect passphrase")
	ErrEnabled    = errors.New("Encryption is already enabled")
	ErrDisabled   = errors.New("Encryption is not enabled")
	ErrNotEmpty   = errors.New("There is already data here")
	errDamaged    = errors.New("encrypted data is damaged")
	errReserved   = errors.New("this key is reserved for encryption settings")
)

// KDF is PBKDF2 with SHA-256. Browsers have a much faster native one.
type KDF func(passphrase string, salt []byte, iterations, size int) ([]byte, error)

func NativeKDF(passphrase string, salt []byte, iterations, size int) ([]byte, error) {
	return pbkdf2.Key(sha256.New, passphrase, salt, iterations, size)
}

// GCM is AES-256-GCM with a nonce of 12 bytes and the tag at the end of the
// sealed data. Browsers have a much faster native one.
type GCM interface {
	Seal(key, nonce, plain []byte) ([]byte, error)
	Open(key, nonce, sealed []byte) ([]byte, error)
}

type nativeGCM struct{}

func (nativeGCM) Seal(key, nonce, plain []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nonce, plain, nil), nil
}

func (nativeGCM) Open(key, nonce, sealed []byte) ([]byte, error) { return open(key, nonce, sealed) }

type meta struct {
	Version    int    `json:"version"`
	Salt       []byte `json:"salt"`
	Iterations int    `json:"iterations"`
	WrapIV     []byte `json:"wrapIv"`
	WrappedDEK []byte `json:"wrappedDek"`
}

type envelope struct {
	IV   []byte `json:"iv"`
	Data []byte `json:"data"`
}

type Vault struct {
	store store.Store
	kdf   KDF
	gcm   GCM

	mu   sync.Mutex
	key  []byte // nil while locked or not encrypted
	meta *meta  // nil if not encrypted
	// decoded holds what Read returned, only while unlocked.
	decoded map[string]decoded
}

// decoded is a document and the hash of its stored form, which may be
// encrypted.
type decoded struct {
	hash  uint64
	value any
}

var hashSeed = maphash.MakeSeed()

func Open(s store.Store, kdf KDF) (*Vault, error) { return OpenWith(s, kdf, nil) }

// OpenWith uses the platform's own encryption for documents, unless gcm is nil.
func OpenWith(s store.Store, kdf KDF, gcm GCM) (*Vault, error) {
	if gcm == nil {
		gcm = nativeGCM{}
	}
	v := &Vault{store: s, kdf: kdf, gcm: gcm}
	return v, v.refresh()
}

// refresh rereads the encryption settings, which another browser tab may have
// changed. The key is kept only if it still fits the data.
func (v *Vault) refresh() error {
	m, err := v.readMeta()
	if err != nil || reflect.DeepEqual(m, v.meta) {
		return err
	}
	v.meta = m
	if m == nil || v.key != nil && !v.keyFits() {
		v.key, v.decoded = nil, nil
	}
	return nil
}

func (v *Vault) readMeta() (*meta, error) {
	data, err := v.store.Get(metaKey)
	if err != nil || data == nil {
		return nil, err
	}
	return parseMeta(data)
}

func parseMeta(data []byte) (*meta, error) {
	var m meta
	if err := jsonx.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("reading encryption settings: %w", err)
	}
	if m.Version != metaVersion {
		return nil, fmt.Errorf("data was encrypted by a newer version of the app (format %d)", m.Version)
	}
	if m.Iterations < 1 || m.Iterations > maxIterations || len(m.WrapIV) != nonceSize {
		return nil, errors.New("encryption settings are damaged")
	}
	return &m, nil
}

func (v *Vault) keyFits() bool {
	keys, err := v.store.Keys()
	if err != nil {
		return false
	}
	for _, key := range keys {
		if key == metaKey {
			continue
		}
		data, err := v.store.Get(key)
		if err != nil {
			return false
		}
		_, err = v.decrypt(data)
		return err == nil
	}
	return false
}

type Status struct {
	Encrypted bool `json:"encrypted"`
	Locked    bool `json:"locked"`
	Empty     bool `json:"empty"` // nothing has ever been saved
}

func (v *Vault) Status() (Status, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.refresh(); err != nil {
		return Status{}, err
	}
	keys, err := v.store.Keys()
	return Status{Encrypted: v.meta != nil, Locked: v.meta != nil && v.key == nil, Empty: len(keys) == 0}, err
}

// Import fills an empty store with the raw documents of another one, which
// may be encrypted.
func (v *Vault) Import(documents map[string]jsontext.Value) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	keys, err := v.store.Keys()
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		return ErrNotEmpty
	}
	put := map[string][]byte{}
	for key, data := range documents {
		put[key] = data
	}
	if data, ok := put[metaKey]; ok {
		if _, err := parseMeta(data); err != nil {
			return err
		}
	}
	if err := v.store.Write(store.Batch{Put: put}); err != nil {
		return err
	}
	return v.refresh()
}

// Get decodes a document into out, reporting whether it exists.
func (v *Vault) Get(key string, out any) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if key == metaKey {
		return false, errReserved
	}
	if err := v.refresh(); err != nil {
		return false, err
	}
	data, err := v.store.Get(key)
	if err != nil || data == nil {
		return false, err
	}
	return true, v.decode(key, data, out)
}

func (v *Vault) decode(key string, data []byte, out any) error {
	if v.meta != nil {
		var err error
		if data, err = v.decrypt(data); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	if err := jsonx.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

// Read is like Get, but only decodes a document again once it has changed. It
// returns the zero value if there is none. Callers share the result, so they
// must not change it.
func Read[T any](v *Vault, key string) (T, error) {
	var out T
	v.mu.Lock()
	defer v.mu.Unlock()
	if key == metaKey {
		return out, errReserved
	}
	if err := v.refresh(); err != nil {
		return out, err
	}
	data, err := v.store.Get(key)
	if err != nil || data == nil {
		return out, err
	}
	hash := maphash.Bytes(hashSeed, data)
	if known, ok := v.decoded[key]; ok && known.hash == hash && (v.meta == nil || v.key != nil) {
		if value, ok := known.value.(T); ok {
			return value, nil
		}
	}
	if err := v.decode(key, data, &out); err != nil {
		return out, err
	}
	v.remember(key, hash, out)
	return out, nil
}

func (v *Vault) remember(key string, hash uint64, value any) {
	if v.decoded == nil {
		v.decoded = map[string]decoded{}
	}
	v.decoded[key] = decoded{hash, value}
}

func (v *Vault) Set(key string, value any) error {
	if key == metaKey {
		return errReserved
	}
	data, err := jsonx.Marshal(value)
	if err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	_, err = v.write(key, data)
	return err
}

// Write saves a document that is encoded already, and keeps value for Read.
func Write[T any](v *Vault, key string, data []byte, value T) error {
	if key == metaKey {
		return errReserved
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	stored, err := v.write(key, data)
	if err == nil {
		v.remember(key, maphash.Bytes(hashSeed, stored), value)
	}
	return err
}

// write returns what it stored.
func (v *Vault) write(key string, data []byte) ([]byte, error) {
	if err := v.refresh(); err != nil {
		return nil, err
	}
	if v.meta != nil {
		var err error
		if data, err = v.encrypt(v.key, data); err != nil {
			return nil, err
		}
	}
	return data, v.store.Write(store.Batch{Put: map[string][]byte{key: data}})
}

func (v *Vault) Delete(key string) error {
	if key == metaKey {
		return errReserved
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.store.Write(store.Batch{Delete: []string{key}})
}

func (v *Vault) Unlock(passphrase string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.unlock(passphrase)
}

func (v *Vault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	clear(v.key)
	v.key, v.decoded = nil, nil
}

// Enable encrypts all existing data.
func (v *Vault) Enable(passphrase string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.refresh(); err != nil {
		return err
	}
	if v.meta != nil {
		return ErrEnabled
	}
	key := random(keySize)
	m, metaData, err := v.wrap(key, passphrase)
	if err != nil {
		return err
	}
	put, err := v.convertAll(func(data []byte) ([]byte, error) { return v.encrypt(key, data) })
	if err != nil {
		return err
	}
	put[metaKey] = metaData
	if err := v.store.Write(store.Batch{Put: put}); err != nil {
		return err
	}
	v.meta, v.key = m, key
	return nil
}

// Disable decrypts all data.
func (v *Vault) Disable(passphrase string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.unlock(passphrase); err != nil {
		return err
	}
	put, err := v.convertAll(v.decrypt)
	if err != nil {
		return err
	}
	if err := v.store.Write(store.Batch{Put: put, Delete: []string{metaKey}}); err != nil {
		return err
	}
	v.meta, v.key = nil, nil
	return nil
}

func (v *Vault) ChangePassphrase(old, new string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.unlock(old); err != nil {
		return err
	}
	m, metaData, err := v.wrap(v.key, new)
	if err != nil {
		return err
	}
	if err := v.store.Write(store.Batch{Put: map[string][]byte{metaKey: metaData}}); err != nil {
		return err
	}
	v.meta = m
	return nil
}

// Erase deletes everything, also while locked, and leaves the vault empty and
// not encrypted.
func (v *Vault) Erase() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	keys, err := v.store.Keys()
	if err != nil {
		return err
	}
	if err := v.store.Write(store.Batch{Delete: keys}); err != nil {
		return err
	}
	clear(v.key)
	v.meta, v.key, v.decoded = nil, nil, nil
	return nil
}

func (v *Vault) unlock(passphrase string) error {
	if err := v.refresh(); err != nil {
		return err
	}
	if v.meta == nil {
		return ErrDisabled
	}
	wrapper, err := v.kdf(passphrase, v.meta.Salt, v.meta.Iterations, keySize)
	if err != nil {
		return err
	}
	key, err := open(wrapper, v.meta.WrapIV, v.meta.WrappedDEK)
	if err != nil || len(key) != keySize {
		return ErrPassphrase
	}
	v.key = key
	return nil
}

func (v *Vault) wrap(key []byte, passphrase string) (*meta, []byte, error) {
	m := &meta{Version: metaVersion, Salt: random(saltSize), Iterations: iterations, WrapIV: random(nonceSize)}
	wrapper, err := v.kdf(passphrase, m.Salt, m.Iterations, keySize)
	if err != nil {
		return nil, nil, err
	}
	aead, err := newAEAD(wrapper)
	if err != nil {
		return nil, nil, err
	}
	m.WrappedDEK = aead.Seal(nil, m.WrapIV, key, nil)
	data, err := jsonx.Marshal(m)
	return m, data, err
}

func (v *Vault) convertAll(convert func([]byte) ([]byte, error)) (map[string][]byte, error) {
	keys, err := v.store.Keys()
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, key := range keys {
		if key == metaKey || !strings.HasPrefix(key, store.Prefix) {
			continue
		}
		data, err := v.store.Get(key)
		if err != nil {
			return nil, err
		}
		if out[key], err = convert(data); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
	}
	return out, nil
}

func (v *Vault) decrypt(data []byte) ([]byte, error) {
	return v.decryptWith(v.key, data)
}

func (v *Vault) decryptWith(key, data []byte) ([]byte, error) {
	if key == nil {
		return nil, ErrLocked
	}
	var e envelope
	if err := jsonx.Unmarshal(data, &e); err != nil {
		return nil, err
	}
	if len(e.IV) != nonceSize {
		return nil, errDamaged
	}
	return v.gcm.Open(key, e.IV, e.Data)
}

func (v *Vault) encrypt(key, data []byte) ([]byte, error) {
	if key == nil {
		return nil, ErrLocked
	}
	nonce := random(nonceSize)
	sealed, err := v.gcm.Seal(key, nonce, data)
	if err != nil {
		return nil, err
	}
	return jsonx.Marshal(envelope{IV: nonce, Data: sealed})
}

func open(key, nonce, data []byte) ([]byte, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	if len(nonce) != nonceSize {
		return nil, errDamaged
	}
	return aead.Open(nil, nonce, data, nil)
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func random(size int) []byte {
	b := make([]byte, size)
	rand.Read(b) // never fails
	return b
}
