package vault

import (
	"bytes"
	"encoding/json/jsontext"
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

func TestErase(t *testing.T) {
	m := &memory{data: map[string][]byte{}}
	v := open_(t, m)
	v.Set("charshare:a", "secret")
	if err := v.Enable("one"); err != nil {
		t.Fatal(err)
	}
	v = open_(t, m) // locked
	m.fail = errors.New("full")
	if err := v.Erase(); !errors.Is(err, m.fail) || len(m.data) != 2 || !locked(t, v) {
		t.Errorf("got %v and %d documents", err, len(m.data))
	}
	m.fail = nil
	if err := v.Erase(); err != nil {
		t.Fatal(err)
	}
	if status, err := v.Status(); err != nil || status != (Status{Empty: true}) {
		t.Errorf("got %+v, %v", status, err)
	}
	v.Set("charshare:a", "new")
	check(t, v, "charshare:a", "new")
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
	if _, err := v.Get("charshare:a", &s); !locked(t, v) || !errors.Is(err, ErrLocked) {
		t.Errorf("read while locked: %v", err)
	}
	if err := v.Set("charshare:a", "x"); !errors.Is(err, ErrLocked) {
		t.Errorf("wrote while locked: %v", err)
	}
	if err := v.Unlock("wrong"); !errors.Is(err, ErrPassphrase) || !locked(t, v) {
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
	if err := v.Disable("two"); err != nil || encrypted(t, v) {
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
	if err := v.Enable("p"); err == nil || encrypted(t, v) {
		t.Errorf("enable: %v", err)
	}
	check(t, v, "charshare:a", "x")
	m.fail = nil
	v.Enable("p")
	m.fail = errors.New("disk full")
	if err := v.Disable("p"); err == nil || !encrypted(t, v) {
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

func status(t *testing.T, v *Vault) Status {
	t.Helper()
	s, err := v.Status()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func encrypted(t *testing.T, v *Vault) bool { return status(t, v).Encrypted }
func locked(t *testing.T, v *Vault) bool    { return status(t, v).Locked }

// Two browser tabs share one store.
func TestChangesMadeByAnotherTab(t *testing.T) {
	m := &memory{data: map[string][]byte{}}
	a, b := open_(t, m), open_(t, m)
	a.Set("charshare:a", "x")
	a.Enable("one")
	if err := b.Set("charshare:a", "plain"); !errors.Is(err, ErrLocked) {
		t.Errorf("wrote plain text into encrypted data: %v", err)
	}
	b.Unlock("one")
	b.ChangePassphrase("one", "two")
	check(t, a, "charshare:a", "x")
	if err := a.Set("charshare:a", "y"); err != nil {
		t.Errorf("a new passphrase locked the other tab: %v", err)
	}
	b.Disable("two")
	check(t, a, "charshare:a", "y")
	b.Enable("three")
	if err := a.Set("charshare:a", "wrong key"); !errors.Is(err, ErrLocked) {
		t.Errorf("wrote with an outdated key: %v", err)
	}
	check(t, b, "charshare:a", "y")
}

func TestImport(t *testing.T) {
	source := &memory{data: map[string][]byte{}}
	v := open_(t, source)
	v.Set("charshare:a", "x")
	v.Enable("p")
	documents := map[string]jsontext.Value{}
	for key, data := range source.data {
		documents[key] = data
	}

	target := &memory{data: map[string][]byte{}}
	v = open_(t, target)
	if !status(t, v).Empty {
		t.Error("new store isn't empty")
	}
	target.fail = errors.New("disk full")
	if err := v.Import(documents); err == nil || !status(t, v).Empty {
		t.Errorf("failed import: %v", err)
	}
	target.fail = nil
	if err := v.Import(documents); err != nil || !locked(t, v) {
		t.Fatalf("got %v", err)
	}
	v.Unlock("p")
	check(t, v, "charshare:a", "x")
	if err := v.Import(documents); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("imported over existing data: %v", err)
	}
	bad := map[string]jsontext.Value{metaKey: jsontext.Value(`{"version":9}`)}
	target = &memory{data: map[string][]byte{}}
	if err := open_(t, target).Import(bad); err == nil || len(target.data) != 0 {
		t.Errorf("imported unreadable data: %v", err)
	}
}

func TestSettingsKeyIsReserved(t *testing.T) {
	v := open_(t, &memory{data: map[string][]byte{}})
	var out any
	_, getErr := v.Get(metaKey, &out)
	for _, err := range []error{getErr, v.Set(metaKey, 1), v.Delete(metaKey)} {
		if err != errReserved {
			t.Errorf("got %v", err)
		}
	}
}

func TestReadNoticesChanges(t *testing.T) {
	const key = "charshare:a"
	m := &memory{data: map[string][]byte{}}
	v, other := open_(t, m), open_(t, m)
	read := func(want string) {
		t.Helper()
		if got, err := Read[string](v, key); err != nil || got != want {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
	read("")
	if err := Write(v, key, []byte(`"one"`), "one"); err != nil {
		t.Fatal(err)
	}
	read("one")
	other.Set(key, "two") // as another browser tab does
	read("two")
	if _, err := Read[int](v, key); err == nil {
		t.Error("read as another type")
	}
	if err := v.Enable("p"); err != nil {
		t.Fatal(err)
	}
	read("two")
	v.Lock()
	if got, err := Read[string](v, key); got != "" || !errors.Is(err, ErrLocked) {
		t.Errorf("read while locked: %q, %v", got, err)
	}
	if err := Write(v, key, []byte(`"x"`), "x"); !errors.Is(err, ErrLocked) {
		t.Errorf("wrote while locked: %v", err)
	}
	v.Unlock("p")
	read("two")
	m.fail = errors.New("full")
	if err := Write(v, key, []byte(`"three"`), "three"); !errors.Is(err, m.fail) {
		t.Errorf("got %v", err)
	}
	read("two")
	m.fail = nil
	v.Delete(key)
	read("")
}

type countedGCM struct {
	nativeGCM
	sealed, opened int
}

func (c *countedGCM) Seal(key, nonce, plain []byte) ([]byte, error) {
	c.sealed++
	return c.nativeGCM.Seal(key, nonce, plain)
}

func (c *countedGCM) Open(key, nonce, sealed []byte) ([]byte, error) {
	c.opened++
	return c.nativeGCM.Open(key, nonce, sealed)
}

func TestPlatformGCM(t *testing.T) {
	m := &memory{data: map[string][]byte{}}
	gcm := &countedGCM{}
	v, err := OpenWith(m, NativeKDF, gcm)
	if err != nil {
		t.Fatal(err)
	}
	v.Set("charshare:a", "before")
	if err := v.Enable("one"); err != nil {
		t.Fatal(err)
	}
	v.Set("charshare:b", "after")
	if gcm.sealed != 2 {
		t.Errorf("used %d times", gcm.sealed)
	}
	plain := open_(t, m) // the format is the same
	if err := plain.Unlock("one"); err != nil {
		t.Fatal(err)
	}
	check(t, plain, "charshare:a", "before")
	check(t, plain, "charshare:b", "after")
	plain.Set("charshare:c", "native")
	check(t, v, "charshare:c", "native")
	if gcm.opened == 0 {
		t.Error("not used for reading")
	}
	m.data["charshare:c"] = bytes.Replace(m.data["charshare:c"], []byte(`"iv":"`), []byte(`"iv":"AAAA`), 1)
	if _, err := v.Get("charshare:c", new(string)); err == nil {
		t.Error("damaged document accepted")
	}
}
