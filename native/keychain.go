package native

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/zalando/go-keyring"

	"charshare/core/store"
)

const (
	keychainService = "charshare"
	keychainUser    = "data-encryption-passphrase"

	// keychainOffName is a file in the data folder that exists if the user
	// doesn't want the keychain to be used. It isn't one of the documents, as
	// it's needed before those can be decrypted.
	keychainOffName = "keychain-off"
	// rememberName is one that exists if the user last chose to have the
	// passphrase remembered.
	rememberName = "keychain-remember"
)

var errKeychainOff = errors.New("the system keychain is turned off in the settings")

func keychainOffPath() (string, error) {
	dir, err := store.DefaultDir()
	return filepath.Join(dir, keychainOffName), err
}

// KeychainOff reports whether the user doesn't want the keychain to be used.
// Nothing else here touches it then.
func KeychainOff() bool {
	path, err := keychainOffPath()
	if err != nil {
		return true
	}
	_, err = os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// UseKeychain changes that. Turning it off also removes a saved passphrase. If
// only that fails, the keychain is off even so.
func UseKeychain(use bool) error {
	path, err := keychainOffPath()
	if err != nil {
		return err
	}
	if use {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	return forgetPassphrase()
}

// Remembering reports what SetRemembering last saved, or false.
func Remembering() bool {
	dir, err := store.DefaultDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, rememberName))
	return err == nil
}

// SetRemembering saves whether the user wants the passphrase to be remembered,
// for when they are asked again.
func SetRemembering(remember bool) error {
	dir, err := store.DefaultDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, rememberName)
	if remember {
		return os.WriteFile(path, nil, 0o600)
	}
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// SavePassphrase remembers the passphrase of the user's data in the credential
// store of the system: macOS Keychain, Windows Credential Manager or Secret
// Service on Linux.
func SavePassphrase(passphrase string) error {
	if KeychainOff() {
		return errKeychainOff
	}
	return keyring.Set(keychainService, keychainUser, passphrase)
}

// SavedPassphrase returns "" if there is none.
func SavedPassphrase() (string, error) {
	if KeychainOff() {
		return "", nil
	}
	passphrase, err := keyring.Get(keychainService, keychainUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	return passphrase, err
}

// ForgetPassphrase does nothing if there is none.
func ForgetPassphrase() error {
	if KeychainOff() {
		return nil
	}
	return forgetPassphrase()
}

func forgetPassphrase() error {
	err := keyring.Delete(keychainService, keychainUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}
