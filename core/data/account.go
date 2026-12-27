package data

import (
	"encoding/json/jsontext"
	"errors"

	"charshare/core/identity"
	"charshare/core/store"
)

const (
	keyringKey    = store.Prefix + "keyring"
	registeredKey = store.Prefix + "account-registered"
	contactsKey   = store.Prefix + "contacts"
)

// ErrNoAccount means that the user only has a local identity, which nobody
// has been told about.
var ErrNoAccount = errors.New("Create an account to do this.")

// Account returns the keys to publish with.
func (d *Data) Account() (identity.Keyring, error) {
	var keyring identity.Keyring
	registered := false
	if _, err := d.vault.Get(registeredKey, &registered); err != nil {
		return keyring, err
	}
	found, err := d.vault.Get(keyringKey, &keyring)
	if err != nil {
		return keyring, err
	}
	if !registered || !found {
		return keyring, ErrNoAccount
	}
	return keyring, nil
}

// Contacts returns the last known contact list event of the user, by public
// key.
func (d *Data) Contacts(pubkey string) (jsontext.Value, error) {
	lists, err := d.load(contactsKey)
	if err != nil {
		return nil, err
	}
	raw, _ := lists.Get(pubkey)
	return raw, nil
}

func (d *Data) SaveContacts(pubkey string, event any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return put(d, contactsKey, pubkey, event)
}
