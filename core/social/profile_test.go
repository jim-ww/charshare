package social

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/nostr"
)

func (f *fixture) newest(relay string, kind uint16, d string) *nostr.Event {
	for _, e := range f.relays[relay].Events() {
		if value, _ := e.Value("d"); e.Kind == kind && value == d {
			return &e
		}
	}
	return nil
}

func (f *fixture) switchTo(t *testing.T, n byte, registered bool) {
	f.save(t, "keyring", must(identity.KeyringFromSecret(key(n))))
	f.save(t, "account-registered", registered)
	f.save(t, "own-events", map[string]any{})
}

func fields(name string) identity.ProfileFields { return identity.ProfileFields{Username: name} }

func (f *fixture) profileOn(relay string) string {
	if e := f.newest(relay, profileKind, ""); e != nil {
		return fmt.Sprint(e.CreatedAt, " ", e.Tags, " ", e.Content)
	}
	return ""
}

func TestRegister(t *testing.T) {
	f := newFixture(t)
	f.switchTo(t, 1, false)
	f.relays[relayB].SetDown(true) // doesn't matter for new keys
	account, err := f.Register(t.Context(), identity.ProfileFields{Username: "Jo", Description: "hi", ImageURL: "http://x"})
	if err != nil || !account.Registered || account.Profile.Username != "Jo" {
		t.Fatalf("got %+v, %v", account, err)
	}
	if got, want := f.profileOn(relayA), `1000 [[published_at 1000]] {"name":"Jo","about":"hi","picture":"http://x"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if owner := must(f.FindUsername(t.Context(), " JO ")); owner != f.account.PublicKey {
		t.Errorf("name held by %q", owner)
	}
	f.switchTo(t, 2, false)
	if _, err := f.Register(t.Context(), fields("jo")); err != errUsernameTaken || must(f.Data.Identity()).Registered {
		t.Errorf("got %v", err)
	}
	f.relays[relayA].Refuse("blocked: no")
	if _, err := f.Register(t.Context(), fields("")); err == nil || must(f.Data.Identity()).Registered {
		t.Error("registered though no relay has the profile")
	}
}

func TestUpdateProfileKeepsOtherFields(t *testing.T) {
	f := newFixture(t)
	f.relays[relayB].Store(signed(1, nostr.Template{
		Kind: 0, CreatedAt: 5000, Tags: []nostr.Tag{{"i", "github:x", "y"}},
		Content: `{"lud16":"a@b","name":"Bob","picture":"p","website":"w","charshare_deleted":true}`,
	}))
	account, err := f.UpdateProfile(t.Context(), identity.ProfileFields{Username: "Bob", Description: "new"})
	if err != nil || account.Profile.Description != "new" || account.Profile.Deleted {
		t.Fatalf("got %+v, %v", account.Profile, err)
	}
	want := `5001 [[i github:x y] [published_at 5000]] {"lud16":"a@b","name":"Bob","website":"w","about":"new"}`
	waitFor(t, func() bool { return f.profileOn(relayA) == want && f.profileOn(relayB) == want })
	if f.newest(relayA, usernameKind, "bob") != nil {
		t.Error("claimed a name that didn't change")
	}
}

func TestUpdateProfileNeverReplacesAnUnknownOne(t *testing.T) {
	f := newFixture(t)
	f.relays[relayB].SetDown(true)
	if _, err := f.UpdateProfile(t.Context(), fields("x")); err == nil || !strings.Contains(err.Error(), relayB) {
		t.Errorf("got %v", err)
	}
	if got := f.relays[relayA].Received(); len(got) != 0 {
		t.Errorf("published %v", got)
	}
}

func TestRenameFreesOldName(t *testing.T) {
	f := newFixture(t)
	must(f.UpdateProfile(t.Context(), fields("old")))
	f.now = f.now.Add(time.Minute)
	must(f.UpdateProfile(t.Context(), fields("new")))
	if owner := must(f.FindUsername(t.Context(), "old")); owner != "" {
		t.Errorf("old name still held by %s", owner)
	}
	f.switchTo(t, 2, true)
	if _, err := f.UpdateProfile(t.Context(), fields("new")); err != errUsernameTaken {
		t.Errorf("got %v", err)
	}
	must(f.UpdateProfile(t.Context(), fields("old")))
	// The name is kept if the profile can't be changed.
	f.relays[relayA].Refuse("no")
	f.relays[relayB].Refuse("no")
	if _, err := f.UpdateProfile(t.Context(), fields("")); err == nil {
		t.Error("no error")
	}
	if owner := must(f.FindUsername(t.Context(), "old")); owner != pubkey(2) {
		t.Errorf("held by %q", owner)
	}
}

func TestUsernameHolder(t *testing.T) {
	f := newFixture(t)
	store := func(relay string, author byte, at int64, name, content string) {
		f.relays[relay].Store(signed(author, nostr.Template{Kind: usernameKind, CreatedAt: at, Tags: []nostr.Tag{{"d", name}}, Content: content}))
	}
	store(relayA, 2, 10, "x", `{"claimed_at":10,"deleted":false}`)
	store(relayB, 2, 20, "x", `{"claimed_at":10,"deleted":true}`) // relay A missed it
	store(relayA, 3, 30, "x", `{"claimed_at":30,"deleted":false}`)
	store(relayA, 4, 5, "x", `{"claimed_at":"1"}`)
	if owner := must(f.FindUsername(t.Context(), "x")); owner != pubkey(3) {
		t.Errorf("held by %q", owner)
	}
	store(relayA, 5, 30, "y", `{"claimed_at":30,"deleted":false}`)
	store(relayB, 6, 30, "y", `{"claimed_at":30,"deleted":false}`)
	if owner := must(f.FindUsername(t.Context(), "y")); owner != min(pubkey(5), pubkey(6)) {
		t.Errorf("held by %q", owner)
	}
}

// follow runs FollowProfile, collecting updates.
func (f *fixture) follow(t *testing.T) (next func() ProfileUpdate, none func()) {
	updates := make(chan ProfileUpdate, 10)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- f.FollowProfile(ctx, func(u ProfileUpdate) { updates <- u }) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	next = func() ProfileUpdate {
		t.Helper()
		select {
		case u := <-updates:
			return u
		case <-time.After(5 * time.Second):
			t.Fatal("no update")
			return ProfileUpdate{}
		}
	}
	none = func() {
		t.Helper()
		select {
		case u := <-updates:
			t.Errorf("unexpected update: %+v", u.Profile)
		case <-time.After(100 * time.Millisecond):
		}
	}
	return next, none
}

func TestFollowProfile(t *testing.T) {
	f := newFixture(t)
	store := func(at int64, name string) {
		f.relays[relayA].Store(signed(1, nostr.Template{Kind: 0, CreatedAt: at, Content: `{"name":"` + name + `"}`}))
	}
	store(10, "one")
	next, none := f.follow(t)
	if u := next(); u.Profile.Username != "one" {
		t.Errorf("got %+v", u.Profile)
	}
	none()
	store(20, "two") // from another device
	if u := next(); u.Profile.Username != "two" || must(f.Data.Identity()).Profile.Username != "two" {
		t.Errorf("got %+v", u.Profile)
	}
}

func TestFollowProfileWaitsForRelays(t *testing.T) {
	f := newFixture(t)
	f.relays[relayA].Store(signed(1, nostr.Template{Kind: 0, CreatedAt: 10, Content: `{"name":"one"}`}))
	f.relays[relayA].SetDown(true)
	f.relays[relayB].SetDown(true)
	next, none := f.follow(t)
	none()
	f.relays[relayA].SetDown(false)
	if u := next(); u.Profile.Username != "one" {
		t.Errorf("got %+v", u.Profile)
	}
}

func TestRestoreProfile(t *testing.T) {
	t.Run("event", func(t *testing.T) {
		f := newFixture(t)
		must(f.UpdateProfile(t.Context(), fields("jo")))
		waitFor(t, func() bool { return f.newest(relayA, profileKind, "") != nil })
		original := f.newest(relayA, profileKind, "")
		f.now = f.now.Add(time.Hour)
		f.setRelays(relayC)
		next, _ := f.follow(t)
		if u := next(); u.Profile.Username != "jo" {
			t.Errorf("got %+v", u.Profile)
		}
		if got := f.newest(relayC, profileKind, ""); got == nil || got.ID != original.ID {
			t.Errorf("got %v, want the original event", got)
		}
		if owner := must(f.FindUsername(t.Context(), "jo")); owner != f.account.PublicKey {
			t.Errorf("name held by %q", owner)
		}
	})
	saved := func(t *testing.T) *fixture {
		f := newFixture(t)
		f.save(t, "own-profile", data.Profile{ID: f.account.PublicKey, Username: "jo", CreatedAt: 5000, UpdatedAt: 7000})
		return f
	}
	t.Run("saved by an older version", func(t *testing.T) {
		f := saved(t)
		next, _ := f.follow(t)
		next()
		want := `7 [[published_at 5]] {"name":"jo","about":""}`
		waitFor(t, func() bool { return f.profileOn(relayA) == want })
	})
	t.Run("not if a relay might know better", func(t *testing.T) {
		f := saved(t)
		f.relays[relayB].SetDown(true)
		_, none := f.follow(t)
		none()
		if got := f.relays[relayA].Received(); len(got) != 0 {
			t.Errorf("published %v", got)
		}
	})
}

func TestUsernameConflict(t *testing.T) {
	claimBy := func(f *fixture, author byte, at int64) {
		f.relays[relayA].Store(signed(author, nostr.Template{
			Kind: usernameKind, CreatedAt: 1, Tags: []nostr.Tag{{"d", "jo"}}, Content: fmt.Sprintf(`{"claimed_at":%d,"deleted":false}`, at),
		}))
	}
	t.Run("lost", func(t *testing.T) {
		f := newFixture(t)
		must(f.UpdateProfile(t.Context(), identity.ProfileFields{Username: "Jo", Description: "hi"}))
		claimBy(f, 2, 1)
		next, _ := f.follow(t)
		next()
		u := next()
		if u.RenamedFrom != "Jo" || !strings.HasPrefix(u.Profile.Username, "Jo") || len(u.Profile.Username) != 6 || u.Profile.Description != "hi" {
			t.Errorf("got %+v", u)
		}
	})
	t.Run("won", func(t *testing.T) {
		f := newFixture(t)
		must(f.UpdateProfile(t.Context(), fields("jo")))
		claimBy(f, 2, 9_000_000)
		next, none := f.follow(t)
		next()
		none()
	})
	t.Run("name from another app", func(t *testing.T) {
		f := newFixture(t)
		f.relays[relayA].Store(signed(1, nostr.Template{Kind: 0, CreatedAt: 10, Content: `{"name":"jo"}`}))
		claimBy(f, 2, 1)
		next, none := f.follow(t)
		next()
		none()
	})
}

func TestProfile(t *testing.T) {
	f := newFixture(t)
	f.relays[relayC].Store(signed(2, nostr.Template{Kind: 0, CreatedAt: 10, Content: `{"name":"bob"}`}))
	if p, err := f.Profile(t.Context(), pubkey(2)); p != nil || err != nil {
		t.Errorf("got %+v, %v", p, err)
	}
	f = newFixture(t)
	f.relays[relayC].Store(signed(2, nostr.Template{Kind: 0, CreatedAt: 10, Content: `{"name":"bob"}`}))
	f.relays[relayB].Store(signed(2, nostr.Template{Kind: relayListKind, CreatedAt: 1, Tags: []nostr.Tag{{"r", relayC, "write"}}}))
	if p, err := f.Profile(t.Context(), pubkey(2)); err != nil || p.Username != "bob" {
		t.Errorf("got %+v, %v", p, err)
	}
	f.relays[relayA].SetDown(true)
	f.relays[relayB].SetDown(true)
	f.relays[relayC].SetDown(true)
	if _, err := f.Profile(t.Context(), pubkey(2)); err == nil {
		t.Error("no error")
	}
}

func TestPublishRelays(t *testing.T) {
	f := newFixture(t)
	f.relays[relayA].Store(signed(1, nostr.Template{Kind: relayListKind, CreatedAt: 5000, Tags: []nostr.Tag{
		{"r", "wss://A.example/", "read"}, {"r", "wss://gone.example"}, {"alt", "relays"}, {"r", "junk"},
	}}))
	got, err := f.OwnRelays(t.Context())
	expect(t, got, err, relayA, "wss://gone.example")
	if err := f.PublishRelays(t.Context(), []string{"nonsense"}); err == nil {
		t.Error("accepted a bad address")
	}
	if err := f.PublishRelays(t.Context(), []string{relayA, " " + relayC + "/ ", relayC, ""}); err != nil {
		t.Fatal(err)
	}
	want := "5001 [[r wss://A.example/ read] [alt relays] [r wss://c.example]]"
	for _, relay := range []string{relayA, relayB, relayC} {
		waitFor(t, func() bool {
			e := f.newest(relay, relayListKind, "")
			return e != nil && fmt.Sprint(e.CreatedAt, " ", e.Tags) == want
		})
	}
	if relays := must(f.authorRelays(t.Context(), f.account.PublicKey)); !slices.Contains(relays, relayC) {
		t.Errorf("doesn't use the new list: %v", relays)
	}
	f.relays[relayA].SetDown(true)
	f.switchTo(t, 2, true)
	if got, err := f.OwnRelays(t.Context()); err == nil {
		t.Errorf("got %v though a relay didn't answer", got)
	}
}
