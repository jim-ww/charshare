package tui

import (
	"errors"
	"image"
	"image/png"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"charshare/core/api"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/tui/ui"
)

func content(messages []data.Message) string {
	var out []string
	for _, message := range messages {
		out = append(out, message.Content)
	}
	return strings.Join(out, "|")
}

// What is shown before saving has to be what is saved then.
func TestShownLikeSaved(t *testing.T) {
	a := &App{conversations: map[string]*conversation{}, list: map[string]*data.ChatSummary{}}
	prepare(t, "", func(s *api.Services) {
		random := rand.New(rand.NewPCG(1, 2))
		check := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		for range 30 {
			chat, err := s.Data.CreateChat("character", "Chat", "")
			check(err)
			shown := *chat
			for step := range 40 {
				text := string(rune('A' + step))
				id, parent := "", ""
				if len(shown.Messages) > 0 {
					id = shown.Messages[random.IntN(len(shown.Messages))].ID
				}
				var saved *data.Chat
				switch action := random.IntN(6); {
				case action <= 2 || id == "":
					if action > 0 {
						parent = id
					}
					var added data.Message
					saved, added, err = s.Data.AddReply(chat.ID, parent, data.RoleUser, text)
					addMessage(&shown, parent, unsavedPrefix, data.RoleUser, text)
					renameMessage(&shown, unsavedPrefix, added.ID)
				case action == 3:
					saved, err = s.Data.SwitchBranch(chat.ID, id)
					switchBranch(&shown, id)
				case action == 4:
					saved, err = s.Data.SetMessage(chat.ID, id, text)
					setMessage(&shown, id, text)
				default:
					saved, err = s.Data.DeleteMessage(chat.ID, id)
					deleteMessage(&shown, id)
				}
				check(err)
				if got, want := content(shown.ActivePath()), content(saved.ActivePath()); got != want {
					t.Fatalf("shows %q, saved %q", got, want)
				}
				a.changed(&shown)
				if got, want := content(a.conversation(&shown).path), content(saved.ActivePath()); got != want {
					t.Fatalf("shows %q, saved %q", got, want)
				}
				if got, want := a.list[chat.ID], saved.Summary(); got.Messages != want.Messages || got.Shown != want.Shown {
					t.Fatalf("lists %+v, saved %+v", got, want)
				}
				for _, message := range shown.Messages {
					versions := len(a.conversation(&shown).versions[message.ParentID])
					if want := len(saved.Siblings(message.ID)); max(versions, 1) != want {
						t.Fatalf("%d versions instead of %d", versions, want)
					}
				}
				if shown.RootID != saved.RootID || !maps.Equal(shown.ActiveChild, saved.ActiveChild) || content(shown.Messages) != content(saved.Messages) {
					t.Fatalf("shows %+v, saved %+v", shown, *saved)
				}
			}
		}
	})
}

// startChatting returns an app with an open chat and its ID.
func startChatting(t *testing.T) (*fixture, *fakeAI, string) {
	t.Helper()
	server := newFakeAI(t)
	var id string
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		own := addCharacter(t, s, "Aria")
		chat, err := s.Data.CreateChat(own.ID, "Aria", "")
		if err != nil {
			t.Fatal(err)
		}
		id = chat.ID
		s.Data.AddMessage(id, data.RoleCharacter, "Hi")
		s.Data.AddMessage(id, data.RoleUser, "Hello")
		s.Data.AddMessage(id, data.RoleCharacter, "Bye")
	})
	f := start(t, nil)
	f.visit(route{page: "chats", id: id})
	f.see("Bye")
	return f, server, id
}

func TestSlowDisk(t *testing.T) {
	f, _, id := startChatting(t)
	shows := func(want string) {
		t.Helper()
		var got string
		f.do(func() { got = content(f.conversation(f.chats[id]).path) })
		if got != want {
			t.Errorf("shows %q instead of %q", got, want)
		}
	}
	hold := make(chan struct{})
	f.disk.set(hold, nil)
	f.tap(f.shown(0) + "/edit")
	f.fill(editID, "Goodbye")
	f.press("chat/edit/save")
	shows("Hi|Hello|Goodbye")
	f.tap(f.shown(1) + "/delete")
	f.press("confirm/yes")
	shows("Hi|Goodbye")
	f.enter(composerID, "Wait")
	shows("Hi|Goodbye|Wait|")
	f.see(m("chat_bubble_replying"))
	f.fill(composerID, "More")
	close(hold)
	f.see("Answer 1.")
	f.until(func() bool { return len(f.savingChats) == 0 && len(f.generating) == 0 })
	shows("Hi|Goodbye|Wait|Answer 1.")
	f.do(func() {
		for _, message := range f.chats[id].Messages {
			if isUnsaved(message.ID) {
				t.Errorf("%q has no ID", message.Content)
			}
		}
	})

	// Quitting waits.
	hold = make(chan struct{})
	f.disk.set(hold, nil)
	f.tap(f.shown(0) + "/delete")
	f.press("confirm/yes")
	f.App.Do(f.App.Quit)
	close(hold)
	f.quit()
	if f.result != nil {
		t.Error(f.result)
	}
	f = start(t, nil)
	f.until(func() bool { return f.chats[id] != nil })
	f.do(func() {
		if chat := f.chats[id]; content(chat.ActivePath()) != "Hi|Goodbye|Wait" || chat.Draft != "More" {
			t.Errorf("saved %q and %q", content(chat.ActivePath()), chat.Draft)
		}
	})
}

func TestBrokenDisk(t *testing.T) {
	f, _, id := startChatting(t)
	path := func() string { return content(f.conversation(f.chats[id]).path) }
	failure := errors.New("disk full")
	f.disk.set(nil, failure)
	f.tap(f.shown(0) + "/delete")
	f.press("confirm/yes")
	f.noticed("disk full")
	f.until(func() bool { return path() == "Hi|Hello|Bye" })

	// The text of a message that isn't in the chat comes back.
	f.enter(composerID, "Wait")
	f.until(func() bool { return len(f.generating) == 0 && path() == "Hi|Hello|Bye" && f.list[id].Draft == "Wait" })

	f.fill(composerID, "Draft")
	f.until(func() bool {
		return slices.ContainsFunc(f.notices, func(n *notice) bool { return strings.Contains(n.text, "disk full") })
	})
	f.do(func() { f.deleteChat("other"); f.refreshChat(id) })
	f.until(func() bool { return len(f.savingChats) == 0 })
	f.do(func() {
		if draft := f.list[id].Draft; draft != "Draft" {
			t.Errorf("the draft is %q", draft)
		}
	})
	f.quit()
	if !errors.Is(f.result, failure) {
		t.Errorf("quit with %v", f.result)
	}
}

// shown returns the ID prefix of the buttons of the nth last message.
func (f *fixture) shown(n int) (id string) {
	f.do(func() {
		path := f.conversation(f.chats[f.route().id]).path
		id = "chat/message/" + path[len(path)-1-n].ID
	})
	return id
}

func TestPictureOrder(t *testing.T) {
	p := pictures{byURL: map[string]*picture{}, loading: parallelImages}
	var loaded []string
	for i := range maxWaiting + 1 {
		entry := &picture{used: i, address: itoa(i)}
		entry.load = func() { loaded = append(loaded, entry.address) }
		p.byURL[entry.address], p.waiting = entry, append(p.waiting, entry)
	}
	p.waiting[150].used = 1000
	p.loading -= 3
	p.next()
	if want := []string{"150", "200", "199"}; !slices.Equal(loaded, want) {
		t.Errorf("loaded %v", loaded)
	}
	if p.byURL["10"] != nil || p.byURL["190"] == nil || len(p.waiting) != maxWaiting/2-3 {
		t.Errorf("%d are still waiting", len(p.waiting))
	}
}

// The height of a message has to be the same whether it's drawn or not.
func TestMessageHeight(t *testing.T) {
	f, _, id := startChatting(t)
	parts := []string{"She *looks* up. ", "(quietly) ", "\n", "\n\n", "**", "*", "’quoted’ — ", "日本語", "[a](https://image.example/a.png)", "word", " ", "{{user}} ", "\t"}
	f.do(func() {
		chat, character := f.chats[id], f.character(f.chats[id].CharacterID)
		for i := range 3000 {
			message := &data.Message{ID: "x", ParentID: data.Ref(chat.RootID), CreatedAt: now(), Role: data.RoleUser}
			if i%2 == 0 {
				message.Role = data.RoleCharacter
			}
			if i%3 == 0 {
				message.CreatedAt = 1e12
			}
			for range rand.IntN(40) {
				message.Content += parts[rand.IntN(len(parts))]
			}
			in := bubbleContext{chat: chat, character: character, userName: strings.Repeat("name ", 1+rand.IntN(8))}
			width := 20 + rand.IntN(100)
			bubble := bubbleHeight(messageText(message, in.userName, false), bubbleWidth(width))
			height := f.messageHeight(message, in, width, bubble, headerKey{user: message.Role == data.RoleUser}, map[headerKey]int{})
			c := &ui.Column{UI: f.UI, W: width}
			f.drawMessage(c, message, in)
			if c.Y != height {
				t.Fatalf("%q in %d: %d instead of %d", message.Content, width, height, c.Y)
			}
		}
	})
}

// Keys pressed while a chat is read are meant for it.
func TestTypeWhileOpening(t *testing.T) {
	f, _, id := startChatting(t)
	f.visit(route{page: "characters"})
	f.until(func() bool { return len(f.chats) == 0 })
	before := f.text()
	hold := make(chan struct{})
	f.do(func() {
		f.changes.add(func() { <-hold })
		f.App.visit(route{page: "chats", id: id})
	})
	f.write("Hel")
	if f.do(func() {}); f.text() != before {
		t.Errorf("the screen changed:\n%s", f.text())
	}
	f.see(m("core_loading")) // it takes too long
	f.write("lo")
	close(hold)
	f.until(func() bool { return f.chats[id] != nil && f.chats[id].Draft == "Hello" })
	f.see("Bye")
	f.see("Hello")
}

func TestDamagedChat(t *testing.T) {
	f, _, id := startChatting(t)
	f.visit(route{page: "characters"})
	f.until(func() bool { return len(f.chats) == 0 })
	broken := errors.New("bad sector")
	f.disk.setRead(broken)
	f.do(func() { f.Services.Data = data.New(f.Vault) }) // without what it remembers
	f.visit(route{page: "chats", id: id})
	f.see("bad sector")
	f.visit(route{page: "characters"})
	f.do(func() {
		if f.list[id] == nil {
			t.Error("the chat is gone")
		}
	})
	f.visit(route{page: "chats", id: id})
	f.see("bad sector")
	f.disk.setRead(nil)
	f.tap("chat/retry")
	f.see("Bye")
}

func TestKeptChats(t *testing.T) {
	f, server, id := startChatting(t)
	server.mu.Lock()
	server.hold = make(chan struct{})
	server.mu.Unlock()
	f.enter(composerID, "Wait")
	f.see("Answer")
	f.visit(route{page: "characters"})
	f.do(func() {
		if f.chats[id] == nil {
			t.Error("forgot a chat that gets an answer")
		}
	})
	close(server.hold)
	f.until(func() bool { return len(f.generating) == 0 && len(f.savingChats) == 0 })
	f.do(func() {
		if got := f.list[id]; got.Shown != 5 {
			t.Errorf("lists %d messages", got.Shown)
		}
		f.App.visit(route{page: "chats"})
		if len(f.chats) > 0 {
			t.Error("kept a chat that isn't open")
		}
		f.updateChat(id, map[string]any{"name": "Renamed"})
		if f.list[id].Name != "Renamed" {
			t.Error("the new name doesn't show")
		}
	})
	f.until(func() bool { return len(f.savingChats) == 0 })
	f.do(func() {
		if got := f.list[id]; got.Name != "Renamed" || got.Shown != 5 {
			t.Errorf("lists %+v", got)
		}
	})
	f.visit(route{page: "chats", id: id})
	f.see("Answer 1.")
}

// Chats of older versions are converted when the app starts.
func TestOldChats(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		prepare(t, network.Offline, func(s *api.Services) {
			own := addCharacter(t, s, "Aria")
			if err := s.Vault.Set(data.OldChatsKey, map[string]any{"old": benchChat("old", own.ID, 60)}); err != nil {
				t.Fatal(err)
			}
			if encrypted {
				if err := s.Vault.Enable("secret words"); err != nil {
					t.Fatal(err)
				}
			}
		})
		for range 2 {
			f := start(t, nil)
			if encrypted {
				f.enter("unlock/passphrase", "secret words")
				f.until(func() bool { return f.phase == ready })
			}
			f.visit(route{page: "chats", id: "old"})
			f.see("59 She glances over")
			f.do(func() {
				keys, err := f.Vault.Keys()
				if err != nil || slices.Contains(keys, data.OldChatsKey) || f.list["old"].Shown != 60 {
					t.Errorf("%v, %v, %+v", keys, err, f.list["old"])
				}
			})
			f.quit()
		}
	}
}

func TestImageConnections(t *testing.T) {
	var connections atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		png.Encode(w, image.NewGray(image.Rect(0, 0, 2, 2)))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	prepare(t, network.Download, nil)
	f := start(t, nil)
	for i := range 20 {
		f.until(func() bool { return f.pictures.get(server.URL+"/"+itoa(i)).Picture != nil })
	}
	if n := connections.Load(); n > 2 {
		t.Errorf("made %d connections for 20 images", n)
	}
}

// TestExportWhileSaving exports a chat with a change that isn't saved yet.
func TestExportWhileSaving(t *testing.T) {
	f, _, id := startChatting(t)
	path := filepath.Join(t.TempDir(), "chat.json")
	hold := make(chan struct{})
	f.do(func() {
		f.changes.add(func() { <-hold })
		f.updateChat(id, map[string]any{"name": "New talk"})
		f.saveFile("chat.json", func() ([]byte, error) {
			out, err := f.Data.ExportChat(id)
			return []byte(out), err
		}, nil).ordered = true
	})
	f.enter("file/path", path)
	time.AfterFunc(50*time.Millisecond, func() { close(hold) })
	f.quit() // which waits for both
	if content, err := os.ReadFile(path); err != nil || !strings.Contains(string(content), "New talk") {
		t.Errorf("exported %.200q, %v", content, err)
	}
}
