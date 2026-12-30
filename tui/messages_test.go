package tui

import (
	"errors"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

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
	a := &App{conversations: map[string]*conversation{}}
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
	f.until(func() bool { return len(f.generating) == 0 && path() == "Hi|Hello|Bye" && f.chats[id].Draft == "Wait" })

	f.fill(composerID, "Draft")
	f.until(func() bool {
		return slices.ContainsFunc(f.notices, func(n *notice) bool { return strings.Contains(n.text, "disk full") })
	})
	f.do(func() { f.deleteChat("other"); f.refreshChat(id) })
	f.until(func() bool { return len(f.savingChats) == 0 })
	f.do(func() {
		if draft := f.chats[id].Draft; draft != "Draft" {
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
