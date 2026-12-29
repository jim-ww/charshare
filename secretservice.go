package main

import "charshare/native"

// The credential store of the system lets the user open their encrypted data
// without entering the passphrase each time. Browsers have nothing like it.
// These return an error message last, or "" on success.

func (a *App) SecretServiceSet(passphrase string) string {
	return message(native.SavePassphrase(passphrase))
}

// SecretServiceGet returns two empty strings if nothing is saved.
func (a *App) SecretServiceGet() (string, string) {
	passphrase, err := native.SavedPassphrase()
	return passphrase, message(err)
}

// SecretServiceOff reports whether the user doesn't want it to be used.
func (a *App) SecretServiceOff() bool { return native.KeychainOff() }

// SecretServiceUse can fail to remove a saved passphrase, but be off even so.
func (a *App) SecretServiceUse(use bool) string { return message(native.UseKeychain(use)) }

func (a *App) SecretServiceDelete() string { return message(native.ForgetPassphrase()) }

// SecretServiceRemembering reports what SecretServiceSetRemembering last saved:
// whether the user wants the passphrase to be saved.
func (a *App) SecretServiceRemembering() bool { return native.Remembering() }

func (a *App) SecretServiceSetRemembering(remember bool) string {
	return message(native.SetRemembering(remember))
}

// EraseRest deletes what the desktop app keeps outside of the core's data.
func (a *App) EraseRest() string { return message(native.EraseRest()) }
