package vault

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"slices"
	"testing"

	"charshare/core/jsonx"
	"charshare/core/store"
)

type memory struct {
	data map[string][]byte
	fail error
}

func (m *memory) Get(key string) ([]byte, error) { return m.data[key], nil }
func (m *memory) Keys() ([]string, error)        { return slices.Collect(maps.Keys(m.data)), nil }
func (m *memory) Write(b store.Batch) error {
	if m.fail != nil {
		return m.fail
	}
	maps.Copy(m.data, b.Put)
	for _, key := range b.Delete {
		delete(m.data, key)
	}
	return nil
}

func open_(t *testing.T, s store.Store) *Vault {
	t.Helper()
	v, err := Open(s, NativeKDF)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func check(t *testing.T, v *Vault, key, want string) {
	t.Helper()
	var got string
	if ok, err := v.Get(key, &got); !ok || err != nil || got != want {
		t.Errorf("%s: got %q, %v, %v", key, got, ok, err)
	}
}

func TestLifecycle(t *testing.T) {
	m := &memory{data: map[string][]byte{}}
	v := open_(t, m)
	v.Set("charshare:a", "secret ü")
	if err := v.Enable("one"); err != nil {
		t.Fatal(err)
	}
	v.Set("charshare:b", "second")
	for key, data := range m.data {
		if bytes.Contains(data, []byte("sec")) {
			t.Errorf("%s stored as plain text", key)
		}
	}

	v = open_(t, m)
	var s string
	if _, err := v.Get("charshare:a", &s); !v.Locked() || !errors.Is(err, ErrLocked) {
		t.Errorf("read while locked: %v", err)
	}
	if err := v.Set("charshare:a", "x"); !errors.Is(err, ErrLocked) {
		t.Errorf("wrote while locked: %v", err)
	}
	if err := v.Unlock("wrong"); !errors.Is(err, ErrPassphrase) || !v.Locked() {
		t.Errorf("wrong passphrase: %v", err)
	}
	if err := v.ChangePassphrase("one", "two"); err != nil {
		t.Fatal(err)
	}

	v = open_(t, m)
	if err := v.Unlock("one"); !errors.Is(err, ErrPassphrase) {
		t.Errorf("old passphrase still works: %v", err)
	}
	if err := v.Unlock("two"); err != nil {
		t.Fatal(err)
	}
	check(t, v, "charshare:a", "secret ü")
	if err := v.Disable("two"); err != nil || v.Encrypted() {
		t.Fatal(err)
	}
	check(t, open_(t, m), "charshare:a", "secret ü")
	check(t, open_(t, m), "charshare:b", "second")
}

func TestFailedMigrationChangesNothing(t *testing.T) {
	m := &memory{data: map[string][]byte{}}
	v := open_(t, m)
	v.Set("charshare:a", "x")
	m.fail = errors.New("disk full")
	if err := v.Enable("p"); err == nil || v.Encrypted() {
		t.Errorf("enable: %v", err)
	}
	check(t, v, "charshare:a", "x")
	m.fail = nil
	v.Enable("p")
	m.fail = errors.New("disk full")
	if err := v.Disable("p"); err == nil || !v.Encrypted() {
		t.Errorf("disable: %v", err)
	}
	check(t, v, "charshare:a", "x")
}

func TestDetectsTampering(t *testing.T) {
	m := &memory{data: map[string][]byte{}}
	v := open_(t, m)
	v.Set("charshare:a", "x")
	v.Enable("p")
	var e envelope
	jsonx.Unmarshal(m.data["charshare:a"], &e)
	e.Data[0] ^= 1
	m.data["charshare:a"], _ = jsonx.Marshal(e)
	var s string
	if _, err := v.Get("charshare:a", &s); err == nil {
		t.Error("tampered data accepted")
	}
}

// Written by the web app's dataEncryption.ts, with passphrase "pässword 👋".
func TestReadsWebAppData(t *testing.T) {
	data, err := os.ReadFile("testdata/web.json")
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := jsonx.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	m := &memory{data: map[string][]byte{}}
	for key, value := range stored {
		m.data[key], _ = jsonx.Marshal(value)
	}
	v := open_(t, m)
	if err := v.Unlock("pässword 👋"); err != nil {
		t.Fatal(err)
	}
	var chats map[string]struct {
		Name string `json:"name"`
	}
	if _, err := v.Get("charshare:chats", &chats); err != nil || chats["c1"].Name != "Привет <&> \u2028" {
		t.Errorf("got %v, %v", chats, err)
	}
}
