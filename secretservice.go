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

func (a *App) SecretServiceDelete() string { return message(native.ForgetPassphrase()) }
