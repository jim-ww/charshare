package data

import (
	"errors"
	"strconv"

	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/nostr"
	"charshare/core/store"
)

const (
	keyringKey    = store.Prefix + "keyring"
	registeredKey = store.Prefix + "account-registered"
	profileKey    = store.Prefix + "own-profile"
	ownEventsKey  = store.Prefix + "own-events"
)

// ErrNoAccount means that the user only has a local identity, which nobody
// has been told about.
var ErrNoAccount = errors.New("Create an account to do this.")

// Account is the user's identity. Guests have one too, for signing local
// data, but it's never used on the network.
type Account struct {
	Keyring    identity.Keyring `json:"keyring"`
	Registered bool             `json:"registered"`
	Profile    *Profile         `json:"profile"` // as last seen
}

// Identity returns the user's account, creating a guest one on first use.
func (d *Data) Identity() (Account, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.identity()
}

func (d *Data) identity() (Account, error) {
	var account Account
	found, err := d.vault.Get(keyringKey, &account.Keyring)
	if err != nil {
		return account, err
	}
	if !found {
		account.Keyring = identity.NewKeyring()
		return account, d.vault.Set(keyringKey, account.Keyring)
	}
	if _, err := d.vault.Get(registeredKey, &account.Registered); err != nil {
		return account, err
	}
	account.Profile, err = d.profile(account.Keyring.PublicKey)
	return account, err
}

// Account returns the keys to publish with.
func (d *Data) Account() (identity.Keyring, error) {
	account, err := d.Identity()
	if err == nil && !account.Registered {
		err = ErrNoAccount
	}
	return account.Keyring, err
}

// Register turns the guest into an account.
func (d *Data) Register() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.vault.Set(registeredKey, true)
}

// ImportAccount replaces the user's identity, of which this may be the only
// copy, with one from a backup file or a bare nsec. The backup's profile is
// shown until relays answer.
func (d *Data) ImportAccount(backup string) (Account, error) {
	imported, err := identity.ParseBackup(backup)
	if err != nil {
		return Account{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.replaceIdentity(imported.Keyring); err != nil {
		return Account{}, err
	}
	if profile := imported.ProfileFields; profile != nil {
		now := d.timestamp()
		if err := d.vault.Set(profileKey, Profile{
			ID: imported.Keyring.PublicKey, Username: profile.Username, Description: profile.Description, ImageURL: profile.ImageURL,
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return Account{}, err
		}
	}
	if err := d.vault.Set(registeredKey, true); err != nil {
		return Account{}, err
	}
	return d.identity()
}

// ExportAccount returns a backup of the account, for ImportAccount.
func (d *Data) ExportAccount() (string, error) {
	account, err := d.Identity()
	if err != nil {
		return "", err
	}
	if account.Profile == nil {
		return identity.ExportBackup(account.Keyring, nil)
	}
	return identity.ExportBackup(account.Keyring, &identity.ProfileFields{
		Username: account.Profile.Username, Description: account.Profile.Description, ImageURL: account.Profile.ImageURL,
	})
}

// LogOut replaces the user's identity with a new guest one.
func (d *Data) LogOut() (Account, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.replaceIdentity(identity.NewKeyring()); err != nil {
		return Account{}, err
	}
	return d.identity()
}

// replaceIdentity unregisters first, so that being interrupted can't publish
// anything with the wrong keys.
func (d *Data) replaceIdentity(keyring identity.Keyring) error {
	if err := d.vault.Set(registeredKey, false); err != nil {
		return err
	}
	for _, key := range []string{profileKey, ownEventsKey} {
		if err := d.vault.Delete(key); err != nil {
			return err
		}
	}
	return d.vault.Set(keyringKey, keyring)
}

// Profile is what someone tells about themselves.
type Profile struct {
	ID          string `json:"id"` // public key
	Username    string `json:"username"`
	Description string `json:"description"`
	ImageURL    string `json:"image_url,omitzero"`
	CreatedAt   Time   `json:"created_at"`
	UpdatedAt   Time   `json:"updated_at"`
	Deleted     bool   `json:"deleted"`
	DeletedAt   *Time  `json:"deleted_at"`
}

// ParseProfile reads a kind 0 event (NIP-01), or returns nil if it's not
// valid. Any field may be missing.
func ParseProfile(e nostr.Event) *Profile {
	var fields object
	if jsonx.Unmarshal([]byte(e.Content), &fields) != nil {
		return nil
	}
	text := func(name string) (s string) {
		if raw, ok := fields.Get(name); ok && raw.Kind() == '"' {
			jsonx.Unmarshal(raw, &s)
		}
		return s
	}
	updated := Time(e.CreatedAt) * 1000
	p := &Profile{
		ID: e.PubKey, Username: text("name"), Description: text("about"), ImageURL: text("picture"),
		CreatedAt: updated, UpdatedAt: updated,
	}
	// Relays only keep the newest version, so this app adds when the first
	// one was made.
	published, _ := e.Value("published_at")
	if seconds, err := strconv.ParseInt(published, 10, 64); err == nil && 0 < seconds && seconds <= e.CreatedAt {
		p.CreatedAt = Time(seconds) * 1000
	}
	if raw, _ := fields.Get("charshare_deleted"); string(raw) == "true" {
		p.Deleted, p.DeletedAt = true, &updated
	}
	return p
}

// profile returns the user's profile from its event if known, else as saved
// by older versions or taken from a backup.
func (d *Data) profile(pubkey string) (*Profile, error) {
	event, err := d.ownEvent(pubkey, 0)
	if err != nil {
		return nil, err
	}
	if event != nil {
		if p := ParseProfile(*event); p != nil {
			return p, nil
		}
	}
	var saved *Profile
	if _, err := d.vault.Get(profileKey, &saved); err != nil || saved == nil || saved.ID != pubkey {
		return nil, err
	}
	return saved, nil
}

// OwnEvent returns the last known version of a replaceable event of the
// user, or nil.
func (d *Data) OwnEvent(pubkey string, kind uint16) (*nostr.Event, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ownEvent(pubkey, kind)
}

func (d *Data) ownEvent(pubkey string, kind uint16) (*nostr.Event, error) {
	events, err := d.load(ownEventsKey)
	if err != nil {
		return nil, err
	}
	raw, ok := events.Get(strconv.Itoa(int(kind)))
	var e nostr.Event
	if !ok || jsonx.Unmarshal(raw, &e) != nil || e.PubKey != pubkey || e.Kind != kind || !e.Verify() {
		return nil, nil
	}
	return &e, nil
}

// SaveOwnEvent keeps a replaceable event of the user if it's newer than the
// saved one, and reports whether it was.
func (d *Data) SaveOwnEvent(e nostr.Event) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	account, err := d.identity()
	if err != nil || account.Keyring.PublicKey != e.PubKey {
		return false, err
	}
	saved, err := d.ownEvent(e.PubKey, e.Kind)
	if err != nil || saved != nil && !e.Newer(*saved) {
		return false, err
	}
	return true, put(d, ownEventsKey, strconv.Itoa(int(e.Kind)), e)
}

func (d *Data) username() (string, error) {
	var keyring identity.Keyring
	if found, err := d.vault.Get(keyringKey, &keyring); err != nil || !found {
		return "", err
	}
	profile, err := d.profile(keyring.PublicKey)
	if err != nil || profile == nil {
		return "", err
	}
	return profile.Username, nil
}
