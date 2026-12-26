// Package store keeps the app's data as JSON documents under string keys.
package store

import (
	"errors"
	"regexp"
)

var (
	ErrInUse = errors.New("the data folder is already in use by another charshare app")
	errKey   = errors.New("invalid store key")
)

// Prefix starts every key, as in the web app's IndexedDB.
const Prefix = "charshare:"

var validKey = regexp.MustCompile(`^charshare:[a-z0-9]+(-[a-z0-9]+)*$`)

// Batch is applied completely or not at all, even across a crash.
type Batch struct {
	Put    map[string][]byte
	Delete []string
}

type Store interface {
	// Get returns nil if the key doesn't exist.
	Get(key string) ([]byte, error)
	Keys() ([]string, error)
	Write(Batch) error
}
