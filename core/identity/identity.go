// Package identity holds the user's Nostr keypair and its backup format.
package identity

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"

	"charshare/core/jsonx"
	"charshare/core/nip19"
)

const backupVersion = 2

var (
	ErrNotBackup    = errors.New("That doesn't look like a valid backup file.")
	ErrOldBackup    = errors.New("This backup is from an old version of the app and can no longer be imported.")
	ErrUnrecognized = errors.New("Unrecognized backup format.")
)

// Keyring is a hex-encoded secp256k1 keypair, with the x-only public key
// NIP-01 uses.
type Keyring struct {
	PublicKey string `json:"publicKey"`
	SecretKey string `json:"secretKey"`
}

type ProfileFields struct {
	Username    string `json:"username"`
	Description string `json:"description"`
	ImageURL    string `json:"image_url,omitzero"`
}

type Backup struct {
	Keyring       Keyring        `json:"keyring"`
	ProfileFields *ProfileFields `json:"profileFields,omitzero"`
}

type backupFile struct {
	Version     int     `json:"version"`
	Nsec        string  `json:"nsec"`
	Username    *string `json:"username,omitzero"`
	Description *string `json:"description,omitzero"`
	ImageURL    string  `json:"image_url,omitzero"`
}

// KeyringFromSecret derives the keypair, rejecting secrets outside the
// curve's valid range [1, n-1].
func KeyringFromSecret(secret [32]byte) (Keyring, error) {
	var scalar btcec.ModNScalar
	if overflow := scalar.SetBytes(&secret); overflow != 0 || scalar.IsZero() {
		return Keyring{}, errors.New("secret key is out of range")
	}
	_, pub := btcec.PrivKeyFromBytes(secret[:])
	return Keyring{
		PublicKey: hex.EncodeToString(schnorr.SerializePubKey(pub)),
		SecretKey: hex.EncodeToString(secret[:]),
	}, nil
}

// NewKeyring creates a random keypair.
func NewKeyring() Keyring {
	for {
		var secret [32]byte
		rand.Read(secret[:]) // never fails
		if keyring, err := KeyringFromSecret(secret); err == nil {
			return keyring
		}
	}
}

// ExportBackup writes a backup that any Nostr client can take the nsec from.
func ExportBackup(keyring Keyring, profile *ProfileFields) (string, error) {
	secret, err := hex.DecodeString(keyring.SecretKey)
	if err != nil || len(secret) != 32 {
		return "", errors.New("secret key is not 32 bytes of hex")
	}
	file := backupFile{Version: backupVersion, Nsec: nip19.EncodeSecretKey([32]byte(secret))}
	if profile != nil {
		file.Username, file.Description, file.ImageURL = &profile.Username, &profile.Description, profile.ImageURL
	}
	out, err := jsonx.MarshalIndent(file)
	return string(out), err
}

// ParseBackup accepts an exported backup or a bare nsec.
func ParseBackup(input string) (Backup, error) {
	if trimmed := jsonx.TrimSpace(input); strings.HasPrefix(strings.ToLower(trimmed), "nsec1") {
		return backupFromNsec(trimmed)
	}
	var data any
	if jsonx.Unmarshal([]byte(input), &data) != nil {
		return Backup{}, ErrNotBackup
	}
	fields, _ := data.(map[string]any)
	nsec, ok := fields["nsec"].(string)
	if !ok {
		if _, old := fields["pair"]; old {
			return Backup{}, ErrOldBackup
		}
		return Backup{}, ErrUnrecognized
	}
	backup, err := backupFromNsec(nsec)
	if err != nil {
		return Backup{}, err
	}
	username, hasName := fields["username"].(string)
	description, hasDescription := fields["description"].(string)
	if hasName && hasDescription {
		image, _ := fields["image_url"].(string)
		backup.ProfileFields = &ProfileFields{Username: username, Description: description, ImageURL: image}
	}
	return backup, nil
}

func backupFromNsec(nsec string) (Backup, error) {
	secret, err := nip19.DecodeSecretKey(nsec)
	if err != nil {
		return Backup{}, ErrUnrecognized
	}
	keyring, err := KeyringFromSecret(secret)
	if err != nil {
		return Backup{}, ErrUnrecognized
	}
	return Backup{Keyring: keyring}, nil
}
