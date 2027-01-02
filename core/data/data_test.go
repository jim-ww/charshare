package data

import (
	"encoding/json/jsontext"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/nostr"
	"charshare/core/store"
	"charshare/core/vault"
)

var stores sync.Map // of the vaults

func newData(t *testing.T) *Data {
	t.Helper()
	s, err := store.OpenFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	v, err := vault.Open(s, vault.NativeKDF)
	if err != nil {
		t.Fatal(err)
	}
	stores.Store(v, s)
	d := New(v)
	now := time.UnixMilli(1000)
	d.now = func() time.Time { now = now.Add(time.Millisecond); return now }
	return d
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func (d *Data) seed(key, document string) {
	if err := d.vault.Set(key, jsontext.Value(document)); err != nil {
		panic(err)
	}
}

func (d *Data) stored(key string) string {
	var raw jsontext.Value
	must(d.vault.Get(key, &raw))
	return string(raw)
}

// storedChats returns all documents about chats.
func (d *Data) storedChats() string {
	var out strings.Builder
	for _, key := range must(d.chatKeys()) {
		out.WriteString(d.stored(key) + "\n")
	}
	return out.String()
}

func contents(messages []Message) string {
	var out []string
	for _, m := range messages {
		out = append(out, m.Content)
	}
	return strings.Join(out, ",")
}

func say(d *Data, chat *Chat, role Role, content string) Message {
	_, m, err := d.AddMessage(chat.ID, role, content)
	return must(m, err)
}

func expectPath(t *testing.T, d *Data, id, want string) *Chat {
	t.Helper()
	chat := must(d.Chat(id))
	if got := contents(chat.ActivePath()); got != want {
		t.Errorf("shown: %q, want %q", got, want)
	}
	return chat
}

func TestChatLifecycle(t *testing.T) {
	d := newData(t)
	d.UpdatePreferences(parse(`{"defaultBackground":" bg "}`))
	a, b := must(d.CreateChat("c1", "One", "p")), must(d.CreateChat("c2", "Two", ""))
	if a.ActiveBackground != "bg" || a.Backgrounds[0] != "bg" || a.TTSProvider.Provider != "local" || a.TTSPitch != 1 {
		t.Errorf("got %+v", a)
	}
	must(d.UpdateChat(a.ID, jsontext.Value(`{"name":"Renamed","draft":"typing…","tts_provider":null}`)))
	chats, damaged, err := d.Chats()
	if err != nil || damaged != nil || len(chats) != 2 || chats[1].Name != "Two" {
		t.Fatalf("got %v, %v, %v", chats, damaged, err)
	}
	if c := chats[0]; c.Name != "Renamed" || c.Draft != "typing…" || c.TTSProvider != nil || c.PersonaID != "p" {
		t.Errorf("got %+v", c)
	}
	if d.DeleteChat(a.ID); len(first(d.Chats())) != 1 {
		t.Error("not deleted")
	}
	if _, err := d.Chat(a.ID); err != ErrChatNotFound {
		t.Errorf("got %v", err)
	}
	if d.DeleteAllChats(); len(first(d.Chats())) != 0 {
		t.Error("not all deleted")
	}
	if _, _, err := d.AddMessage(b.ID, RoleUser, "x"); err != ErrChatNotFound {
		t.Errorf("got %v", err)
	}
}

func first(chats []*Chat, _ []string, _ error) []*Chat { return chats }

func TestBackgrounds(t *testing.T) {
	d := newData(t)
	id := must(d.CreateChat("c", "", "")).ID
	for _, url := range []string{"a", " a ", "  ", "b"} {
		must(d.AddBackground(id, url))
	}
	must(d.UpdateChat(id, jsontext.Value(`{"active_background":"a"}`)))
	if c := must(d.RemoveBackground(id, "b")); c.ActiveBackground != "a" || !slices.Equal(c.Backgrounds, []string{"a"}) {
		t.Errorf("got %+v", c)
	}
	if c := must(d.RemoveBackground(id, "a")); c.ActiveBackground != "" || len(c.Backgrounds) != 0 {
		t.Errorf("got %+v", c)
	}
}

func TestBranches(t *testing.T) {
	d := newData(t)
	chat := must(d.CreateChat("c", "", ""))
	hello := say(d, chat, RoleUser, "hello")
	a := say(d, chat, RoleCharacter, "A")
	say(d, chat, RoleUser, "on A")
	if _, _, err := d.AddReply(chat.ID, hello.ID, RoleCharacter, "B"); err != nil {
		t.Fatal(err)
	}
	c := expectPath(t, d, chat.ID, "hello,B")
	if got := contents(c.Siblings(a.ID)); got != "A,B" {
		t.Errorf("siblings %s", got)
	}
	must(d.SwitchBranch(chat.ID, a.ID))
	expectPath(t, d, chat.ID, "hello,A,on A")

	_, edited, err := d.EditMessage(chat.ID, hello.ID, "hi")
	if err != nil || edited == nil {
		t.Fatal(err)
	}
	c = expectPath(t, d, chat.ID, "hi")
	if c.LastActivity() != edited.UpdatedAt || contents(c.Siblings(hello.ID)) != "hello,hi" {
		t.Errorf("got %v, %s", c.LastActivity(), contents(c.Siblings(hello.ID)))
	}
	must(d.SwitchBranch(chat.ID, hello.ID))
	expectPath(t, d, chat.ID, "hello,A,on A")
	if _, same, err := d.EditMessage(chat.ID, hello.ID, "hello"); same != nil || err != nil {
		t.Errorf("unchanged edit: %v, %v", same, err)
	}
	must(d.SetMessage(chat.ID, a.ID, "A2"))
	expectPath(t, d, chat.ID, "hello,A2,on A")
	if _, _, err := d.AddReply(chat.ID, "missing", RoleUser, "x"); err != ErrMessageNotFound {
		t.Errorf("got %v", err)
	}
}

func TestDeleteMessage(t *testing.T) {
	for _, test := range []struct {
		remove int
		want   string
	}{{0, "b,c"}, {1, "a,c"}, {2, "a,b"}} {
		d := newData(t)
		chat := must(d.CreateChat("c", "", ""))
		ids := []string{say(d, chat, RoleUser, "a").ID, say(d, chat, RoleCharacter, "b").ID, say(d, chat, RoleUser, "c").ID}
		must(d.DeleteMessage(chat.ID, ids[test.remove]))
		c := expectPath(t, d, chat.ID, test.want)
		say(d, chat, RoleUser, "new")
		expectPath(t, d, chat.ID, test.want+",new")
		if len(c.Messages) != 2 {
			t.Errorf("%d messages", len(c.Messages))
		}
	}

	d := newData(t)
	chat := must(d.CreateChat("c", "", ""))
	old := say(d, chat, RoleUser, "old")
	_, edited, _ := d.EditMessage(chat.ID, old.ID, "new")
	must(d.DeleteMessage(chat.ID, edited.ID))
	expectPath(t, d, chat.ID, "old") // another first message takes over
	must(d.DeleteMessage(chat.ID, old.ID))
	say(d, expectPath(t, d, chat.ID, ""), RoleUser, "again")
	parent := expectPath(t, d, chat.ID, "again").Messages[0].ID
	var last Message
	for _, text := range []string{"one", "two", "three"} {
		_, last, _ = d.AddReply(chat.ID, parent, RoleCharacter, text)
	}
	must(d.DeleteMessage(chat.ID, last.ID))
	expectPath(t, d, chat.ID, "again,two") // and so does another reply
}

func TestExportAndImportChat(t *testing.T) {
	d := newData(t)
	chat := must(d.CreateChat("c", "Name", "p"))
	say(d, chat, RoleUser, "hello <&>")
	must(d.UpdateChat(chat.ID, jsontext.Value(`{"draft":"private","tts_voice_id":"m2"}`)))
	exported := must(d.ExportChat(chat.ID))
	if !strings.Contains(exported, "\n  \"messages\": [") || !strings.Contains(exported, "<&>") {
		t.Errorf("got %s", exported)
	}
	imported := must(d.ImportChat("other", exported, ""))
	if imported.ID == chat.ID || imported.CharacterID != "other" || imported.PersonaID != "" || imported.Draft != "" || imported.TTSVoiceID != "m2" {
		t.Errorf("got %+v", imported)
	}
	expectPath(t, d, imported.ID, "hello <&>")
	for in, want := range map[string]error{
		`nope`: errNotJSON, `{"foo":1}`: errNotChat, `[]`: errNotChat, `null`: errNotChat, `{"name":"x","messages":[1]}`: errNotChat, `{"name":null,"messages":[]}`: errNotChat,
	} {
		if _, err := d.ImportChat("c", in, ""); err != want {
			t.Errorf("%s: got %v", in, err)
		}
	}
}

func TestOldAndDamagedChats(t *testing.T) {
	d := newData(t)
	const damaged = `{"id":"bad","messages":"?","note":"\ud83d"}`
	d.seed(OldChatsKey, `{"z":{"id":"z","character_id":"c","name":"Old","messages":[{"id":"m","parent_id":null,"role":"user","content":"hi","created_at":1.5,"updated_at":2,"extra":[1]}],
		"root_id":"m","active_child":{},"created_at":1,"from_the_future":{"x":1}},"bad":`+damaged+`,"loop":{"id":"loop","messages":[{"id":"m","parent_id":"m"}],"root_id":"m","active_child":{"m":"m"}}}`)
	chats, bad, err := d.Chats()
	if err != nil || len(chats) != 2 || !slices.Equal(bad, []string{"bad"}) {
		t.Fatalf("got %v, %v, %v", chats, bad, err)
	}
	if c := chats[0]; c.TTSVoiceID != "f1" || c.TTSSpeed != 1 || c.TTSProvider.Provider != "local" || c.Backgrounds != nil {
		t.Errorf("defaults missing: %+v", c)
	}
	if len(chats[1].ActivePath()) != 1 {
		t.Error("loop not stopped")
	}
	must(d.UpdateChat("z", jsontext.Value(`{"name":"New"}`)))
	stored := d.storedChats()
	for _, want := range []string{`"from_the_future":{"x":1}`, `"extra":[1]`, `"damaged":` + damaged, `"created_at":1.5`, `"backgrounds":[]`, `"parent_id":null`} {
		if !strings.Contains(stored, want) {
			t.Errorf("%s missing from %s", want, stored)
		}
	}
	if chats, bad, _ := d.Chats(); len(chats) != 2 || chats[0].ID != "z" || len(bad) != 1 {
		t.Error("order changed")
	}
}

func TestRestore(t *testing.T) {
	d := newData(t)
	chat := must(d.CreateChat("c", "Name", ""))
	backup := must(d.Chat(chat.ID))
	check := func(want Restored, replace bool) {
		t.Helper()
		if got, err := d.RestoreChat(backup, replace); got != want || err != nil {
			t.Errorf("got %s, %v, want %s", got, err, want)
		}
	}
	check(Skipped, false)
	must(d.UpdateChat(chat.ID, jsontext.Value(`{"name":"Changed"}`)))
	check(Conflict, false)
	if must(d.Chat(chat.ID)).Name != "Changed" {
		t.Error("conflict changed the chat")
	}
	check(Updated, true)
	d.DeleteChat(chat.ID)
	check(Added, false)
	if must(d.Chat(chat.ID)).Name != "Name" {
		t.Error("not restored")
	}
	if _, err := d.RestoreChat(&Chat{}, false); err == nil {
		t.Error("restored a chat without an ID")
	}
}

func TestPersonas(t *testing.T) {
	d := newData(t)
	initial := must(d.Personas())
	if len(initial) != 1 || !initial[0].AutoName || must(d.Personas())[0].ID != initial[0].ID {
		t.Fatalf("got %+v", initial)
	}
	id := initial[0].ID
	if err := d.DeletePersona(id); err != errOnlyPersona {
		t.Errorf("got %v", err)
	}
	// Saving the form with the automatic name keeps it automatic.
	if p := must(d.UpdatePersona(id, " User ", "me")); !p.AutoName || p.Description != "me" {
		t.Errorf("got %+v", p)
	}
	must(d.ImportAccount(must(identity.ExportBackup(identity.NewKeyring(), &identity.ProfileFields{Username: "jo"}))))
	if p := must(d.UpdatePersona(id, "jo", "me")); !p.AutoName || p.DisplayName("jo") != "jo" {
		t.Errorf("got %+v", p)
	}
	draft := must(ParsePersona(must(d.ExportPersona(id))))
	if draft != (PersonaDraft{"jo", "me"}) {
		t.Errorf("got %+v", draft)
	}
	if p := must(d.UpdatePersona(id, "Mask", "me")); p.AutoName || p.DisplayName("jo") != "Mask" {
		t.Errorf("got %+v", p)
	}
	other := must(d.CreatePersona("  ", ""))
	if other.AutoName || other.DisplayName("jo") != "User" {
		t.Errorf("got %+v", other)
	}
	if err := d.DeletePersona(id); err != nil || must(d.Personas())[0].ID != other.ID {
		t.Errorf("got %v", err)
	}
	if _, err := d.UpdatePersona(id, "", ""); err != errPersonaNotFound {
		t.Errorf("got %v", err)
	}
	if got := must(d.RestorePersona(&Persona{ID: other.ID, Name: "x"}, false)); got != Conflict {
		t.Errorf("got %v", got)
	}
	for in, want := range map[string]error{`x`: errNotJSON, `{"description":"x"}`: errNotPersona, `1`: errNotPersona} {
		if _, err := ParsePersona(in); err != want {
			t.Errorf("%s: %v", in, err)
		}
	}
}

func parse(s string) object {
	var o object
	if err := jsonx.Unmarshal([]byte(s), &o); err != nil {
		panic(err)
	}
	return o
}

func TestPreferences(t *testing.T) {
	d := newData(t)
	p := must(d.Preferences())
	if p.Theme != "dracula" || p.Provider.Provider != Ollama || p.ProviderConfigs.Len() != 5 || len(p.Relays) != 4 || *p.MicSilenceTimeout != 1500 {
		t.Errorf("got %+v", p)
	}
	must(d.UpdatePreferences(parse(`{"nostrRelays":[],"personaSelections":{"a":"1","b":"2"},"micSilenceTimeoutMs":null}`)))
	must(d.UpdatePreferences(parse(`{"personaSelections":{"b":"3"},"theme":"light"}`)))
	p = must(d.Preferences())
	if len(p.Relays) != 0 || len(p.PersonaSelections) != 1 || p.PersonaSelections["b"] != "3" || p.MicSilenceTimeout != nil || p.Theme != "light" {
		t.Errorf("got %+v", p)
	}

	must(d.UpdateProvider(parse(`{"temperature":0.3,"model":"mine"}`)))
	p = must(d.SwitchProvider(OpenRouter))
	if p.Provider.Model != "openrouter/free" || p.Provider.TOSAgreed {
		t.Errorf("got %+v", p.Provider)
	}
	must(d.UpdateProvider(parse(`{"apiKey":"key","temperature":2}`)))
	p = must(d.SwitchProvider(Ollama))
	if p.Provider.Temperature != 0.3 || p.Provider.Model != "mine" {
		t.Errorf("got %+v", p.Provider)
	}
	p = must(d.ResetSampling())
	if saved, _ := p.ProviderConfigs.Get("ollama"); p.Provider.Temperature != 1.15 || p.Provider.Model != "mine" || saved.Temperature != 1.15 {
		t.Errorf("got %+v", p.Provider)
	}
	if c, _ := p.ProviderConfigs.Get("openrouter"); c.APIKey != "key" || c.Temperature != 2 {
		t.Errorf("other provider changed: %+v", c)
	}
	if _, err := d.SwitchProvider("nope"); err == nil {
		t.Error("switched to an unknown provider")
	}
}

func TestOldAndDamagedPreferences(t *testing.T) {
	d := newData(t)
	d.seed(preferencesKey, `{"theme":"nord","chatOpacity":"wrong","showNsfw":true,"future":{"a":1},"later":2,
		"provider":{"provider":"openrouter","apiKey":"k","temperature":"hot","tosAgreed":true,"new_option":7},
		"providerConfigs":{"huggingface":null,"ollama":{"provider":"ollama","model":"m"},"next":{"provider":"next","model":"n"}}}`)
	p := must(d.UpdatePreferences(parse(`{"autoReadAloud":true}`)))
	if p.Theme != "nord" || p.ChatOpacity != 100 || !p.ShowNSFW || !p.AutoReadAloud {
		t.Errorf("got %+v", p)
	}
	if c := p.Provider; c.APIKey != "k" || c.Temperature != 1 || !c.TOSAgreed || c.RequestTimeout != 120 {
		t.Errorf("got %+v", c)
	}
	ollama, _ := p.ProviderConfigs.Get("ollama")
	hugging, _ := p.ProviderConfigs.Get("huggingface")
	if ollama.Model != "m" || ollama.KeepAliveMinutes != 10 || !ollama.TOSAgreed || hugging.Model == "" || p.ProviderConfigs.Len() != 6 {
		t.Errorf("got %+v, %+v", ollama, hugging)
	}
	stored := d.stored(preferencesKey)
	for _, want := range []string{`"future":{"a":1}`, `"later":2`, `"new_option":7`, `"next":{`} {
		if !strings.Contains(stored, want) {
			t.Errorf("%s missing from %s", want, stored)
		}
	}
}

func TestImportPreferences(t *testing.T) {
	d := newData(t)
	must(d.UpdateProvider(parse(`{"model":"mine"}`)))
	p := must(d.ImportPreferences(parse(`{"theme":"silk","provider":{},"providerConfigs":{"openrouter":{"provider":"openrouter","apiKey":"k"}}}`)))
	c, _ := p.ProviderConfigs.Get("openrouter")
	if p.Theme != "silk" || p.Provider.Model != "mine" || c.APIKey != "k" || p.ProviderConfigs.Len() != 5 {
		t.Errorf("got %+v", p)
	}
}

func TestSaveEncodesLikeMarshal(t *testing.T) {
	d := newData(t)
	var items collection
	check := func() {
		t.Helper()
		if err := d.save(personasKey, items); err != nil {
			t.Fatal(err)
		}
		if got, want := d.stored(personasKey), string(must(jsonx.Marshal(items))); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	check()
	items.Set("b", jsontext.Value(`{"text":"\ud83d"}`))
	items.Set("a\"\\\n<é\xff", jsontext.Value(`1.50`))
	check()
	loaded := must(d.load(personasKey))
	loaded.Delete("b")
	if again := must(d.load(personasKey)); again.Len() != 2 {
		t.Error("changing a loaded document changed the next one")
	}
}

func TestLockedDataIsReported(t *testing.T) {
	d := newData(t)
	must(d.CreateChat("c", "", ""))
	d.vault.Enable("p")
	d.vault.Lock()
	if _, _, err := d.Chats(); !errors.Is(err, vault.ErrLocked) {
		t.Errorf("got %v", err)
	}
	if _, err := d.CreateChat("c", "", ""); !errors.Is(err, vault.ErrLocked) {
		t.Errorf("got %v", err)
	}
}

func BenchmarkAddMessage(b *testing.B) {
	d := New(must(vault.Open(must(store.OpenFile(b.TempDir())), vault.NativeKDF)))
	chat := must(d.CreateChat("c", "", ""))
	for range 1000 {
		say(d, chat, RoleUser, strings.Repeat("word ", 1000))
	}
	for b.Loop() {
		must(d.SetMessage(chat.ID, "", ""))
	}
}

func TestAccount(t *testing.T) {
	d := newData(t)
	guest := must(d.Identity())
	if guest.Registered || guest.Profile != nil || must(d.Identity()).Keyring != guest.Keyring {
		t.Errorf("got %+v", guest)
	}
	if _, err := d.Account(); err != ErrNoAccount {
		t.Errorf("got %v", err)
	}
	guestBackup := must(d.ExportAccount())
	keyring := identity.NewKeyring()
	backup := must(identity.ExportBackup(keyring, &identity.ProfileFields{Username: "jo", ImageURL: "x"}))
	if _, err := d.ImportAccount("{}"); err != identity.ErrUnrecognized || must(d.Identity()).Keyring != guest.Keyring {
		t.Errorf("a bad backup replaced the account: %v", err)
	}
	account := must(d.ImportAccount(backup))
	if account.Keyring != keyring || !account.Registered || account.Profile.Username != "jo" || must(d.ExportAccount()) != backup {
		t.Errorf("got %+v", account)
	}
	other := must(d.ImportAccount(guestBackup))
	if other.Keyring != guest.Keyring || other.Profile != nil {
		t.Errorf("got %+v", other)
	}
	out := must(d.LogOut())
	if out.Registered || out.Keyring == guest.Keyring {
		t.Errorf("got %+v", out)
	}
	d.seed(keyringKey, `{"publicKey":1}`)
	if _, err := d.Identity(); err == nil || d.stored(keyringKey) != `{"publicKey":1}` {
		t.Error("damaged keys were replaced")
	}
}

func TestParseProfile(t *testing.T) {
	parse := func(content string, tags ...nostr.Tag) string {
		p := ParseProfile(nostr.Event{PubKey: "k", CreatedAt: 9, Content: content, Tags: tags})
		return string(must(jsonx.Marshal(p)))
	}
	for _, test := range []struct{ got, want string }{
		{parse(`{"name":"a","about":"b","picture":"c"}`, nostr.Tag{"published_at", "5"}),
			`{"id":"k","username":"a","description":"b","image_url":"c","created_at":5000,"updated_at":9000,"deleted":false,"deleted_at":null}`},
		{parse(`{"name":1,"about":null,"lud16":"x"}`, nostr.Tag{"published_at", "50"}),
			`{"id":"k","username":"","description":"","created_at":9000,"updated_at":9000,"deleted":false,"deleted_at":null}`},
		{parse(`{"charshare_deleted":true}`),
			`{"id":"k","username":"","description":"","created_at":9000,"updated_at":9000,"deleted":true,"deleted_at":9000}`},
		{parse(`[]`), `null`}, {parse(``), `null`},
	} {
		if test.got != test.want {
			t.Errorf("got %s, want %s", test.got, test.want)
		}
	}
}
