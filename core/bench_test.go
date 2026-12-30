// Package core_test measures the core with as much data as a heavy user has.
// It runs natively and as WASM:
//
//	go test -run - -bench . ./core
//	GOOS=js GOARCH=wasm go test -exec "$(go env GOROOT)/lib/wasm/go_js_wasm_exec" -run - -bench . ./core
package core_test

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"charshare/core/ai"
	"charshare/core/api"
	"charshare/core/backup"
	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/network"
	"charshare/core/nostr"
	"charshare/core/store"
	"charshare/core/tokens"
	"charshare/core/vault"
)

const (
	benchCharacters = 500
	benchChats      = 200
	benchMessages   = 100
	benchLongChat   = 5000
	benchPublished  = 2000
	longChat        = "long"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// counted counts what gets written.
type counted struct {
	store.Store
	writes, bytes atomic.Int64
}

func (c *counted) Write(b store.Batch) error {
	c.writes.Add(1)
	for _, data := range b.Put {
		c.bytes.Add(int64(len(data)))
	}
	return c.Store.Write(b)
}

// report adds what each operation wrote.
func (c *counted) report(b *testing.B, f func()) {
	c.writes.Store(0)
	c.bytes.Store(0)
	b.ReportAllocs()
	n, start := 0, cpuTime()
	for b.Loop() {
		f()
		n++
	}
	b.ReportMetric(float64(cpuTime()-start)/float64(n)/1e6, "cpu-ms/op")
	b.ReportMetric(float64(c.writes.Load())/float64(n), "writes/op")
	b.ReportMetric(float64(c.bytes.Load())/float64(n)/1e6, "MB-written/op")
}

var words = strings.Fields("the lantern swung over a narrow street while Mira counted coins, listened for footsteps and decided “not tonight” — *she smiles* then walked home slowly through cold rain")

// prose returns text of about n words that differs by seed.
func prose(seed, n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(words[(seed*7+i*i+i*seed)%len(words)])
		b.WriteByte(" \n"[btoi(i%40 == 39)])
	}
	return b.String()
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func benchCharacter(i int, author string) *data.Character {
	return &data.Character{
		ID: data.CharacterID(author, "c"+strconv.Itoa(i)), Version: 1, Author: author, CreatedAt: data.Time(i+1) * 1000, UpdatedAt: data.Time(i+1) * 1000,
		CharacterFields: data.CharacterFields{
			Name: "Character " + strconv.Itoa(i), Description: prose(i, 80), Personality: prose(i+1, 250), Scenario: prose(i+2, 80), FirstMessage: prose(i+3, 120),
			Tags: []string{"fantasy", "tag" + strconv.Itoa(i%50)}, Media: []data.Media{{URL: "https://example.com/" + strconv.Itoa(i) + ".png", Type: "image"}},
			AlternateGreetings: []string{prose(i, 60)}, ExampleDialogues: []string{prose(i, 60)}, Language: "en",
		},
	}
}

func benchChat(id string, messages int) *data.Chat {
	chat := &data.Chat{ID: id, CreatedAt: 1, ActiveChild: map[string]string{}, ChatFields: data.ChatFields{CharacterID: "c", Name: id, TTSPitch: 1, TTSSpeed: 1}}
	parent := ""
	for i := range messages {
		m := data.Message{ID: fmt.Sprintf("%s-%08d-0000-4000-8000-000000000000", id, i), ParentID: data.Ref(parent), Role: data.RoleUser, Content: prose(i, 60), CreatedAt: data.Time(i), UpdatedAt: data.Time(i)}
		if i%2 == 1 {
			m.Role = data.RoleCharacter
		}
		if parent == "" {
			chat.RootID = data.Ref(m.ID)
		} else {
			chat.ActiveChild[parent] = m.ID
		}
		chat.Messages = append(chat.Messages, m)
		parent = m.ID
	}
	return chat
}

var benchKeys = identity.NewKeyring()

// heavy has the documents of a heavy user.
var heavy = sync.OnceValue(func() map[string]jsontext.Value {
	var chats, own, saved jsonx.Map[any]
	for i := range benchChats {
		id := "chat" + strconv.Itoa(i)
		chats.Set(id, benchChat(id, benchMessages))
	}
	chats.Set(longChat, benchChat(longChat, benchLongChat))
	for i := range benchCharacters / 2 {
		c := benchCharacter(i, benchKeys.PublicKey)
		own.Set(c.ID, &data.OwnCharacter{ID: c.ID, Character: c})
		c = benchCharacter(i, strings.Repeat("ab", 32))
		saved.Set(c.ID, &data.SavedCharacter{Character: c})
	}
	out := map[string]jsontext.Value{}
	for name, document := range map[string]any{"chats": chats, "my-characters": own, "saved-characters": saved, "keyring": benchKeys} {
		out[store.Prefix+name] = must(jsonx.Marshal(document))
	}
	return out
})

var kinds = []struct {
	name       string
	passphrase string
}{{"plain", ""}, {"encrypted", "secret"}}

func platform(s store.Store, dial nostr.Dial) api.Platform {
	return api.Platform{
		OpenStore: func() (store.Store, error) { return s, nil },
		KDF:       vault.NativeKDF, DialRelay: dial, Network: network.NewPolicy(network.Settings{Mode: network.Full}),
	}
}

func open(b *testing.B, passphrase string, documents map[string]jsontext.Value) (*counted, *api.Services) {
	b.Helper()
	s := &counted{Store: openStore(b)}
	services := must(api.Open(platform(s, nil)))
	if err := services.Vault.Import(documents); err != nil {
		b.Fatal(err)
	}
	if passphrase != "" {
		if err := services.Vault.Enable(passphrase); err != nil {
			b.Fatal(err)
		}
	}
	if _, _, err := services.Data.ChatList(); err != nil { // converts them
		b.Fatal(err)
	}
	return s, services
}

func BenchmarkStartup(b *testing.B) {
	for _, kind := range kinds {
		b.Run(kind.name, func(b *testing.B) {
			s, services := open(b, kind.passphrase, heavy())
			s.report(b, func() {
				if kind.passphrase != "" {
					// The key derivation has its own benchmark.
					forget(services.Vault)
				} else {
					services = must(api.Open(platform(s, nil)))
				}
				must(services.Data.Preferences())
				must(services.Data.Identity())
				must(services.Data.OwnCharacters())
				must(services.Data.SavedCharacters())
				must(services.Data.Personas())
				if chats, _, err := services.Data.ChatList(); err != nil || len(chats) != benchChats+1 {
					b.Fatal(len(chats), err)
				}
			})
		})
	}
}

// forget drops all decoded documents.
func forget(v *vault.Vault) {
	for _, key := range must(v.Keys()) {
		v.Replace(key, func(any) any { return nil })
	}
}

// BenchmarkMigrate converts the chats of an older version.
func BenchmarkMigrate(b *testing.B) {
	for _, kind := range kinds {
		b.Run(kind.name, func(b *testing.B) {
			s := &counted{Store: openStore(b)}
			services := must(api.Open(platform(s, nil)))
			if err := services.Vault.Import(heavy()); err != nil {
				b.Fatal(err)
			}
			if kind.passphrase != "" {
				if err := services.Vault.Enable(kind.passphrase); err != nil {
					b.Fatal(err)
				}
			}
			old := map[string][]byte{data.OldChatsKey: must(s.Get(data.OldChatsKey))}
			s.report(b, func() {
				if chats, _, err := services.Data.ChatList(); err != nil || len(chats) != benchChats+1 {
					b.Fatal(len(chats), err)
				}
				b.StopTimer()
				if err := services.Data.DeleteAllChats(); err != nil {
					b.Fatal(err)
				}
				if err := s.Store.Write(store.Batch{Put: old}); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			})
		})
	}
}

// BenchmarkEncrypt turns encryption on and off.
func BenchmarkEncrypt(b *testing.B) {
	s, services := open(b, "", heavy())
	s.report(b, func() {
		if err := errors.Join(services.Vault.Enable("secret"), services.Vault.Disable("secret")); err != nil {
			b.Fatal(err)
		}
	})
}

func BenchmarkUnlock(b *testing.B) {
	_, services := open(b, "secret", heavy())
	for b.Loop() {
		if err := services.Vault.Unlock("secret"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSave(b *testing.B) {
	for _, kind := range kinds {
		s, services := open(b, kind.passphrase, heavy())
		d := services.Data
		long := must(d.Chat(longChat))
		versions := []string{long.Messages[100].ID, ""}
		_, other, err := d.AddReply(longChat, long.Messages[99].ID, data.RoleCharacter, "Other")
		if err != nil {
			b.Fatal(err)
		}
		versions[1] = other.ID
		switched := 0
		last := long.Messages[len(long.Messages)-1].ID
		for _, action := range []struct {
			name string
			run  func()
		}{
			{"message", func() { d.AddMessage(longChat, data.RoleUser, "Hello there") }},
			{"edit", func() { must(d.SetMessage(longChat, last, "Edited")) }},
			{"edit-old", func() { switched++; must(d.SetMessage(longChat, long.Messages[1000].ID, strconv.Itoa(switched))) }},
			{"switch-branch", func() { switched++; must(d.SwitchBranch(longChat, versions[switched%2])) }},
			{"branch", func() { d.AddReply(longChat, long.Messages[100].ID, data.RoleCharacter, "Other") }},
			{"draft", func() { must(d.UpdateChat("chat1", jsontext.Value(`{"draft":"typing"}`))) }},
			{"draft-long", func() { must(d.UpdateChat(longChat, jsontext.Value(`{"draft":"typing"}`))) }},
			{"open-chat", func() { must(d.Chat(longChat)) }},
			{"open-chat-first", func() { forget(services.Vault); must(d.Chat(longChat)) }},
			{"character", func() { must(d.SaveCharacter(benchCharacter(3, strings.Repeat("ab", 32)), false)) }},
			{"preferences", func() {
				var patch jsonx.Map[jsontext.Value]
				patch.Set("theme", jsontext.Value(`"nord"`))
				must(d.UpdatePreferences(patch))
			}},
			{"get-preferences", func() { must(d.Preferences()) }},
		} {
			b.Run(kind.name+"/"+action.name, func(b *testing.B) { s.report(b, action.run) })
		}
	}
}

// BenchmarkReply is sending a message in the long chat and getting a reply of
// 500 chunks.
func BenchmarkReply(b *testing.B) {
	for _, kind := range kinds {
		b.Run(kind.name, func(b *testing.B) {
			s, services := open(b, kind.passphrase, heavy())
			var reply strings.Builder
			for range 500 {
				reply.WriteString(`data: {"choices":[{"delta":{"content":" *word*"}}]}` + "\n\n")
			}
			reply.WriteString("data: [DONE]\n")
			services.AI.Fetch = func(context.Context, ai.Request) (*ai.Response, error) {
				return &ai.Response{Status: 200, Body: io.NopCloser(strings.NewReader(reply.String()))}, nil
			}
			s.report(b, func() {
				if err := services.AI.Send(context.Background(), longChat, ai.Character{}, "Hello", func(e ai.Event) {
					must(jsonx.Marshal(e))
				}); err != nil {
					b.Fatal(err)
				}
			})
		})
	}
}

func BenchmarkTokens(b *testing.B) {
	_, services := open(b, "", heavy())
	chat := must(services.Data.Chat(longChat))
	tokens.Count("load")
	b.Run("chat", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			services.AI.ChatTokens(chat, ai.Character{})
		}
	})
	text, i := prose(1, 1000), 0
	b.Run("1000-words", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			i++
			tokens.Count(strconv.Itoa(i) + text) // it remembers those it has seen
		}
	})
}

func BenchmarkBackup(b *testing.B) {
	all := []backup.Category{backup.Characters, backup.SavedCharacters, backup.Chats, backup.Preferences}
	_, services := open(b, "", heavy())
	b.Run("export", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			must(services.Backup.Export(all))
		}
	})
	file := must(services.Backup.Export(all))
	b.Run("import", func(b *testing.B) {
		s := &counted{}
		s.report(b, func() {
			s.Store = openStore(b)
			fresh := must(api.Open(platform(s, nil)))
			if err := fresh.Vault.Set(store.Prefix+"keyring", benchKeys); err != nil {
				b.Fatal(err)
			}
			must(fresh.Backup.Import(context.Background(), file, nil, nil))
		})
	})
}

// relayStub answers from encoded events, newest first, so that a benchmark
// hardly measures the relay itself.
type relayStub struct {
	events   []encoded
	messages chan []byte
	closed   chan struct{}
	once     sync.Once
}

type encoded struct {
	createdAt int64
	raw       string
}

func (r *relayStub) Read() ([]byte, error) {
	select {
	case message := <-r.messages:
		return message, nil
	case <-r.closed:
		return nil, io.EOF
	}
}

func (r *relayStub) Write(_ context.Context, message []byte) error {
	var parts []jsontext.Value
	if err := jsonx.Unmarshal(message, &parts); err != nil || string(parts[0]) != `"REQ"` {
		return err
	}
	var filter struct {
		Until int64    `json:"until"`
		Limit int      `json:"limit"`
		Kinds []uint16 `json:"kinds"`
	}
	if err := jsonx.Unmarshal(parts[2], &filter); err != nil {
		return err
	}
	go func() {
		n := 0
		for _, e := range r.events {
			if filter.Kinds[0] != 31333 || filter.Limit > 0 && n == filter.Limit {
				break
			}
			if filter.Until == 0 || e.createdAt <= filter.Until {
				r.send(`["EVENT",` + string(parts[1]) + `,` + e.raw + `]`)
				n++
			}
		}
		r.send(`["EOSE",` + string(parts[1]) + `]`)
	}()
	return nil
}

func (r *relayStub) send(message string) {
	select {
	case r.messages <- []byte(message):
	case <-r.closed:
	}
}

func (r *relayStub) Close() error {
	r.once.Do(func() { close(r.closed) })
	return nil
}

var published = sync.OnceValue(func() []encoded {
	secret := [32]byte{31: 7}
	out := make([]encoded, benchPublished)
	for i := range out {
		c := benchCharacter(i, "")
		content := must(jsonx.Marshal(map[string]any{
			"name": c.Name, "description": c.Description, "personality": c.Personality, "scenario": c.Scenario, "first_message": c.FirstMessage,
			"alternate_greetings": c.AlternateGreetings, "example_dialogues": c.ExampleDialogues, "media": c.Media, "version": 1,
		}))
		at := int64(1_700_000_000 + benchPublished - i)
		e := must(nostr.Sign(nostr.Template{Kind: 31333, CreatedAt: at, Content: string(content), Tags: []nostr.Tag{
			{"d", "c" + strconv.Itoa(i)}, {"n", "character"}, {"t", "fantasy"}, {"published_at", strconv.FormatInt(at, 10)},
		}}, secret))
		out[i] = encoded{at, string(must(jsonx.Marshal(e)))}
	}
	return out
})

func online(b *testing.B, relays int, events []encoded) *api.Services {
	b.Helper()
	dial := func(context.Context, string) (nostr.Conn, error) {
		return &relayStub{events: events, messages: make(chan []byte, 100), closed: make(chan struct{})}, nil
	}
	services := must(api.Open(platform(openStore(b), dial)))
	var urls []string
	for i := range relays {
		urls = append(urls, "wss://relay"+strconv.Itoa(i)+".test")
	}
	var patch jsonx.Map[jsontext.Value]
	patch.Set("nostrRelays", must(jsonx.Marshal(urls)))
	must(services.Data.UpdatePreferences(patch))
	return services
}

// BenchmarkRelays loads characters that all of five relays have.
func BenchmarkRelays(b *testing.B) {
	ctx := context.Background()
	b.Run("browse-page", func(b *testing.B) {
		services := online(b, 5, published())
		b.ReportAllocs()
		for b.Loop() {
			page := must(services.Social.Browse(ctx, false, func(*data.Character) {}))
			if len(page.Characters) != 30 {
				b.Fatal(errors.New("incomplete page"))
			}
		}
	})
	b.Run("search-2000", func(b *testing.B) {
		services := online(b, 5, published())
		b.ReportAllocs()
		for b.Loop() {
			if found := must(services.Social.Search(ctx, "fantasy", nil)); len(found) != benchPublished {
				b.Fatal(len(found))
			}
		}
	})
}

func BenchmarkVerify(b *testing.B) {
	var e nostr.Event
	if err := jsonx.Unmarshal([]byte(published()[0].raw), &e); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if !e.Verify() {
			b.Fatal("not valid")
		}
	}
}

// BenchmarkCall includes the JSON that the web and desktop apps exchange with
// the core.
func BenchmarkCall(b *testing.B) {
	s := openStore(b)
	c := api.New(platform(s, nil))
	call := func(name string, input any) []byte {
		return must(c.Call("1", name, must(jsonx.Marshal(input)), func([]byte) {}))
	}
	call("storage.import", heavy())
	for _, test := range []struct {
		name  string
		input any
	}{
		{"chats.list", nil},
		{"chats.get", longChat},
		{"chats.addMessage", map[string]string{"chatId": longChat, "role": "user", "content": "Hello"}},
		{"ai.chatTokens", map[string]any{"chatId": longChat, "character": map[string]any{}}},
		{"characters.list", nil},
	} {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				call(test.name, test.input)
			}
		})
	}
}
