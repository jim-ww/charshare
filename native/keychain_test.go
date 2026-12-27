package native

import (
	"errors"
	"testing"

	"github.com/zalando/go-keyring"

	"charshare/core/store"
)

func TestKeychain(t *testing.T) {
	t.Setenv(store.DirEnv, t.TempDir())
	keyring.MockInit()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	saved := func(want string) {
		t.Helper()
		if got, err := SavedPassphrase(); got != want || err != nil {
			t.Errorf("got %q, %v", got, err)
		}
	}
	if KeychainOff() {
		t.Error("off by default")
	}
	check(UseKeychain(true))
	check(SavePassphrase("a"))
	saved("a")

	check(UseKeychain(false))
	if _, err := keyring.Get(keychainService, keychainUser); !errors.Is(err, keyring.ErrNotFound) {
		t.Error("still in the keychain")
	}
	if !KeychainOff() || SavePassphrase("b") == nil {
		t.Error("still in use")
	}
	check(UseKeychain(true))
	saved("")

	// While off, a keychain that doesn't work isn't noticed.
	broken := errors.New("broken")
	keyring.MockInitWithError(broken)
	if err := UseKeychain(false); !errors.Is(err, broken) || !KeychainOff() {
		t.Errorf("got %v", err)
	}
	saved("")
	check(ForgetPassphrase())
}
