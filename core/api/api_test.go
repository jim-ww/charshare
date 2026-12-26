package api

import (
	"errors"
	"strings"
	"testing"

	"charshare/core/store"
	"charshare/core/vault"
)

func newCore(t *testing.T) *Core {
	dir := t.TempDir()
	return New(func() (store.Store, error) { return store.OpenFile(dir) }, vault.NativeKDF)
}

func TestCall(t *testing.T) {
	c := newCore(t)
	out, err := c.Call("card.parseJSON", []byte(`"{\"name\":\"Nova\"}"`))
	if err != nil || !strings.Contains(string(out), `"name":"Nova"`) || !strings.Contains(string(out), `"tags":[]`) {
		t.Errorf("got %s, %v", out, err)
	}
	for name, input := range map[string]string{"nope": `1`, "card.parseJSON": `{`, "share.decode": `"%"`} {
		if out, err := c.Call(name, []byte(input)); err == nil || out != nil {
			t.Errorf("%s: got %s, %v", name, out, err)
		}
	}
}

func TestCallRecoversFromPanics(t *testing.T) {
	c := newCore(t)
	c.operations["panic"] = func([]byte) ([]byte, error) { panic("boom") }
	if _, err := c.Call("panic", nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("got %v", err)
	}
}

func TestStorage(t *testing.T) {
	c := newCore(t)
	// Strings JavaScript allows but Go doesn't, and numbers Go would round.
	const document = `{"half emoji":"\ud83d","big":12345678901234567890,"z":1,"a":[null,1.50,"<&>\u2028"]}`
	for _, step := range []struct{ operation, input, want string }{
		{"storage.status", `null`, `{"encrypted":false,"locked":false,"empty":true}`},
		{"storage.get", `"charshare:chats"`, `null`},
		{"storage.set", `{"key":"charshare:chats","value":` + document + `}`, `{}`},
		{"storage.get", `"charshare:chats"`, document},
		{"storage.encrypt", `"p"`, `{}`},
		{"storage.get", `"charshare:chats"`, document},
		{"storage.changePassphrase", `{"current":"p","next":"q"}`, `{}`},
		{"storage.status", `null`, `{"encrypted":true,"locked":false,"empty":false}`},
		{"storage.decrypt", `"q"`, `{}`},
		{"storage.get", `"charshare:chats"`, document},
		{"storage.delete", `"charshare:chats"`, `{}`},
		{"storage.get", `"charshare:chats"`, `null`},
		{"storage.import", `{"charshare:chats":` + document + `}`, `{}`},
		{"storage.get", `"charshare:chats"`, document},
	} {
		got, err := c.Call(step.operation, []byte(step.input))
		if err != nil || string(got) != step.want {
			t.Errorf("%s: got %s, %v, want %s", step.operation, got, err, step.want)
		}
	}
	if _, err := c.Call("storage.set", []byte(`{"key":"../x","value":1}`)); err == nil {
		t.Error("invalid key accepted")
	}
	if _, err := c.Call("storage.set", []byte(`{"key":"charshare:chats"}`)); err == nil {
		t.Error("saved nothing over a document")
	}
}

func TestStorageOpensOnceItCan(t *testing.T) {
	failure := errors.New("in use")
	dir := t.TempDir()
	c := New(func() (store.Store, error) {
		if failure != nil {
			return nil, failure
		}
		return store.OpenFile(dir)
	}, vault.NativeKDF)
	if _, err := c.Call("storage.status", []byte(`null`)); err != failure {
		t.Errorf("got %v", err)
	}
	failure = nil
	if _, err := c.Call("storage.status", []byte(`null`)); err != nil {
		t.Error(err)
	}
}
