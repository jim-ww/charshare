package data

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"charshare/core/jsonx"
	"charshare/core/store"
	"charshare/core/vault"
)

// oldChats returns a random document as older versions wrote it, along with
// what they read from it.
func oldChats(random *rand.Rand, chats int) (document jsontext.Value, readable string, damaged []string) {
	var items collection
	var decoded []*Chat
	text := func() string {
		return strings.Repeat([]string{"hello ", "Привет <&> ", "\u2028\n\"\\", "😀"}[random.IntN(4)], 1+random.IntN(400))
	}
	for i := range chats {
		id := []string{strconv.Itoa(random.IntN(1000) + 1000*i), fmt.Sprintf("chat %d/ü", i), fmt.Sprintf("%08x-0000", i)}[random.IntN(3)]
		var chat object
		set := func(name string, value any) { chat.Set(name, must(jsonx.Marshal(value))) }
		if random.IntN(8) == 0 {
			items.Set(id, []jsontext.Value{jsontext.Value(`null`), jsontext.Value(`7`), jsontext.Value(`{"id":"x","messages":[1]}`), jsontext.Value(`{"name":5,"note":"\ud83d"}`)}[random.IntN(4)])
		} else {
			messages, active := []object{}, map[string]string{"nowhere": "gone"}
			for n := range random.IntN(120) {
				var message object
				message.Set("id", must(jsonx.Marshal(fmt.Sprint(id, "-", n))))
				parent := jsontext.Value("null")
				if n > 0 {
					from := max(0, n-1-random.IntN(3))
					parent = must(jsonx.Marshal(fmt.Sprint(id, "-", from)))
					active[fmt.Sprint(id, "-", from)] = fmt.Sprint(id, "-", n)
				}
				message.Set("parent_id", parent)
				message.Set("role", must(jsonx.Marshal([]string{"user", "character", "narrator"}[random.IntN(3)])))
				message.Set("content", must(jsonx.Marshal(text())))
				message.Set("created_at", must(jsonx.Marshal(random.Float64()*1e13)))
				if random.IntN(3) == 0 {
					message.Set("later", jsontext.Value(`{"b":[1.50],"a":null}`))
				}
				messages = append(messages, message)
			}
			set("id", id)
			set("messages", messages)
			if len(messages) > 0 {
				set("root_id", id+"-0")
			}
			set("active_child", active)
			set("name", text())
			if random.IntN(2) == 0 {
				set("draft", text())
				set("editing_message_id", id+"-1")
				set("editing_draft", text())
			}
			if random.IntN(2) == 0 {
				chat.Set("from_the_future", jsontext.Value(`{"x":[1,{"y":1e400}]}`))
				chat.Set("tts_provider", jsontext.Value(`null`))
			}
			items.Set(id, must(jsonx.Marshal(chat)))
		}
		raw, _ := items.Get(id)
		if chat, err := decodeChat(raw); err != nil {
			damaged = append(damaged, id)
		} else {
			decoded = append(decoded, chat)
		}
	}
	return must(encodeItems(items)), string(must(jsonx.MarshalIndent(decoded))), damaged
}

func storeOf(d *Data) store.Store {
	s, _ := stores.Load(d.vault)
	return s.(store.Store)
}

func reopen(d *Data) *Data {
	v := must(vault.Open(storeOf(d), vault.NativeKDF))
	stores.Store(v, storeOf(d))
	return New(v)
}

func TestMigrateRandomChats(t *testing.T) {
	for seed := range uint64(8) {
		random := rand.New(rand.NewPCG(seed, 1))
		document, want, wantDamaged := oldChats(random, 1+random.IntN(12))
		d := newData(t)
		d.seed(OldChatsKey, string(document))
		if seed%2 == 0 {
			if err := d.vault.Enable("secret"); err != nil {
				t.Fatal(err)
			}
			d = reopen(d)
			if _, _, err := d.ChatList(); !errors.Is(err, vault.ErrLocked) {
				t.Fatal(err)
			}
			if err := d.vault.Unlock("secret"); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 { // converting, and reading it again
			list, damaged, err := d.ChatList()
			if err != nil || !slices.Equal(damaged, wantDamaged) {
				t.Fatalf("seed %d: %v, want %v, %v", seed, damaged, wantDamaged, err)
			}
			chats, damaged, err := d.Chats()
			if got := string(must(jsonx.MarshalIndent(chats))); got != want || !slices.Equal(damaged, wantDamaged) || err != nil {
				t.Fatalf("seed %d: damaged %v, %v, chats differ: %s", seed, damaged, err, difference(got, want))
			}
			for i, chat := range chats {
				if got, want := string(must(jsonx.Marshal(list[i]))), string(must(jsonx.Marshal(chat.Summary()))); got != want {
					t.Fatalf("seed %d: summary %s, want %s", seed, got, want)
				}
			}
			if must(d.vault.Get(OldChatsKey, new(jsontext.Value))) {
				t.Fatal("old document left")
			}
			// An encrypted one needs the passphrase again otherwise.
			for _, key := range must(d.vault.Keys()) {
				d.vault.Replace(key, func(any) any { return nil })
			}
		}
	}
}

// Whatever is done to a chat, reading it from the store has to give the same.
func TestRandomChanges(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	d := newData(t)
	chat := must(d.CreateChat("c", "Talk", ""))
	other := must(d.CreateChat("c", "Other", ""))
	for step := range 150 {
		text := strings.Repeat("word ", random.IntN(800))
		message := func() string { return chat.Messages[random.IntN(len(chat.Messages))].ID }
		change := func(d *Data) (err error) {
			next := chat
			switch action := random.IntN(20); {
			case len(chat.Messages) < 3 || action < 7:
				next, _, err = d.AddMessage(chat.ID, RoleUser, text)
			case action < 9:
				next, _, err = d.AddReply(chat.ID, message(), RoleCharacter, text)
			case action < 12:
				next, err = d.SetMessage(chat.ID, message(), text)
			case action < 14:
				next, err = d.SwitchBranch(chat.ID, message())
			case action < 17:
				next, err = d.DeleteMessage(chat.ID, message())
			default:
				next, err = d.UpdateChat(chat.ID, must(jsonx.Marshal(map[string]string{"draft": text})))
			}
			if err == nil {
				chat = next
			}
			return err
		}
		var err error
		if step%5 == 0 {
			err = d.Batch(func(d *Data) error { return errors.Join(change(d), change(d)) })
		} else {
			err = change(d)
		}
		if err != nil {
			t.Fatal(step, err)
		}
		fresh := reopen(d)
		if got, want := string(must(jsonx.Marshal(must(fresh.Chat(chat.ID))))), string(must(jsonx.Marshal(chat))); got != want {
			t.Fatalf("step %d: got %.300s\nwant %.300s", step, got, want)
		}
		list, _, err := fresh.ChatList()
		if err != nil || len(list) != 2 || string(must(jsonx.Marshal(list[0]))) != string(must(jsonx.Marshal(chat.Summary()))) || list[1].ID != other.ID {
			t.Fatalf("step %d: wrong list, %v", step, err)
		}
		opened, _, err := fresh.openStored(chat.ID, false)
		if parts := must(d.partKeys(chat.ID)); err != nil || len(parts) != len(opened.parts) {
			t.Fatalf("step %d: %d parts stored, %d used, %v", step, len(parts), len(opened.parts), err)
		}
	}
	if len(must(d.partKeys(chat.ID))) < 3 {
		t.Error("too few parts for this test")
	}
	if err := d.DeleteChat(chat.ID); err != nil {
		t.Fatal(err)
	}
	if keys := must(d.chatKeys()); !slices.Equal(keys, []string{headKey(other.ID)}) {
		t.Errorf("left: %v", keys)
	}
}

// Adding a message must not rewrite the older ones.
func TestLongChatsAreSavedInParts(t *testing.T) {
	d := newData(t)
	chat := must(d.CreateChat("c", "Talk", ""))
	for range 300 {
		say(d, chat, RoleUser, strings.Repeat("word ", 100))
	}
	before := map[string]string{}
	for _, key := range must(d.chatKeys()) {
		if before[key] = d.stored(key); len(before[key]) > maxHead+4096 {
			t.Errorf("%d bytes in one document", len(before[key]))
		}
	}
	say(d, chat, RoleUser, "last")
	for key, stored := range before {
		if key != headKey(chat.ID) && d.stored(key) != stored {
			t.Error("part changed")
		}
	}
}

// An older version of the app in another browser tab finds no chats after they
// have been converted, and writes a new document with its own.
func TestOldVersionWritesAgain(t *testing.T) {
	d := newData(t)
	message := func(id, parent, content string) string {
		return fmt.Sprintf(`{"id":%q,"parent_id":%s,"role":"user","content":%q}`, id, parent, content)
	}
	chat := func(id string, messages ...string) string {
		return fmt.Sprintf(`%q:{"id":%q,"name":%q,"messages":[%s],"root_id":"1","active_child":{"1":"2"}}`, id, id, id, strings.Join(messages, ","))
	}
	first, second := message("1", "null", "one"), message("2", `"1"`, "two")
	broken := `"broken":{"id":"broken","messages":7}`
	d.seed(OldChatsKey, "{"+strings.Join([]string{chat("same", first, second), chat("shorter", first, second), chat("longer", first), chat("edited", first, second), broken}, ",")+"}")
	if list, _, err := d.ChatList(); err != nil || len(list) != 4 {
		t.Fatal(list, err)
	}
	again := "{" + strings.Join([]string{chat("same", first, second), chat("shorter", first), chat("longer", first, second), chat("edited", first, message("2", `"1"`, "changed")), chat("new", first), broken}, ",") + "}"
	for range 2 {
		d.seed(OldChatsKey, again)
		got := map[string]int{}
		chats, damaged, err := d.Chats()
		if err != nil || !slices.Equal(damaged, []string{"broken"}) {
			t.Fatal(damaged, err)
		}
		for _, chat := range chats {
			got[chat.Name+":"+contents(chat.ActivePath())]++
		}
		again = "{}"
		if want := map[string]int{"same:one,two": 1, "shorter:one,two": 1, "longer:one,two": 1, "edited:one,two": 1, "edited:one,changed": 1, "new:one": 1}; !maps.Equal(got, want) {
			t.Errorf("got %v", got)
		}
	}
	if err := d.DeleteAllChats(); err != nil || len(must(d.vault.Keys())) != 0 {
		t.Error(err, must(d.vault.Keys()))
	}
}

// hooked runs something just before a write, like another browser tab would.
type hooked struct {
	store.Store
	before func()
}

func (h *hooked) Write(batch store.Batch) error {
	if f := h.before; f != nil {
		h.before = nil
		f()
	}
	for key, want := range batch.Expect { // as in a transaction
		if got := must(h.Store.Get(key)); string(got) != string(want) {
			return store.ErrChanged
		}
	}
	return h.Store.Write(batch)
}

func TestTwoTabs(t *testing.T) {
	first := newData(t)
	h := &hooked{Store: storeOf(first)}
	second := New(must(vault.Open(h, vault.NativeKDF)))

	chat := must(first.CreateChat("c", "Talk", ""))
	h.before = func() { say(first, chat, RoleUser, "from the first") }
	say(second, chat, RoleUser, "from the second")
	expectPath(t, first, chat.ID, "from the first,from the second")

	first.seed(OldChatsKey, `{"old":{"id":"old","messages":[]}}`)
	h.before = func() { first.ChatList() } // both convert them
	if list, _, err := second.ChatList(); err != nil || len(list) != 2 {
		t.Error(len(list), err)
	}

	h.before = func() { must(first.UpdateChat("old", jsontext.Value(`{"name":"x"}`))) }
	if err := second.DeleteChat("old"); err != nil {
		t.Error(err)
	}
	if _, err := first.Chat("old"); !errors.Is(err, ErrChatNotFound) {
		t.Error(err)
	}

	var wg sync.WaitGroup
	for _, d := range []*Data{first, second} {
		wg.Go(func() {
			for i := range 20 {
				d.Chat(chat.ID)
				d.UpdateChat("nothing", nil)
				d.ChatList()
				if d == first {
					say(d, chat, RoleUser, strings.Repeat("x", 100*i))
				}
			}
		})
	}
	wg.Wait()
	if got := must(second.Chat(chat.ID)); len(got.Messages) != 22 {
		t.Error(len(got.Messages))
	}
}

func TestEncryptingChats(t *testing.T) {
	d := newData(t)
	document, want, _ := oldChats(rand.New(rand.NewPCG(9, 9)), 8)
	d.seed(OldChatsKey, string(document))
	check := func(when string) {
		t.Helper()
		if got := string(must(jsonx.MarshalIndent(readable(d)))); got != want {
			t.Error("chats differ", when, difference(got, want))
		}
	}
	plain := func() (n int) {
		for _, key := range must(d.vault.Keys()) {
			if strings.Contains(string(must(storeOf(d).Get(key))), `"content"`) {
				n++
			}
		}
		return n
	}
	check("at first")
	if err := d.vault.Enable("one"); err != nil {
		t.Fatal(err)
	}
	check("when encrypted")
	if plain() != 0 {
		t.Error("stored as plain text")
	}
	if err := d.vault.ChangePassphrase("one", "two"); err != nil {
		t.Fatal(err)
	}
	d = reopen(d)
	if _, _, err := d.Chats(); !errors.Is(err, vault.ErrLocked) {
		t.Error(err)
	}
	if err := d.vault.Unlock("two"); err != nil {
		t.Fatal(err)
	}
	check("with another passphrase")
	if err := d.vault.Disable("two"); err != nil {
		t.Fatal(err)
	}
	check("when decrypted")
	if plain() == 0 {
		t.Error("nothing decrypted")
	}
	if err := d.vault.Erase(); err != nil || len(must(d.vault.Keys())) != 0 {
		t.Error(err, must(d.vault.Keys()))
	}
	if chats, _, err := d.Chats(); err != nil || len(chats) != 0 {
		t.Error(len(chats), err)
	}
}

func TestUnreadableDocuments(t *testing.T) {
	d := newData(t)
	good, missing, broken := must(d.CreateChat("c", "Good", "")), must(d.CreateChat("c", "Missing", "")), must(d.CreateChat("c", "Broken", ""))
	for range 100 {
		say(d, missing, RoleUser, strings.Repeat("word ", 100))
	}
	if err := d.vault.Delete(must(d.partKeys(missing.ID))[0]); err != nil {
		t.Fatal(err)
	}
	d.seed(headKey(broken.ID), `[]`)
	d = reopen(d)
	if _, err := d.Chat(missing.ID); err == nil || errors.Is(err, ErrChatNotFound) {
		t.Error(err)
	}
	if _, _, err := d.AddMessage(missing.ID, RoleUser, "x"); err == nil {
		t.Error("changed a chat with missing messages")
	}
	if chats, damaged, err := d.Chats(); err != nil || len(chats) != 1 || chats[0].ID != good.ID || len(damaged) != 2 {
		t.Error(len(chats), damaged, err)
	}
	if result, err := d.RestoreChat(missing, true); result != Updated || err != nil {
		t.Error(result, err)
	}
	expectPath(t, d, missing.ID, "")
}

func TestOnlySomeChatsStayOpen(t *testing.T) {
	d := newData(t)
	for i := range openChats + 3 {
		chat := must(d.CreateChat("c", strconv.Itoa(i), ""))
		say(d, chat, RoleUser, "x")
	}
	open := 0
	for _, key := range must(d.chatKeys()) {
		if _, ok := must(d.document(key)).value.(*openChat); ok {
			open++
		}
	}
	if open != openChats {
		t.Errorf("%d chats kept", open)
	}
}

func readable(d *Data) []*Chat {
	chats, _, err := d.Chats()
	return must(chats, err)
}

// difference shows where two texts start to differ.
func difference(got, want string) string {
	at := 0
	for at < min(len(got), len(want)) && got[at] == want[at] {
		at++
	}
	from := max(0, at-100)
	return fmt.Sprintf("got %q, want %q", got[from:min(len(got), at+100)], want[from:min(len(want), at+100)])
}

// browserLike keeps values instead of text, as IndexedDB does.
type browserLike map[string]any

func (b browserLike) Get(key string) ([]byte, error) {
	if value, ok := b[key]; ok {
		return json.Marshal(value)
	}
	return nil, nil
}

func (b browserLike) Keys() ([]string, error) { return slices.Collect(maps.Keys(b)), nil }

func (b browserLike) Write(batch store.Batch) error {
	for key, text := range batch.Put {
		var value any
		if err := json.Unmarshal(text, &value); err != nil {
			return err
		}
		b[key] = value
	}
	for _, key := range batch.Delete {
		delete(b, key)
	}
	return nil
}

func TestChatsInBrowsers(t *testing.T) {
	for _, passphrase := range []string{"", "secret"} {
		s := browserLike{OldChatsKey: map[string]any{
			"7": map[string]any{"id": "7", "name": "Seven", "messages": []any{map[string]any{"id": "1", "content": "<é>"}, map[string]any{"id": "2", "parent_id": "1", "content": "two"}}, "root_id": "1", "active_child": map[string]any{"1": "2"}},
			"8": map[string]any{"messages": 1},
		}}
		d := New(must(vault.Open(s, vault.NativeKDF)))
		if passphrase != "" {
			if err := d.vault.Enable(passphrase); err != nil {
				t.Fatal(err)
			}
		}
		for range 100 {
			if _, _, err := d.AddMessage("7", RoleUser, strings.Repeat("word ", 100)); err != nil {
				t.Fatal(err)
			}
		}
		fresh := New(must(vault.Open(s, vault.NativeKDF)))
		if passphrase != "" {
			if err := fresh.vault.Unlock(passphrase); err != nil {
				t.Fatal(err)
			}
		}
		list, damaged, err := fresh.ChatList()
		if err != nil || len(list) != 1 || list[0].Messages != 102 || list[0].Shown != 102 || list[0].Name != "Seven" || !slices.Equal(damaged, []string{"8"}) {
			t.Fatal(list, damaged, err)
		}
		chat := must(fresh.Chat("7"))
		if path := chat.ActivePath(); len(path) != 102 || path[0].Content != "<é>" || len(must(fresh.partKeys("7"))) < 2 {
			t.Error(len(path))
		}
	}
}
