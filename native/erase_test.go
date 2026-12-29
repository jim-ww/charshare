package native

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zalando/go-keyring"

	"charshare/core/store"
)

func TestEraseRest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(store.DirEnv, dir)
	keyring.MockInit()
	for _, off := range []bool{false, true} {
		images, err := ImageBackupDir()
		if err != nil {
			t.Fatal(err)
		}
		for _, err := range []error{
			SavePassphrase("a"), SetRemembering(true), UseKeychain(!off),
			os.MkdirAll(images, 0o700), os.WriteFile(filepath.Join(images, "a"), nil, 0o600),
			EraseRest(),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
			t.Errorf("left %v, %v", left, err)
		}
		if passphrase, err := SavedPassphrase(); passphrase != "" || err != nil || KeychainOff() {
			t.Errorf("got %q, %v", passphrase, err)
		}
	}
}
