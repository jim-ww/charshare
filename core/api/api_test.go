package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/network"
	"charshare/core/store"
	"charshare/core/vault"
)

func newCore(t *testing.T) *Core {
	dir := t.TempDir()
	return New(Platform{OpenStore: func() (store.Store, error) { return store.OpenFile(dir) }, KDF: vault.NativeKDF, FetchAI: ai.HTTPFetch(http.DefaultClient), Network: network.NewPolicy(network.Settings{})})
}

func (c *Core) call(name string, input []byte) ([]byte, error) {
	return c.Call("1", name, input, func([]byte) {})
}

func TestCall(t *testing.T) {
	c := newCore(t)
	out, err := c.call("card.parseJSON", []byte(`"{\"name\":\"Nova\"}"`))
	if err != nil || !strings.Contains(string(out), `"name":"Nova"`) || !strings.Contains(string(out), `"tags":[]`) {
		t.Errorf("got %s, %v", out, err)
	}
	id := strings.Repeat("a", 64) + ":a b"
	for input, want := range map[string]string{`"https://example.com/charshare/characters/` + strings.Replace(id, " ", "%20", 1) + `"`: id, `"aria"`: ""} {
		if out, err := c.call("share.characterId", []byte(input)); err != nil || string(out) != fmt.Sprintf("%q", want) {
			t.Errorf("%s: got %s, %v", input, out, err)
		}
	}
	for name, input := range map[string]string{"nope": `1`, "card.parseJSON": `{`, "share.decode": `"%"`} {
		if out, err := c.call(name, []byte(input)); err == nil || out != nil {
			t.Errorf("%s: got %s, %v", name, out, err)
		}
	}
}

func TestCallRecoversFromPanics(t *testing.T) {
	c := newCore(t)
	c.operations["panic"] = func(context.Context, []byte, func([]byte)) ([]byte, error) { panic("boom") }
	if _, err := c.call("panic", nil); err == nil || !strings.Contains(err.Error(), "boom") {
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
		got, err := c.call(step.operation, []byte(step.input))
		if err != nil || string(got) != step.want {
			t.Errorf("%s: got %s, %v, want %s", step.operation, got, err, step.want)
		}
	}
	if _, err := c.call("storage.set", []byte(`{"key":"../x","value":1}`)); err == nil {
		t.Error("invalid key accepted")
	}
	if _, err := c.call("storage.set", []byte(`{"key":"charshare:chats"}`)); err == nil {
		t.Error("saved nothing over a document")
	}
}

func TestStorageOpensOnceItCan(t *testing.T) {
	failure := errors.New("in use")
	dir := t.TempDir()
	c := New(Platform{KDF: vault.NativeKDF, Network: network.NewPolicy(network.Settings{}), OpenStore: func() (store.Store, error) {
		if failure != nil {
			return nil, failure
		}
		return store.OpenFile(dir)
	}})
	if _, err := c.call("storage.status", []byte(`null`)); err != failure {
		t.Errorf("got %v", err)
	}
	failure = nil
	if _, err := c.call("storage.status", []byte(`null`)); err != nil {
		t.Error(err)
	}
}

func TestCancelKeepsReply(t *testing.T) {
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"message":{"content":"Hel"}}`+"\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer model.Close()
	c := newCore(t)
	call := func(name, input string, out any) {
		t.Helper()
		raw, err := c.call(name, []byte(input))
		if err != nil {
			t.Fatal(err)
		}
		if err := jsonx.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	var chat data.Chat
	call("preferences.updateProvider", fmt.Sprintf(`{"baseUrl":%q}`, model.URL), &struct{}{})
	call("chats.create", `{"characterId":"c","name":"n"}`, &chat)
	var events []string
	input := fmt.Sprintf(`{"chatId":%q,"character":{},"content":"Q"}`, chat.ID)
	if _, err := c.Call("reply", "ai.send", []byte(input), func(event []byte) {
		if events = append(events, string(event)); len(events) == 2 {
			if c.Cancel("other") || !c.Cancel("reply") {
				t.Error("canceled the wrong call")
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	call("chats.get", fmt.Sprintf("%q", chat.ID), &chat)
	path := chat.ActivePath()
	if len(path) != 2 || path[1].Content != "Hel" {
		t.Fatalf("saved %+v", path)
	}
	if want := fmt.Sprintf(`{"messageId":%q,"content":"Hel"}`, path[1].ID); events[1] != want {
		t.Errorf("event %s, want %s", events[1], want)
	}
	if c.Cancel("reply") {
		t.Error("still running")
	}
	var count, counts = 0, []int{}
	call("ai.chatTokens", input, &count)
	call("tokens.count", `["Hello","","Hello there"]`, &counts)
	if count < 300 || fmt.Sprint(counts) != "[1 0 2]" {
		t.Errorf("counted %d, %v", count, counts)
	}
}

func TestCheckAI(t *testing.T) {
	status, body := 200, `{}`
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer model.Close()
	c := newCore(t)
	if _, err := c.call("preferences.updateProvider", fmt.Appendf(nil, `{"baseUrl":%q}`, model.URL)); err != nil {
		t.Fatal(err)
	}
	if out, err := c.call("ai.check", []byte("null")); err != nil || string(out) != "null" {
		t.Errorf("got %s, %v", out, err)
	}
	status, body = 404, "model 'x' not found"
	if out, err := c.call("ai.check", []byte("null")); err != nil || string(out) != `{"problem":"model","message":"Ollama request failed: 404 model 'x' not found"}` {
		t.Errorf("got %s, %v", out, err)
	}
}

func TestImportSome(t *testing.T) {
	c := newCore(t)
	if _, err := c.call("preferences.update", []byte(`{"theme":"nord"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.call("personas.create", []byte(`{"name":"Knight"}`)); err != nil {
		t.Fatal(err)
	}
	file, err := c.call("backup.export", []byte(`["personas","preferences"]`))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := c.call("backup.inspect", file); err != nil || !strings.Contains(string(out), `{"category":"preferences","count":0}`) {
		t.Errorf("contents %s, %v", out, err)
	}
	c = newCore(t)
	input := strings.TrimSuffix(string(file), "}") + `,"only":["personas"]}`
	if out, err := c.call("backup.import", []byte(input)); err != nil || !strings.Contains(string(out), `"personas"`) || strings.Contains(string(out), `"preferences"`) {
		t.Errorf("imported %s, %v", out, err)
	}
	if out, err := c.call("preferences.get", []byte("null")); err != nil || strings.Contains(string(out), "nord") {
		t.Errorf("preferences %s, %v", out, err)
	}
}

func TestEraseStopsOthers(t *testing.T) {
	c := newCore(t)
	started := make(chan struct{})
	c.operations["slow"] = func(ctx context.Context, _ []byte, _ func([]byte)) ([]byte, error) {
		close(started)
		<-ctx.Done()
		return nil, c.Vault.Set("charshare:chats", 1)
	}
	if _, err := c.call("storage.set", []byte(`{"key":"charshare:personas","value":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.call("storage.encrypt", []byte(`"p"`)); err != nil {
		t.Fatal(err)
	}
	go c.Call("slow", "slow", nil, func([]byte) {})
	<-started
	if _, err := c.call("storage.erase", []byte("null")); err != nil {
		t.Fatal(err)
	}
	if out, err := c.call("storage.status", []byte("null")); err != nil || string(out) != `{"encrypted":false,"locked":false,"empty":true}` {
		t.Errorf("got %s, %v", out, err)
	}
}

func TestChatStorage(t *testing.T) {
	c := newCore(t)
	const chats = `{"key":"charshare:chats","value":{"a":{"id":"a","name":"A","messages":[{"id":"m","content":"hi","updated_at":3}],"root_id":"m"},"b":{"id":"b","messages":0}}}`
	for _, step := range []struct{ operation, input, want string }{
		{"storage.set", chats, `{}`},
		{"chats.summaries", `null`, `"message_count":1,"shown_count":1,"last_activity":3}],"damaged":["b"]}`},
		{"storage.get", `"charshare:chats"`, `null`},
		{"chats.get", `"a"`, `"content":"hi"`},
		{"storage.set", `{"key":"charshare:chats","value":{"c":{"id":"c","messages":[]}}}`, `{}`},
		{"chats.summaries", `null`, `{"chats":[{"id":"c",`},
		{"storage.delete", `"charshare:chats"`, `{}`},
		{"storage.status", `null`, `"empty":true`},
	} {
		if out, err := c.call(step.operation, []byte(step.input)); err != nil || !strings.Contains(string(out), step.want) {
			t.Errorf("%s: got %s, %v", step.operation, out, err)
		}
	}
	if out, err := c.call("chats.summaries", []byte(`null`)); err != nil || strings.Contains(string(out), `"id"`) {
		t.Errorf("got %s, %v", out, err)
	}
}
