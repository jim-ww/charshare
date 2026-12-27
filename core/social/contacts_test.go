package social

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/nostr"
	"charshare/core/nostr/nostrtest"
	"charshare/core/store"
	"charshare/core/vault"
)

const (
	relayA = "wss://a.example"
	relayB = "wss://b.example"
	relayC = "wss://c.example"
)

type fixture struct {
	*Client
	relays  nostrtest.Network
	vault   *vault.Vault
	account identity.Keyring
	now     time.Time
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func key(n byte) [32]byte { return [32]byte{31: n} }

func pubkey(n byte) string { return must(identity.KeyringFromSecret(key(n))).PublicKey }

// newFixture has three relays, of which the user has configured A and B.
func newFixture(t *testing.T) *fixture {
	files := must(store.OpenFile(t.TempDir()))
	t.Cleanup(func() { files.Close() })
	f := &fixture{
		relays:  nostrtest.Network{relayA: {}, relayB: {}, relayC: {}},
		vault:   must(vault.Open(files, vault.NativeKDF)),
		account: must(identity.KeyringFromSecret(key(1))),
		now:     time.Unix(1000, 0),
	}
	allow := func() error { return nil }
	pool := nostr.NewPool(f.relays.Dial, allow, allow)
	t.Cleanup(pool.Disconnect)
	f.Client = New(data.New(f.vault), pool)
	f.Now = func() time.Time { return f.now }
	f.save(t, "keyring", f.account)
	f.save(t, "account-registered", true)
	f.setRelays(relayA, relayB)
	return f
}

func (f *fixture) save(t *testing.T, name string, value any) {
	t.Helper()
	if err := f.vault.Set(store.Prefix+name, value); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) setRelays(urls ...string) {
	var patch jsonx.Map[jsontext.Value]
	patch.Set("nostrRelays", must(jsonx.Marshal(append([]string{}, urls...))))
	must(f.Data.UpdatePreferences(patch))
}

func signed(author byte, t nostr.Template) nostr.Event { return must(nostr.Sign(t, key(author))) }

func (f *fixture) lists(relay string) string {
	var out []string
	for _, e := range f.relays[relay].Events() {
		if e.Kind == contactsKind {
			out = append(out, fmt.Sprint(e.CreatedAt, " ", e.Tags, " ", e.Content))
		}
	}
	return strings.Join(out, "; ")
}

func expect(t *testing.T, got []string, err error, want ...string) {
	t.Helper()
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
}

func TestFollowKeepsEverythingElse(t *testing.T) {
	f := newFixture(t)
	bob, carol := pubkey(2), pubkey(3)
	// Written by another app, with a later clock than ours.
	f.relays[relayB].Store(signed(1, nostr.Template{
		Kind: 3, CreatedAt: 5000, Content: `{"wss://x":{}}`, Tags: []nostr.Tag{{"p", bob, "wss://bob.example", "bobby"}, {"t", "nostr"}},
	}))
	got, err := f.Follow(t.Context(), carol)
	expect(t, got, err, bob, carol)
	want := fmt.Sprintf(`5001 [[p %s wss://bob.example bobby] [t nostr] [p %s]] {"wss://x":{}}`, bob, carol)
	for _, relay := range []string{relayA, relayB} {
		waitFor(t, func() bool { return f.lists(relay) == want })
	}
	got, err = f.Follow(t.Context(), bob)
	expect(t, got, err, bob, carol)
	if n := len(f.relays[relayA].Received()); n != 1 {
		t.Errorf("published %d times", n)
	}
	got, err = f.Unfollow(t.Context(), carol)
	expect(t, got, err, bob)
	got, err = f.Following(t.Context())
	expect(t, got, err, bob)
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for range 200 {
		if done() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("timed out")
}

func TestFollowNeverReplacesAnUnknownList(t *testing.T) {
	bob, carol := pubkey(2), pubkey(3)
	nothingPublished := func(t *testing.T, f *fixture) {
		t.Helper()
		for url, relay := range f.relays {
			if len(relay.Received()) != 0 {
				t.Errorf("published to %s", url)
			}
		}
	}
	t.Run("one relay down", func(t *testing.T) {
		f := newFixture(t)
		f.relays[relayB].Store(signed(1, nostr.Template{Kind: 3, CreatedAt: 10, Tags: []nostr.Tag{{"p", bob}}}))
		f.relays[relayB].SetDown(true)
		if got, err := f.Follow(t.Context(), carol); err == nil || !strings.Contains(err.Error(), relayB) {
			t.Errorf("got %v, %v", got, err)
		}
		nothingPublished(t, f)
	})
	t.Run("all relays down", func(t *testing.T) {
		f := newFixture(t)
		f.relays[relayA].SetDown(true)
		f.relays[relayB].SetDown(true)
		if got, err := f.Follow(t.Context(), carol); err == nil {
			t.Errorf("got %v", got)
		}
	})
	t.Run("known from before", func(t *testing.T) {
		f := newFixture(t)
		f.relays[relayB].Store(signed(1, nostr.Template{Kind: 3, CreatedAt: 10, Tags: []nostr.Tag{{"p", bob}}}))
		got, err := f.Following(t.Context())
		expect(t, got, err, bob)
		f.relays[relayB].SetDown(true)
		got, err = f.Follow(t.Context(), carol)
		expect(t, got, err, bob, carol)
	})
	t.Run("guest", func(t *testing.T) {
		f := newFixture(t)
		f.save(t, "account-registered", false)
		if _, err := f.Follow(t.Context(), carol); err != data.ErrNoAccount {
			t.Errorf("got %v", err)
		}
		got, err := f.Following(t.Context())
		expect(t, got, err)
		nothingPublished(t, f)
	})
	t.Run("offline", func(t *testing.T) {
		f := newFixture(t)
		f.setRelays()
		if _, err := f.Follow(t.Context(), carol); err != nostr.ErrNoRelays {
			t.Errorf("got %v", err)
		}
	})
	t.Run("refused", func(t *testing.T) {
		f := newFixture(t)
		f.relays[relayA].Refuse("blocked: no")
		f.relays[relayB].Refuse("blocked: no")
		if _, err := f.Follow(t.Context(), carol); err == nil {
			t.Error("no error")
		}
		got, err := f.Following(t.Context())
		expect(t, got, err)
	})
}

func TestFindsListOnTheAuthorsRelays(t *testing.T) {
	f := newFixture(t)
	bob := pubkey(2)
	f.relays[relayA].Store(signed(1, nostr.Template{Kind: relayListKind, CreatedAt: 1, Tags: []nostr.Tag{{"r", relayC, "write"}, {"r", "wss://read.example", "read"}}}))
	f.relays[relayC].Store(signed(1, nostr.Template{Kind: 3, CreatedAt: 10, Tags: []nostr.Tag{{"p", bob}}}))
	got, err := f.Following(t.Context())
	expect(t, got, err, bob)
	if _, err := f.Unfollow(t.Context(), bob); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return f.lists(relayC) == "1000 [] " })
}

func TestFollowingIgnoresFakeLists(t *testing.T) {
	f := newFixture(t)
	fake := signed(2, nostr.Template{Kind: 3, CreatedAt: 99, Tags: []nostr.Tag{{"p", pubkey(5)}}})
	fake.PubKey = f.account.PublicKey
	f.relays[relayA].Store(fake)
	got, err := f.Following(t.Context())
	expect(t, got, err)
}

func TestConcurrentFollows(t *testing.T) {
	f := newFixture(t)
	want := map[string]bool{}
	results := make(chan error)
	for n := byte(2); n < 10; n++ {
		want[pubkey(n)] = true
		go func() {
			_, err := f.Follow(context.Background(), pubkey(n))
			results <- err
		}()
	}
	for range want {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	got := map[string]bool{}
	for _, p := range must(f.Following(t.Context())) {
		got[p] = true
	}
	if !maps.Equal(got, want) {
		t.Errorf("following %d, want %d", len(got), len(want))
	}
}

func TestAuthorRelays(t *testing.T) {
	f := newFixture(t)
	tags := []nostr.Tag{
		{"r", "wss://A.example/"}, {"r", "ws://plain.example"}, {"r", "wss://192.168.1.1"}, {"r", "wss://localhost"}, {"r", "wss://[::1]:7777"},
		{"r", "wss://nas.local"}, {"r", "https://x.example"}, {"r"}, {"r", "wss://read.example", "read"},
	}
	for i := range 20 {
		tags = append(tags, nostr.Tag{"r", fmt.Sprintf("wss://r%d.example", i), "write"})
	}
	f.relays[relayA].Store(signed(2, nostr.Template{Kind: relayListKind, CreatedAt: 1, Tags: tags}))
	got, err := f.authorRelays(t.Context(), pubkey(2))
	expect(t, got, err, relayA, relayB, "wss://r0.example", "wss://r1.example", "wss://r2.example", "wss://r3.example", "wss://r4.example")
}

func TestRelayListIsAskedAgainAfterFailure(t *testing.T) {
	f := newFixture(t)
	f.relays[relayB].Store(signed(2, nostr.Template{Kind: relayListKind, CreatedAt: 1, Tags: []nostr.Tag{{"r", relayC}}}))
	f.relays[relayB].SetDown(true)
	got, err := f.authorRelays(t.Context(), pubkey(2))
	expect(t, got, err, relayA, relayB)
	f.relays[relayB].SetDown(false)
	f.Pool.Disconnect() // forget that it was down
	got, err = f.authorRelays(t.Context(), pubkey(2))
	expect(t, got, err, relayA, relayB, relayC)
}
