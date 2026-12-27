package native

import (
	"errors"

	"github.com/zalando/go-keyring"
)

const (
	keychainService = "charshare"
	keychainUser    = "data-encryption-passphrase"
)

// SavePassphrase remembers the passphrase of the user's data in the credential
// store of the system: macOS Keychain, Windows Credential Manager or Secret
// Service on Linux.
func SavePassphrase(passphrase string) error {
	return keyring.Set(keychainService, keychainUser, passphrase)
}

// SavedPassphrase returns "" if there is none.
func SavedPassphrase() (string, error) {
	passphrase, err := keyring.Get(keychainService, keychainUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	return passphrase, err
}

// ForgetPassphrase does nothing if there is none.
func ForgetPassphrase() error {
	err := keyring.Delete(keychainService, keychainUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}
