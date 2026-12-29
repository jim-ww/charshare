package native

import (
	"errors"
	"os"
	"path/filepath"

	"charshare/core/store"
)

// ImageBackupDir is where the terminal app keeps copies of images.
func ImageBackupDir() (string, error) {
	dir, err := store.DefaultDir()
	return filepath.Join(dir, "images"), err
}

// EraseRest deletes what is kept outside of the documents, and uses the
// keychain again, which is the default.
func EraseRest() error {
	dir, err := ImageBackupDir()
	if err == nil {
		err = os.RemoveAll(dir)
	}
	err = errors.Join(err, ForgetPassphrase(), SetRemembering(false))
	if KeychainOff() {
		err = errors.Join(err, UseKeychain(true))
	}
	return err
}
