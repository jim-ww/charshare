// Package store keeps the app's data as JSON documents under string keys.
package store

import (
	"errors"
	"regexp"
)

var (
	ErrChanged = errors.New("something else has just changed this, try again")
	ErrInUse   = errors.New("the data folder is already in use by another charshare app")
	errKey     = errors.New("invalid store key")
)

// Prefix starts every key, as in the web app's IndexedDB.
const Prefix = "charshare:"

var validKey = regexp.MustCompile(`^charshare:[a-z0-9]+(-[a-z0-9]+)*$`)

// Batch is applied completely or not at all, even across a crash.
type Batch struct {
	Put    map[string][]byte
	Delete []string
	// Expect holds documents that the batch is based on, or nil for ones that
	// didn't exist. A store that others can write to at the same time, such as
	// another browser tab, has to compare them in the transaction itself and
	// return ErrChanged if one differs. The vault has compared them shortly
	// before.
	Expect map[string][]byte
}

type Store interface {
	// Get returns nil if the key doesn't exist.
	Get(key string) ([]byte, error)
	Keys() ([]string, error)
	Write(Batch) error
}
