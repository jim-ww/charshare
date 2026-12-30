package tui

import (
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"

	"charshare/core/api"
	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/network"
	"charshare/core/nostr/nostrtest"
	"charshare/core/share"
	"charshare/core/social"
)

func TestFirstStart(t *testing.T) {
	prepare(t, "", nil)
	relay := &nostrtest.Relay{}
	f := start(t, nostrtest.Network{testRelay: relay})
	f.see(m("tui_network_heading"))
	f.do(func() {
		if f.policy.Allow(network.Read) == nil {
			t.Error("not offline before the user chose")
		}
	})
	f.click(m("tui_network_continue"))
	f.see(m("tui_network_heading")) // as nothing is chosen
	f.see(m("tui_key_choose"))
	f.unsee("t " + m("tui_key_tags"))
	f.click("Browse characters, comments") // the text about it
	f.see("(●) " + m("tui_network_download"))
	f.do(func() {
		if f.policy.Allow(network.Read) == nil {
			t.Error("goes online before the user continues")
		}
	})
	f.click(m("tui_network_continue"))
	f.unsee(m("tui_network_heading"))
	f.quit()

	f = start(t, nil)
	f.do(func() {
		if f.network.Mode != network.Download || f.policy.Allow(network.Read) != nil || f.policy.Allow(network.Publish) == nil {
			t.Errorf("got %+v", f.network)
		}
		if len(f.dialogs) > 0 {
			t.Error("asks again")
		}
	})
}

func (f *fixture) messages() (out string) {
	f.do(func() {
		var texts []string
		if chat := f.chats[f.route().id]; chat != nil {
			for _, message := range chat.ActivePath() {
				texts = append(texts, message.Content)
			}
		}
		out = strings.Join(texts, "|")
	})
	return out
}

func (f *fixture) expect(messages string) {
	f.t.Helper()
	f.until(func() bool { return len(f.generating) == 0 })
	got := f.messages()
	for deadline := time.Now().Add(patience); got != messages && time.Now().Before(deadline); got = f.messages() {
		time.Sleep(5 * time.Millisecond)
	}
	if got != messages {
		f.t.Fatalf("the chat has %q instead of %q", got, messages)
	}
}

// last returns the ID of the last message, for its buttons.
func (f *fixture) message(fromEnd int) (id string) {
	f.do(func() {
		path := f.chats[f.route().id].ActivePath()
		id = "chat/message/" + path[len(path)-1-fromEnd].ID
	})
	return id
}

func TestChat(t *testing.T) {
	var id string
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		id = addCharacter(t, s, "Aria").ID
	})
	f := start(t, nil)
	f.visit(route{page: "character", id: id})
	f.click(m("char_detail_start_new_chat"))
	f.see("I'm Aria.")
	const greeting = "Hi {{user}}, I'm Aria."
	f.enter(composerID, "Hello")
	f.see("Answer 1.")
	f.expect(greeting + "|Hello|Answer 1.")
	if !strings.Contains(server.prompts[0], "Blunt, secretly caring.") {
		t.Errorf("the AI doesn't know the character: %s", server.prompts[0])
	}

	f.tap(f.message(0) + "/again")
	f.see("Answer 2.")
	f.see("2/2")
	f.expect(greeting + "|Hello|Answer 2.")
	f.tap(f.message(0) + "/previous")
	f.see("1/2")
	f.expect(greeting + "|Hello|Answer 1.")

	// Edit an answer, and cancel another time.
	f.tap(f.message(0) + "/edit")
	f.fill(editID, "Changed")
	f.press("chat/edit/save")
	f.unsee("Answer 1.")
	f.expect(greeting + "|Hello|Changed")
	f.tap(f.message(0) + "/edit")
	f.fill(editID, "Nothing")
	f.press("chat/edit/cancel")
	f.see("Changed")
	f.expect(greeting + "|Hello|Changed")

	// Edit the user's message, which gets a new answer.
	f.tap(f.message(1) + "/edit")
	f.fill(editID, "Good evening")
	f.press("chat/edit/send")
	f.see("Answer 3.")
	f.expect(greeting + "|Good evening|Answer 3.")
	f.tap(f.message(0) + "/delete")
	f.press("confirm/yes")
	f.unsee("Answer 3.")
	f.expect(greeting + "|Good evening")

	// What was typed survives a restart.
	f.fill(composerID, "Unfinished")
	var chat string
	f.do(func() { chat = f.route().id })
	f.quit()
	f = start(t, nil)
	f.visit(route{page: "chats", id: chat})
	f.see("Good evening")
	f.see("Unfinished")
}

func TestFailedReply(t *testing.T) {
	var id string
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		own := addCharacter(t, s, "Aria")
		chat, err := s.Data.CreateChat(own.ID, "Aria", "")
		if err != nil {
			t.Fatal(err)
		}
		id = chat.ID
	})
	const greeting = "Hi {{user}}, I'm Aria."
	f := start(t, nil)
	f.visit(route{page: "chats", id: id})
	f.see("I'm Aria.")
	server.fail(http.StatusInternalServerError)
	f.enter(composerID, "Hello")
	f.see("broken")
	f.expect(greeting + "|Hello")
	f.do(func() {
		if draft := f.list[id].Draft; draft != "" {
			t.Errorf("%q is also still being written", draft)
		}
	})
	server.fail(0)
	f.combo("r")
	f.expect(greeting + "|Hello|Answer 2.")
	f.unsee("broken")

	// The old reply stays when another one fails.
	server.fail(http.StatusInternalServerError)
	f.combo("r")
	f.see("broken")
	f.expect(greeting + "|Hello|Answer 2.")
	server.fail(0)
	f.enter(composerID, "") // does nothing
	f.expect(greeting + "|Hello|Answer 2.")
	f.tap("chat/reply")
	f.expect(greeting + "|Hello|Answer 2.|Answer 4.")

	// Text that can't be stored isn't lost.
	f.do(func() { f.save(func() error { return f.Data.DeleteChat(id) }, nil) })
	f.enter(composerID, "Bye")
	f.see(data.ErrChatNotFound.Error())
	f.until(func() bool { return f.list[id].Draft == "Bye" })
}

func TestAIProblems(t *testing.T) {
	var id string
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) {
		chat, err := s.Data.CreateChat(addCharacter(t, s, "Aria").ID, "Aria", "")
		if err != nil {
			t.Fatal(err)
		}
		id = chat.ID
		server.use(t, s)
	})
	f := start(t, nil)
	f.visit(route{page: "chats", id: id})
	f.see("I'm Aria.")
	fails := func(fields map[string]any, status int, key string) {
		t.Helper()
		server.fail(status)
		f.do(func() {
			for name, value := range fields {
				f.setProvider(name, value)
			}
		})
		f.until(func() bool { return f.preferenceEdits == 0 && f.problemIn(id) == nil })
		f.tap("chat/reply")
		f.until(func() bool { return f.problemIn(id) != nil })
		f.do(func() {
			got := f.problemIn(id)
			want, _, _ := strings.Cut(m(key), "{")
			if !strings.HasPrefix(got.text, want) || key != "error_generic" && got.details == "" {
				t.Errorf("%s: got %+v", key, got)
			}
		})
	}
	good := server.URL + "/v1"
	fails(map[string]any{"baseUrl": "http://localhost:1"}, 0, "tui_ai_unreachable")
	fails(map[string]any{"baseUrl": "http://192.0.2.1"}, 0, "tui_ai_blocked")
	fails(map[string]any{"baseUrl": good}, http.StatusUnauthorized, "tui_ai_no_key")
	fails(map[string]any{"apiKey": "x"}, http.StatusUnauthorized, "tui_ai_wrong_key")
	fails(map[string]any{"apiKey": "y"}, http.StatusNotFound, "tui_ai_wrong_address")
	fails(map[string]any{"model": ""}, http.StatusBadRequest, "tui_ai_model_missing")
	fails(map[string]any{"model": "x"}, http.StatusInternalServerError, "error_generic")
	fails(map[string]any{"baseUrl": "http://localhost:1"}, 0, "tui_ai_unreachable")

	f.press("chat/problem/details")
	f.see("localhost:1/chat/completions")
	f.press("chat/problem/settings")
	f.fill("settings/ai/baseUrl", good)
	f.send(tcell.KeyEscape, 0)
	f.send(tcell.KeyEscape, 0)
	f.unsee(m("ai_error_details"))
	f.until(func() bool { return f.menu == nil && f.Focused(composerID) })
	f.enter(composerID, "Hello")
	f.see("Answer")
}

// TestReplyWhileSaving asks for a reply before a change of the settings is
// saved.
func TestReplyWhileSaving(t *testing.T) {
	var id string
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		chat, err := s.Data.CreateChat(addCharacter(t, s, "Aria").ID, "Aria", "")
		if err != nil {
			t.Fatal(err)
		}
		id = chat.ID
	})
	f := start(t, nil)
	f.visit(route{page: "chats", id: id})
	f.see("I'm Aria.")
	f.do(func() { f.setProvider("baseUrl", "http://localhost:1") })
	f.until(func() bool { return f.preferenceEdits == 0 })
	hold := make(chan struct{})
	f.do(func() {
		f.changes.add(func() { <-hold })
		f.setProvider("baseUrl", server.URL+"/v1")
	})
	f.tap("chat/reply")
	time.AfterFunc(50*time.Millisecond, func() { close(hold) })
	f.until(func() bool { return f.generating[id] == nil })
	f.do(func() {
		if p := f.problemIn(id); p != nil {
			t.Errorf("got %+v", p)
		}
	})
	f.see("Answer")
}

func TestStopReply(t *testing.T) {
	var id string
	server := newFakeAI(t)
	server.hold = make(chan struct{})
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		chat, err := s.Data.CreateChat(addCharacter(t, s, "Aria").ID, "Aria", "")
		if err != nil {
			t.Fatal(err)
		}
		id = chat.ID
	})
	f := start(t, nil)
	f.visit(route{page: "chats", id: id})
	f.see("I'm Aria.")
	stopped := func(stop func()) {
		t.Helper()
		f.see(m("tui_key_stop"))
		stop()
		f.until(func() bool { return f.generating[id] == nil })
		f.unsee(m("tui_key_stop"))
	}
	f.enter(composerID, "Hello")
	stopped(func() { f.write("More"); f.combo("s") })
	f.do(func() {
		if draft := f.list[id].Draft; draft != "More" {
			t.Errorf("the draft is %q", draft)
		}
	})
	f.tap("chat/reply")
	stopped(func() { f.do(f.Blur); f.write("s") })
	f.tap("chat/reply")
	stopped(func() { f.do(f.focusChats); f.write("s") })
	f.focus(composerID)
	f.combo("e")
	f.until(func() bool { return f.Focused(editID) })
	f.tap("chat/reply")
	stopped(func() { f.do(func() { f.Handle(tcell.NewEventKey(tcell.KeyRune, "s", tcell.ModAlt), f.App.draw) }) })
	f.do(func() {
		if !f.Focused(editID) {
			t.Error("stopped editing")
		}
	})
}

func TestQuitWhileAnswering(t *testing.T) {
	var id string
	server := newFakeAI(t)
	server.hold = make(chan struct{})
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		id = addCharacter(t, s, "Aria").ID
	})
	f := start(t, nil)
	f.visit(route{page: "character", id: id})
	f.click(m("char_detail_start_new_chat"))
	f.see("I'm Aria.")
	f.enter(composerID, "Hello")
	f.see("Answer")
	var chat string
	f.do(func() { chat = f.route().id })
	f.quit()
	f = start(t, nil)
	f.visit(route{page: "chats", id: chat})
	f.see("Hello")
	if got := f.messages(); !strings.Contains(got, "|Hello|Answer") {
		t.Errorf("got %q", got)
	}
}

func TestCharacterForm(t *testing.T) {
	prepare(t, network.Offline, nil)
	f := start(t, nil)
	f.write("n")
	f.see(m("char_new_heading"))
	f.fill("form/name", "Bob")
	f.fill("form/description", "Builds things.")
	f.visit(route{page: "chats"})
	f.see(m("char_form_unsaved_changes_title"))
	f.press("confirm/no")
	f.see("Builds things.")
	f.press("form/tags")
	f.enter("form/tag/custom", "botanist, Mystery,, slow burn, botanist")
	f.press("form/submit")
	f.unsee(m("char_new_heading"))
	f.see("Bob")
	var id string
	f.do(func() {
		if len(f.own) != 1 || f.own[0].Published || f.own[0].Character.Description != "Builds things." {
			t.Errorf("got %+v", f.own)
		}
		if got := strings.Join(f.own[0].Character.Tags, "|"); got != "botanist|mystery|slow-burn" {
			t.Errorf("got tags %q", got)
		}
		id = f.own[0].ID
	})
	f.noticed(m("char_notice_created", "name", "Bob"))
	f.until(func() bool { return f.Focused("characters/card/" + id) })

	f.visit(route{page: "edit", id: id})
	f.see(m("char_edit_heading"))
	f.fill("form/name", "Robert")
	f.press("form/submit")
	f.unsee(m("char_edit_heading"))
	f.see("Robert")
	f.until(func() bool { return f.route().page == "characters" })
	f.visit(route{page: "character", id: id})
	f.press("character/edit")
	f.fill("form/name", "Bobby")
	f.press("form/submit")
	f.until(func() bool { return f.route() == route{page: "character", id: id} })
	f.see("Bobby")
	f.visit(route{page: "edit", id: id})
	f.fill("form/name", "Robert")
	f.press("form/submit")
	f.until(func() bool { return f.route() == route{page: "character", id: id} })
	f.see("Robert")

	// Export and import it again.
	path := filepath.Join(t.TempDir(), "card.png")
	f.visit(route{page: "character", id: id})
	f.press("character/card")
	f.enter("file/path", path)
	f.see(path)
	f.visit(route{page: "new"})
	f.do(func() { f.page.(*formPage).importFile() })
	f.enter("file/path", path)
	f.see("Builds things.")
	f.see(m("char_import_exists", "name", "Robert"))
	f.press("form/submit")
	f.until(func() bool { return len(f.own) == 2 && f.own[1].Character.Name == "Robert" })
	f.until(func() bool { return f.Focused("characters/card/" + f.own[1].ID) })

	f.visit(route{page: "character", id: id})
	f.press("character/fork")
	f.see(m("tui_edit_fork_heading"))
	f.see(m("tui_edit_fork_note"))
	f.press("form/submit")
	f.until(func() bool { return len(f.own) == 3 && f.Focused("characters/card/"+f.own[2].ID) })
}

// TestPublish has two people on the same relay.
func TestPublish(t *testing.T) {
	relay := &nostrtest.Relay{}
	relays := nostrtest.Network{testRelay: relay}
	var id string
	prepare(t, network.Full, func(s *api.Services) { id = addCharacter(t, s, "Aria").ID })
	f := start(t, relays)
	f.visit(route{page: "character", id: id})
	f.press("character/publish")
	f.press("settings/create") // guests can't
	f.fill("settings/profile/username", "alice")
	f.see("Enter " + m("tui_network_continue"))
	f.send(tcell.KeyEnter, 0)
	f.until(func() bool { return f.Focused("settings/profile/description") })
	f.unsee("Enter " + m("tui_key_choose"))
	f.press("settings/profile/save")
	f.see(m("char_detail_published")) // as that goes on
	f.until(func() bool { return !f.isLocalOnly(id) })
	f.do(func() { id = f.route().id })
	f.quit()

	prepare(t, network.Download, nil)
	f = start(t, relays)
	f.visit(route{page: "characters"})
	f.see("Aria")
	f.press("characters/card/" + id)
	f.see("@alice")
	f.press("character/like")
	f.see(m("account_tab_choice_heading"))
	f.do(func() { f.menu = nil }) // gives up

	f.settings("network")
	f.press("network/" + string(network.Full))
	f.settings("account")
	f.press("settings/create")
	f.fill("settings/profile/username", "bob")
	f.press("settings/profile/save")
	f.see(m("account_tab_synced"))

	f.settings("network")
	f.press("network/" + string(network.Download))
	f.do(func() { f.menu = nil })
	sent := len(relay.Received())
	f.press("character/like")
	f.noticed("download mode blocks publishing")
	f.fill("character/comment", "Nice elf!")
	f.press("character/comment/post")
	f.until(func() bool { return len(f.notices) >= 2 && !f.page.(*characterPage).posting })
	if got := len(relay.Received()); got != sent {
		t.Error("something was sent in download mode")
	}
	f.see("Nice elf!") // is still in the field

	f.settings("network")
	f.press("network/" + string(network.Full))
	f.do(func() { f.menu = nil })
	f.press("character/like")
	f.see(m("char_detail_liked") + " 1")
	f.fill("character/comment", "Nice elf!")
	f.press("character/comment/post")
	f.see("Nice elf!")
	f.until(func() bool { return len(f.page.(*characterPage).comments) == 1 })
	f.do(func() { // as if somebody else had written it
		f.page.(*characterPage).comments[0].Author = strings.Repeat("ab", 32)
		f.toggleBlocked(strings.Repeat("ab", 32))
	})
	f.unsee("Nice elf!")
	f.unsee(m("char_detail_all_comments_hidden"))
	f.see(m("char_detail_comments_blocked_one"))
	f.press("character/blocked-comments")
	f.see("Nice elf!")
	f.settings("comments")
	f.see(m("my_comments_view_character"))
	f.do(func() { f.menu = nil })

	f.press("character/follow")
	f.see(m("char_detail_unfollow_author"))
	f.press("character/save")
	f.see(m("char_detail_unsave"))
	f.settings("network")
	f.press("network/" + string(network.Offline))
	f.do(func() { f.menu = nil })
	f.visit(route{page: "characters"})
	f.see("Aria") // as it's saved
}

// TestDeletePublished takes a character back, and then deletes what is left.
func TestDeletePublished(t *testing.T) {
	relay := &nostrtest.Relay{}
	var id string
	prepare(t, network.Full, func(s *api.Services) { id = addCharacter(t, s, "Aria").ID })
	f := start(t, nostrtest.Network{testRelay: relay})
	f.settings("account")
	f.press("settings/create")
	f.fill("settings/profile/username", "alice")
	f.press("settings/profile/save")
	f.see(m("account_tab_synced"))
	f.do(func() { f.menu = nil })
	f.visit(route{page: "character", id: id})
	f.press("character/publish")
	f.until(func() bool { return !f.isLocalOnly(id) })
	f.focus("character/keep")
	f.see(m("char_detail_keep_published_label"))
	f.press("character/unpublish")
	f.press("confirm/yes")
	f.until(func() bool { return f.character(id).Deleted })
	f.do(func() { f.ScrollToStart("character/scroll") })
	f.see(m("char_detail_unpublished_badge"))
	f.unsee(m("char_detail_unreachable_badge"))
	f.noticed(m("char_notice_unpublished", "name", "Aria"))
	f.visit(route{page: "edit", id: id})
	f.fill("form/description", "Changed.")
	f.press("form/submit") // which asks before it's public again
	f.press("confirm/no")
	f.do(func() {
		if !f.character(id).Deleted {
			t.Error("published without asking")
		}
	})
	f.press("form/cancel")
	f.see(m("char_form_unsaved_changes_leave"))
	f.press("confirm/yes")
	f.press("character/restore")
	f.press("confirm/yes")
	f.until(func() bool { return !f.character(id).Deleted })
	f.press("character/unpublish")
	f.press("confirm/yes")
	f.until(func() bool { return f.character(id).Deleted })
	f.focus("character/delete")
	sent := len(relay.Received())
	f.press("character/delete")
	f.press("confirm/yes")
	f.until(func() bool { return f.route().page == "characters" && len(f.own) == 0 && len(f.browser.results()) == 0 })
	if got := len(relay.Received()); got != sent {
		t.Error("deleting the remaining copy published something")
	}
	f.visit(route{page: "character", id: id}) // as from a chat with it
	f.until(func() bool { return f.page.(*characterPage).character != nil })
	f.do(func() {
		if p := f.page.(*characterPage); !p.character.Deleted || p.editable() {
			t.Errorf("the deleted character can be edited: %+v", p.character)
		}
	})
}

// publishOther puts a character of someone else on the relay.
func publishOther(t *testing.T, relays nostrtest.Network, username string, drafts ...social.CharacterDraft) (author string) {
	t.Helper()
	prepare(t, network.Full, nil)
	platform, closeStore := testPlatform(relays)
	platform.Network.Set(network.Settings{Mode: network.Full})
	s, err := api.Open(platform)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	account, err := s.Social.Register(t.Context(), identity.ProfileFields{Username: username})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range drafts {
		d.Language, d.CommentsEnabled = "en", true
		if _, err := s.Social.SaveCharacter(t.Context(), d, false); err != nil {
			t.Fatal(err)
		}
	}
	return account.Keyring.PublicKey
}

func draft(name string, tags ...string) (d social.CharacterDraft) {
	d.Name, d.Tags = name, tags
	return d
}

func TestBlock(t *testing.T) {
	relays := nostrtest.Network{testRelay: &nostrtest.Relay{}}
	author := publishOther(t, relays, "bob", draft("Aria"), draft("Zed", "horror"))
	prepare(t, network.Download, func(s *api.Services) {
		addCharacter(t, s, "Mine")
		if _, err := s.Data.UpdatePreferences(patch(map[string]any{"blockedTags": []string{"horror"}})); err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, relays)
	shown := func(want ...string) {
		t.Helper()
		f.until(func() bool {
			var got []string
			for _, c := range f.browser.results() {
				got = append(got, c.Name)
			}
			slices.Sort(got)
			return slices.Equal(got, want)
		})
	}
	shown("Aria", "Mine")
	f.see(m("tui_card_author", "name", "bob"))
	f.do(func() { f.set("blockedTags", []string{}) }) // which loads what was left out
	shown("Aria", "Mine", "Zed")
	f.until(func() bool { return !f.browser.loading })
	f.do(func() {
		for _, c := range f.browser.network {
			f.saveCharacter(c, false)
		}
	})
	f.until(func() bool { return len(f.saved) == 2 })
	f.do(func() { f.set("blockedTags", []string{"horror"}) })
	shown("Aria", "Mine")
	f.do(func() { f.toggleBlocked(author) })
	shown("Mine")
	f.do(func() { f.toggleBlocked(f.pubkey()) })
	shown("Mine")
	f.press("notice/0/do")
	shown("Aria", "Mine")

	f.do(func() { f.set("blockedTags", []string{}) })
	shown("Aria", "Mine", "Zed")
	f.write("t")
	f.fill("characters/tags/custom", "horror")
	f.see(m("tag_carousel_hint")[:40])
	f.press("characters/tags/tag/horror")
	shown("Zed")
	f.press("characters/tags/tag/horror")
	shown("Aria", "Mine")
	f.see(m("tag_carousel_left_out", "tag", "horror"))
	f.press("characters/tags/tag/horror")
	shown("Aria", "Mine", "Zed")
	f.do(func() { f.browser.togglePicker() })
	f.enter("nav/search", "-horror")
	shown("Aria", "Mine")
	f.enter("nav/search", "zed -horror")
	shown()
	f.focus("nav/search")
	for range "zed -horror" {
		f.send(tcell.KeyBackspace, 0)
	}
	f.send(tcell.KeyEnter, 0)
	shown("Aria", "Mine", "Zed")
	f.do(func() { f.set("blockedTags", []string{"horror"}) })
	shown("Aria", "Mine")
	f.do(func() { f.browser.selected = f.browser.results()[0].ID })
	f.write("x")
	f.see(m("author_blocked_undo"))
	f.until(func() bool { return len(f.browser.results()) == 1 })
	f.do(func() { f.notices[len(f.notices)-1].do() })
	shown("Aria", "Mine")

	f.do(func() { f.set("blockedTags", []string{}); f.showProfile(author) })
	f.see("@bob")
	f.press("profile/block")
	f.see(m("char_card_unblock_author"))
	f.press("profile/characters")
	f.see(m("tui_author_is_blocked", "name", "@bob"))
	f.press("characters/unblock")
	shown("Aria", "Zed")
	f.enter("nav/search", share.CharacterLink(webURL, author+":nothing"))
	f.until(func() bool {
		return f.route() == route{page: "character", id: author + ":nothing"} && f.browser.query == "@bob"
	})
	f.see(m("char_not_found"))
	f.do(func() { f.step(-1) })
	f.do(func() {
		if got := f.route().query; got != "@bob" && got != "@"+author {
			t.Errorf("searched for %q", got)
		}
	})
}

func TestSearch(t *testing.T) {
	relays := nostrtest.Network{testRelay: &nostrtest.Relay{}}
	publishOther(t, relays, "bob", draft("Aria"), draft("Zed"))
	prepare(t, network.Download, nil)
	f := start(t, relays)
	f.see("Zed")
	hint := func(query string) string { return m("char_list_search_hint", "query", query) }
	for _, query := range []string{"@bob", "fork:x", "nobody"} {
		f.fill("nav/search", query)
		f.see(hint(query))
		f.unsee(m("char_list_empty_all"))
	}
	f.send(tcell.KeyEnter, 0)
	f.see(m("char_list_empty_all"))
	f.enter("nav/search", "@bob")
	f.see("Aria")
	f.fill("nav/search", "@bo")
	f.see(hint("@bo"))
	f.unsee("Aria")
	f.fill("nav/search", "zed")
	f.see(hint("zed"))
	f.see("Zed")
	f.unsee("Aria")
	f.fill("nav/search", "z")
	f.send(tcell.KeyBackspace, 0)
	f.see("Aria")
	f.see(m("char_list_sort_newest"))
	f.unsee("Press Enter")
}

// TestTypedAddress makes sure that nobody is asked for half an address.
func TestTypedAddress(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, r.URL.Path)
		png.Encode(w, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	}))
	defer server.Close()
	prepare(t, network.Full, nil)
	f := start(t, nil)
	f.write("n")
	f.press("form/section/media")
	f.press("form/media/add")
	f.write(server.URL + "/me.png")
	f.see(m("char_form_image_preview_hint"))
	f.do(func() {
		if len(f.pictures.byURL) > 0 {
			t.Errorf("asked for %v", f.pictures.byURL)
		}
	})
	f.focus("form/name")
	f.until(func() bool { p := f.pictures.byURL[server.URL+"/me.png"]; return p != nil && p.Picture != nil })
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(asked, " "); got != "/me.png" {
		t.Errorf("asked for %s", got)
	}
}

func TestFormInSmallTerminal(t *testing.T) {
	prepare(t, network.Offline, nil)
	f := start(t, nil)
	f.term.SetSize(vt.Coord{X: 80, Y: 24})
	f.until(func() bool { return f.Screen().W == 80 })
	f.write("n")
	f.see(m("char_form_name_label"))
	f.until(func() bool { return f.Focused("form/name") })
	for id, field := range map[string]string{
		"form/section/system_prompt": "form/system_prompt", "form/section/media": "form/media/add",
		"form/section/example_dialogues": "form/example_dialogues/add", "form/tags": "form/tag/custom",
	} {
		f.press(id)
		f.until(func() bool { return f.Focused(field) })
		f.press(id) // closes it
		f.until(func() bool { return f.Focused(id) })
	}
	f.focus("form/section/system_prompt")
	f.send(tcell.KeyDown, 0)
	f.do(func() {
		if at := f.Current(); at == "form/cancel" || at == "form/submit" {
			t.Errorf("skipped to %s", at)
		}
	})
}

// TestFormOrder goes through the form as it's read, with both columns.
func TestFormOrder(t *testing.T) {
	prepare(t, network.Offline, nil)
	f := start(t, nil)
	f.write("n")
	f.until(func() bool { return f.Focused("form/name") })
	var order []string
	for range 30 {
		f.send(tcell.KeyTab, 0)
		f.do(func() { order = append(order, f.Current()) })
	}
	last := -1
	for _, id := range []string{"form/language", "form/tags", "form/section/description", "form/description", "form/section/system_prompt", "form/submit", "form/cancel"} {
		at := slices.Index(order, id)
		if id == "form/submit" { // needs no name to be skipped
			f.do(func() {
				if f.Reachable(id) {
					t.Error("can create it without a name")
				}
			})
			continue
		}
		if at <= last {
			t.Errorf("%s is at %d in %v", id, at, order)
		}
		last = at
	}

	// Opening a section shows the whole field.
	f.term.SetSize(vt.Coord{X: 80, Y: 24})
	f.until(func() bool { return f.Screen().W == 80 })
	f.focus("form/section/first_message")
	f.send(tcell.KeyEnter, 0)
	f.until(func() bool { return f.Focused("form/first_message") })
	field := 0
	for _, row := range strings.Split(f.text(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(row), "▎") {
			field++
		}
	}
	if field < 5 {
		t.Errorf("only %d rows of fields are in view:\n%s", field, f.text())
	}
}

func TestChatIsInView(t *testing.T) {
	var id string
	prepare(t, network.Offline, func(s *api.Services) {
		own := addCharacter(t, s, "Aria")
		id = own.ID
		if _, err := s.Data.CreateChat(id, "Talk", ""); err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, nil)
	for _, size := range []vt.Coord{{X: 80, Y: 24}, {X: 120, Y: 36}} {
		f.term.SetSize(size)
		f.until(func() bool { return f.Screen().W == int(size.X) })
		f.visit(route{page: "characters"})
		f.visit(route{page: "character", id: id})
		f.see(m("char_detail_continue_latest_chat"))
		f.see(m("char_detail_start_new_chat"))
		f.until(func() bool { return f.Focused("character/continue") })
	}
}

func TestComplete(t *testing.T) {
	for address, want := range map[string]bool{
		"https://example.com/a.png": true, " http://example.com ": true, "http://127.0.0.1:80/a": true, "http://[::1]/a": true, "http://localhost/a": true,
		"": false, "https://": false, "https://exam": false, "https://exam.": false, "example.com/a.png": false, "file:///a.b": false,
	} {
		if got := complete(address); got != want {
			t.Errorf("%q: got %v", address, got)
		}
	}
}

func TestOffline(t *testing.T) {
	relay := &nostrtest.Relay{}
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer server.Close()
	prepare(t, network.Offline, func(s *api.Services) {
		own := addCharacter(t, s, "Aria")
		if _, err := s.Data.ChangeOwnCharacter(own.ID, func(own *data.OwnCharacter) bool {
			own.Character.Media = []data.Media{{URL: server.URL + "/a.png", Type: "image"}}
			return true
		}); err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, nostrtest.Network{testRelay: relay})
	f.visit(route{page: "characters"})
	f.see("Aria")
	f.see(m("char_card_local_only"))
	f.do(func() { f.App.visit(route{page: "character", id: f.own[0].ID}) })
	f.see(m("tui_image_blocked"))
	f.press("character/export")
	f.press("file/no")
	if len(relay.Received()) > 0 || hits > 0 {
		t.Error("something was sent in offline mode")
	}
}

func TestBackup(t *testing.T) {
	prepare(t, network.Offline, func(s *api.Services) {
		own := addCharacter(t, s, "Aria")
		chat, err := s.Data.CreateChat(own.ID, "Old talk", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Data.AddMessage(chat.ID, data.RoleUser, "Hello"); err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, nil)
	path := filepath.Join(t.TempDir(), "all.zip")
	f.settings("data")
	f.press("settings/export")
	f.enter("file/path", path)
	f.until(func() bool { _, err := os.Stat(path); return err == nil })

	f.press("settings/delete-chats")
	f.press("confirm/yes")
	f.noticed(m("data_tab_delete_all_chats_done"))
	f.do(func() {
		if len(f.list) > 0 {
			t.Error("there are still chats")
		}
	})
	f.settings("personas")
	f.fill("settings/persona-name", "Knight")
	f.press("settings/persona-create")
	f.until(func() bool { return len(f.personas) == 2 })
	var edit string
	f.do(func() { edit = "settings/persona/" + f.personas[1].ID })
	f.press(edit + "/edit")
	f.press(edit + "/cancel")
	f.until(func() bool { return f.Focused(edit + "/edit") })
	f.noticed(m("tui_persona_created", "name", "Knight"))

	f.settings("data")
	open := func() {
		f.press("settings/import")
		f.enter("file/path", path)
		f.see(m("data_tab_import_choose"))
	}
	dialog := func() *importDialog { return f.dialogs[0].(*importDialog) }

	// Nothing happens before the user has chosen.
	open()
	f.see(m("data_category_chats_label") + " (1)")
	f.press("import/chats")
	f.press("import/yes")
	f.see(m("data_tab_imported_count", "category", m("data_category_personas_label"), "count", " (0)"))
	f.do(func() {
		if len(f.list) > 0 || len(dialog().summaries) != len(categories)-2 { // nor the account, as it's the same

			t.Errorf("%d chats, %+v", len(f.list), dialog().summaries)
		}
	})
	f.press("import/close")

	restore := func() {
		open()
		f.press("import/yes")
	}
	restore()
	f.until(func() bool { return len(f.list) == 1 && dialog().done })
	f.do(func() {
		if d := dialog(); d.failure != "" || len(d.summaries) != len(categories)-1 || len(f.personas) != 2 {
			t.Errorf("got %+v and %d personas", d, len(f.personas))
		}
	})
	f.press("import/close")

	// A chat that differs from the backup is only replaced if the user wants.
	rename := func() {
		f.do(func() { f.updateChat(f.chatOrder[0], map[string]any{"name": "New talk"}) })
		f.until(func() bool { return f.list[f.chatOrder[0]].Name == "New talk" })
	}
	for _, test := range []struct{ button, name string }{{"confirm/no", "New talk"}, {"confirm/yes", "Old talk"}} {
		rename()
		restore()
		f.see(m("import_conflict_title"))
		f.press(test.button)
		f.press("import/close")
		f.until(func() bool { return len(f.list) == 1 && f.list[f.chatOrder[0]].Name == test.name })
	}
}

// TestImportAccount doesn't replace an account unless the user wants that.
func TestImportAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "account.json")
	var mine string
	prepare(t, network.Offline, func(s *api.Services) {
		text, err := s.Data.ExportAccount()
		if err == nil {
			err = os.WriteFile(path, []byte(text), 0o600)
		}
		if err == nil {
			_, err = s.Data.LogOut()
		}
		if err == nil {
			err = s.Data.Register()
		}
		account, _ := s.Data.Identity()
		if mine = account.Keyring.PublicKey; err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, nil)
	f.settings("data")
	f.press("settings/import")
	f.enter("file/path", path)
	f.see("This is a different account.")
	f.do(func() {
		if d := f.dialogs[0].(*importDialog); len(d.left) != 1 || f.pubkey() != mine {
			t.Error("would replace the account")
		}
	})
	f.do(func() { f.backupNotice = f.notify("Back it up", noticeWarning, 0) })
	f.press("import/account")
	f.press("import/yes")
	f.press("import/close")
	f.until(func() bool { return f.pubkey() != mine })
	f.unsee("Back it up")
}

func TestNotices(t *testing.T) {
	prepare(t, network.Offline, func(s *api.Services) {
		s.Data.Identity() // creates it
		if err := s.Data.Register(); err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, nil)
	path := filepath.Join(t.TempDir(), "account.json")
	f.do(func() {
		f.backupNotice = f.notify("Back it up", noticeWarning, 0)
		f.notify("Hello", noticeInfo, 0)
	})
	f.click("Hello")
	f.unsee("Hello")
	f.settings("account")
	f.send(tcell.KeyEscape, 0) // closes the settings below the notice
	f.until(func() bool { return f.menu == nil })
	f.settings("account")
	f.press("settings/account-export")
	f.see("This file contains the secret key")
	f.press("file/no")
	f.see("Back it up")
	f.press("settings/account-export")
	f.enter("file/path", path)
	f.noticed(m("tui_file_saved", "path", path))
	f.unsee("Back it up")
}

func TestEncryption(t *testing.T) {
	prepare(t, network.Offline, func(s *api.Services) { addCharacter(t, s, "Aria") })
	f := start(t, nil)
	f.settings("data")
	f.press("settings/encryption/enable")
	f.fill("prompt/a", "one")
	f.enter("prompt/b", "onw")
	f.see("are not the same")
	f.do(func() {
		if status, err := f.Vault.Status(); err != nil || status.Encrypted {
			t.Errorf("got %+v, %v", status, err)
		}
	})
	f.enter("prompt/b", "one") // the first one is still there
	f.noticed(m("data_tab_encryption_enabled_done"))
	f.press("confirm/no") // doesn't remember it
	f.press("settings/encryption/change")
	f.fill("prompt/a", "wrong")
	f.fill("prompt/b", "two")
	f.enter("prompt/c", "two")
	f.noticed(m("data_tab_encryption_wrong_passphrase_error"))
	f.press("settings/encryption/change")
	f.fill("prompt/a", "one")
	f.fill("prompt/b", "two")
	f.enter("prompt/c", "two")
	f.noticed(m("data_tab_encryption_passphrase_changed_done"))
	f.press("confirm/no")
	f.quit()

	f = start(t, nil)
	f.see(m("unlock_gate_title"))
	if f.secret != "" {
		t.Errorf("remembers %q without being asked to", f.secret)
	}
	f.see("[ ] " + m("unlock_gate_remember")) // as last chosen
	f.write("one")
	f.send(tcell.KeyEnter, 0)
	f.see(m("unlock_gate_wrong_passphrase"))
	f.write("two") // replaces it
	f.click(m("unlock_gate_remember"))
	f.see("[✓] " + m("unlock_gate_remember"))
	f.send(tcell.KeyEnter, 0)
	f.until(func() bool { return f.phase == ready && len(f.own) == 1 })
	if f.secret != "two" {
		t.Errorf("remembers %q", f.secret)
	}
	f.quit()
	f.secret = ""
	f = start(t, nil)
	f.see("[✓] " + m("unlock_gate_remember"))
	f.enter("unlock/passphrase", "two")
	f.until(func() bool { return f.phase == ready })
	f.settings("data")
	f.press("settings/encryption/keychain")
	f.until(func() bool { return f.keychainOff && f.secret == "" })
	f.press("settings/encryption/change") // without an offer to remember it
	f.fill("prompt/a", "two")
	f.fill("prompt/b", "two")
	f.enter("prompt/c", "two")
	f.noticed(m("data_tab_encryption_passphrase_changed_done"))
	f.do(func() {
		if len(f.dialogs) > 0 {
			t.Error("offers to use the keychain")
		}
	})
	f.press("settings/encryption/keychain")
	f.until(func() bool { return !f.keychainOff })
	f.press("settings/encryption/disable")
	f.enter("prompt/a", "two")
	f.noticed(m("data_tab_encryption_disabled_done"))
	if f.secret != "" {
		t.Error("still remembers the passphrase")
	}
	f.quit()
	f = start(t, nil)
	f.until(func() bool { return f.phase == ready })
}

func TestBlocked(t *testing.T) {
	key := strings.Repeat("ab", 32)
	prepare(t, network.Offline, func(s *api.Services) {
		if _, err := s.Data.UpdatePreferences(patch(map[string]any{"blockedAuthors": []string{key}, "blockedTags": []string{"male", "smut"}})); err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, nil)
	f.do(func() { f.names[key] = "oldoak" })
	f.settings("content")
	f.see("oldoak  abababab…")
	f.press("settings/unblock/" + key)
	f.see(m("content_tab_no_blocked_authors"))
	f.press("settings/blocked-tag/male")
	f.until(func() bool { return len(f.preferences.BlockedTags) == 1 && len(f.preferences.BlockedAuthors) == 0 })
	f.enter("settings/block", "@"+strings.ToUpper(key))
	f.see("oldoak")
	f.enter("settings/block", "nobody") // can't be looked up offline
	f.until(func() bool { return f.menu.blockError != "" && f.menu.author == "nobody" })
}

func TestErase(t *testing.T) {
	var before string
	prepare(t, network.Offline, func(s *api.Services) {
		own := addCharacter(t, s, "Aria")
		if _, err := s.Data.CreateChat(own.ID, "Talk", ""); err != nil {
			t.Fatal(err)
		}
		if err := s.Data.Register(); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Data.UpdateProvider(patch(map[string]any{"model": "mine"})); err != nil {
			t.Fatal(err)
		}
		account, _ := s.Data.Identity()
		before = account.Keyring.PublicKey
	})
	if err := writeImageBackup("https://example.com/a.png", []byte("x")); err != nil {
		t.Fatal(err)
	}
	f := start(t, nil)
	f.do(func() {
		if err := f.Vault.Enable("one"); err != nil {
			t.Error(err)
		}
		f.secret = "one"
		f.changeView(func(v *viewSettings) { v.PlainKeys = true })
		f.chatErrors["x"], f.browser.unnamed["x"], f.names["x"] = &aiProblem{}, true, "Jo"
		f.browser.query, f.browser.found = "elf", []*data.Character{{}}
	})
	f.settings("data")
	f.press("settings/erase")
	f.see(m("data_tab_erase_heading"))
	f.write("eras")
	f.do(func() {
		if f.Reachable("erase/yes") {
			t.Error("can erase without the whole word")
		}
	})
	f.write("e")
	f.press("erase/yes")
	f.see(m("tui_network_heading")) // as at the first start
	f.do(func() {
		if len(f.own) > 0 || len(f.list) > 0 || len(f.personas) != 1 || f.registered() || f.pubkey() == before || f.preferences.Provider.Model == "mine" {
			t.Errorf("still has %d characters, %d chats, %+v", len(f.own), len(f.list), f.account)
		}
		if status, err := f.Vault.Status(); err != nil || status.Encrypted {
			t.Errorf("got %+v, %v", status, err)
		}
		if f.secret != "" || f.policy.Allow(network.Read) == nil {
			t.Error("still remembers the passphrase or is online")
		}
		if !f.Vim {
			t.Error("the vim keys aren't back on")
		}
		if len(f.chatErrors)+len(f.browser.unnamed)+len(f.browser.found)+len(f.browser.query) > 0 || f.names["x"] != "" {
			t.Error("still knows what the user did")
		}
	})
	if _, err := readImageBackup("https://example.com/a.png"); !os.IsNotExist(err) {
		t.Errorf("the image is still there: %v", err)
	}
	f.quit()
	f = start(t, nil)
	f.see(m("tui_network_heading"))
}

func TestAISettings(t *testing.T) {
	prepare(t, network.Offline, nil)
	f := start(t, nil)
	f.settings("ai")
	f.press("settings/advanced")
	f.fill("settings/ai/temperature", "0.")
	f.see("0.")
	f.write("75")
	f.until(func() bool { return f.preferences.Provider.Temperature == 0.75 })
	f.press("settings/reset")
	f.until(func() bool { return f.preferences.Provider.Temperature == 1.15 })
	f.see("1.15")

	f.do(func() {
		f.menu.changeProvider(func() (*data.Preferences, error) { return f.Data.SwitchProvider(data.OpenRouter) })
	})
	f.press("settings/tos")
	f.fill("settings/ai/apiKey", "secret")
	f.until(func() bool { return f.preferences.Provider.APIKey == "secret" })
	if strings.Contains(f.text(), "secret") {
		t.Error("shows the key")
	}
	f.quit()
	f = start(t, nil)
	f.do(func() {
		if p := f.preferences.Provider; p.Provider != data.OpenRouter || p.APIKey != "secret" || !p.TOSAgreed {
			t.Errorf("got %+v", p)
		}
	})
}

func TestSettingsScroll(t *testing.T) {
	prepare(t, network.Offline, nil)
	f := start(t, nil)
	f.settings("data")
	f.see(m("data_tab_local_heading"))
	f.until(func() bool { return f.Focused("settings/tab/data") })
	f.send(tcell.KeyPgDn, 0)
	f.unsee(m("data_tab_local_heading"))
}

func TestAICheck(t *testing.T) {
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) { server.use(t, s) })
	f := start(t, nil)
	f.settings("ai")
	f.press("settings/ai/test")
	f.see(m("ai_tab_test_ok"))
	f.do(func() { f.setProvider("baseUrl", "http://192.0.2.1/v1") })
	f.unsee(m("ai_tab_test_ok"))
	f.press("settings/ai/test")
	f.see("The network setting")
	f.press("settings/ai/network")
	f.see(m("tui_network_heading"))
	server.Close()
	f.do(func() { f.setProvider("baseUrl", server.URL+"/v1") })
	f.settings("ai")
	f.press("settings/ai/test")
	f.see("couldn't reach one at")
	f.unsee("in the AI settings")
	f.unsee("connection refused")
	f.press("settings/ai/details")
	f.see("connection refused")

	f.do(func() {
		f.menu.changeProvider(func() (*data.Preferences, error) { return f.Data.SwitchProvider(data.Ollama) })
	})
	f.see(m("ai_tab_setup_heading"))
	f.do(func() { f.setProvider("model", "tiny:1b") })
	f.see("ollama pull tiny:1b")
	f.press("settings/ai/pull")
	f.noticed(m("text_copied"))
	f.do(func() { f.setProvider("model", "") })
	f.see(m("ai_tab_setup_model"))
	f.do(func() { // nothing that a shell would take for more than a name
		f.setProvider("model", "x; echo")
		if got := pullCommand(f.preferences.Provider); got != "" {
			t.Errorf("got %q", got)
		}
	})
}

func TestImageBackup(t *testing.T) {
	gone := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if gone {
			http.NotFound(w, nil)
			return
		}
		png.Encode(w, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	}))
	defer server.Close()
	address := server.URL + "/a.png"
	prepare(t, network.Full, func(s *api.Services) {
		own := addCharacter(t, s, "Aria")
		if _, err := s.Data.ChangeOwnCharacter(own.ID, func(own *data.OwnCharacter) bool {
			own.Character.Media = []data.Media{{URL: address, Type: "image"}}
			return true
		}); err != nil {
			t.Fatal(err)
		}
	})
	f := start(t, nil)
	f.settings("data")
	f.until(func() bool { return f.imageBackup.names != nil })
	f.press("settings/images/run")
	f.see(m("media_backup_status", "backedUp", "1", "total", "1"))
	f.until(func() bool { return !f.imageBackup.running })
	gone = true
	f.do(func() { f.menu = nil; f.pictures.forget(address) })
	f.until(func() bool { p := f.pictures.get(address); return p.Picture != nil })
	f.settings("data")
	f.press("settings/images/clear")
	f.press("confirm/yes")
	f.noticed(m("media_backup_cleared_done"))
	f.do(func() { f.pictures.forget(address) })
	f.until(func() bool { return f.pictures.get(address).err != nil })
}

func TestStart(t *testing.T) {
	var aria *data.OwnCharacter
	prepare(t, network.Offline, func(s *api.Services) { aria = addCharacter(t, s, "Aria") })
	at := func(f *fixture) (r route) {
		f.do(func() { r = f.route() })
		return r
	}
	f := start(t, nil)
	if got := at(f); got.page != "characters" {
		t.Errorf("first start at %+v", got)
	}
	f.do(func() { f.App.startChat(aria.Character, nil) })
	f.until(func() bool { return f.route().id != "" })
	f.see("I'm Aria.")
	chat := at(f)
	f.do(func() {
		f.changeChat(chat.id, func(*data.Chat) {}, func() (*data.Chat, error) {
			chat, _, err := f.Data.AddMessage(chat.id, data.RoleUser, "Hello")
			return chat, err
		})
	})
	f.see("Hello")
	f.quit()

	f = start(t, nil)
	if got := at(f); got != chat {
		t.Errorf("started at %+v, not at %+v", got, chat)
	}
	f.do(func() { f.changeView(func(v *viewSettings) { v.Start = "characters" }) })
	f.quit()
	f = start(t, nil)
	if got := at(f); got.page != "characters" {
		t.Errorf("started at %+v", got)
	}
}

func TestSecondInstance(t *testing.T) {
	prepare(t, network.Offline, nil)
	first := start(t, nil)
	second, third := start(t, nil), start(t, nil)
	second.see(m("tui_in_use_heading"))
	third.see(m("tui_in_use_heading"))
	third.click(m("tui_quit"))
	<-third.ended
	first.quit()
	second.see(m("navbar_nav_characters"))
	second.do(func() {
		if second.phase != ready {
			t.Errorf("in phase %d", second.phase)
		}
	})
}

func TestKeys(t *testing.T) {
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		addCharacter(t, s, "Aria")
	})
	f := start(t, nil)
	page := func(want string) {
		t.Helper()
		f.until(func() bool { return f.route().page == want })
	}
	f.write("2")
	page("chats")
	f.write("n")
	page("new")
	f.until(func() bool { return f.Focused("form/name") })
	f.write("12n?")
	f.see("12n?") // typed, not used
	page("new")
	f.do(func() { f.Handle(tcell.NewEventKey(tcell.KeyRune, "1", tcell.ModAlt), f.App.draw) })
	f.press("confirm/yes") // leaves the unsaved form
	page("characters")
	f.write("/Ari")
	f.do(func() {
		if f.browser.query != "Ari" {
			t.Errorf("searching for %q", f.browser.query)
		}
	})
	f.send(tcell.KeyEscape, 0)
	f.write("?")
	f.see(m("tui_help_everywhere"))
	f.clickNth(m("navbar_account_settings"), 1) // after the one in the navigation bar
	f.see(m("settings_tab_personas"))
	f.unsee(m("tui_help_everywhere"))
	f.send(tcell.KeyEscape, 0)
	f.unsee(m("settings_tab_personas"))

	f.click("Aria")
	page("character")
	f.write("c")
	page("chats")
	f.see("I'm Aria.")
	f.enter(composerID, "Hello")
	f.see("Answer 1.")
	f.until(func() bool { return len(f.generating) == 0 })
	f.write("g") // typed, as the composer has the keyboard
	f.until(func() bool { return f.list[f.route().id].Draft == "g" })
	f.send(tcell.KeyBackspace, 0)
	f.send(tcell.KeyEscape, 0)
	f.write("R")
	f.see("Answer 2.")
	f.until(func() bool { return len(f.generating) == 0 })
	f.write("e")
	f.until(func() bool { return f.Focused(editID) })
	f.send(tcell.KeyEscape, 0) // to normal mode
	f.see(m("tui_mode_normal"))
	f.write("0dwix ")
	f.until(func() bool { return f.chats[f.route().id].EditingDraft == "x 2." })
	f.send(tcell.KeyEscape, 0)
	f.send(tcell.KeyEscape, 0)
	f.write("i")
	f.until(func() bool { return f.Focused(composerID) })
	f.send(tcell.KeyEscape, 0)
	f.write("gt")
	page("characters")
	f.write("H")
	page("chats")
	f.until(func() bool { return f.Focused(editID) }) // it isn't finished
	f.send(tcell.KeyEscape, 0)
	f.send(tcell.KeyEscape, 0)
	f.write("Lqn") // no
	f.write("qy")
	<-f.ended
}

func TestCharacterCards(t *testing.T) {
	ids := map[string]string{}
	prepare(t, network.Offline, func(s *api.Services) {
		for _, name := range []string{"Aria", "Bob"} {
			ids[name] = addCharacter(t, s, name).ID
		}
	})
	f := start(t, nil)
	var first, second string
	f.do(func() { first, second = f.browser.results()[0].ID, f.browser.results()[1].ID })
	on := func(id string) {
		t.Helper()
		f.until(func() bool { return f.Focused(id) })
	}
	card := func(id string) string { return "characters/card/" + id }

	on(card(first)) // without a key
	f.send(tcell.KeyRight, 0)
	on(card(second))
	f.write("h")
	on(card(first))
	f.write("l")
	// Up leads to the tabs, where left and right switch between them.
	for range 2 {
		f.send(tcell.KeyUp, 0)
	}
	on("nav/characters")
	f.send(tcell.KeyRight, 0)
	on("nav/chats")
	f.send(tcell.KeyRight, 0)
	on("nav/search")
	f.send(tcell.KeyLeft, 0)
	on("nav/chats")
	f.do(func() { f.App.Focus(card(second)) })
	// Tab goes around all areas, and comes back to the same card.
	stops := 0
	for back := false; !back; stops++ {
		f.send(tcell.KeyTab, 0)
		f.do(func() { back = f.Focused(card(second)) })
		if stops > 5 {
			t.Fatal("too many stops")
		}
	}
	f.send(tcell.KeyEnter, 0)
	f.until(func() bool { return f.route() == route{page: "character", id: second} })
	on("character/start")
	f.send(tcell.KeyEscape, 0)
	on(card(second))

	f.write("x")
	f.until(func() bool { return len(f.browser.results()) == 1 })
	f.click("[ ] " + m("char_list_show_hidden"))
	f.until(func() bool { return len(f.browser.results()) == 2 })
	f.send(tcell.KeyEscape, 0)
	f.write("t")
	f.press("characters/tags/tag/fluff")
	f.see(m("tui_characters_offline"))
	f.send(tcell.KeyEscape, 0)
	f.write("t")
	f.click("fluff ✕")
	f.until(func() bool { return len(f.browser.results()) == 2 })
	f.write("2")
	f.until(func() bool { return f.route().page == "chats" })
}

func TestVimSetting(t *testing.T) {
	prepare(t, network.Offline, nil)
	f := start(t, nil)
	f.do(func() {
		if !f.Vim || f.MovingBlocks {
			t.Error("wrong defaults")
		}
		f.openSettings("general")
	})
	f.press("settings/vim")
	f.press("settings/blocks")
	f.until(func() bool { return !f.Vim && f.MovingBlocks })
	f.send(tcell.KeyEscape, 0)
	f.write("n")
	f.until(func() bool { return f.Focused("form/name") })
	f.write("Bob")
	f.send(tcell.KeyEscape, 0) // leaves at once
	f.until(func() bool { return !f.Typing() })
}

func TestChatKeys(t *testing.T) {
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		for _, name := range []string{"Bob", "Aria"} {
			own := addCharacter(t, s, name)
			if _, err := s.Data.CreateChat(own.ID, name, ""); err != nil {
				t.Fatal(err)
			}
		}
	})
	f := start(t, nil)
	on := func(id string) {
		t.Helper()
		f.until(func() bool { return f.Focused(id) })
	}
	page := func() *chatPage { return f.page.(*chatPage) }
	selected := func(fromEnd int) {
		t.Helper()
		f.until(func() bool {
			path := f.chats[f.route().id].ActivePath()
			return len(path) > fromEnd && page().message(path).ID == path[len(path)-1-fromEnd].ID
		})
	}
	f.write("2")
	f.until(func() bool { return strings.HasPrefix(f.Current(), "chats/") })
	f.write("l")
	on(composerID)
	f.see(", I'm ")
	f.write("One")
	f.send(tcell.KeyEnter, 0)
	f.see("Answer 1.")
	f.until(func() bool { return len(f.generating) == 0 })
	f.write("Two")
	f.send(tcell.KeyEnter, 0)
	f.see("Answer 2.")
	f.until(func() bool { return len(f.generating) == 0 })
	selected(0)

	// The keyboard stays with the message box.
	f.send(tcell.KeyUp, 0)
	selected(1)
	f.combo("k")
	selected(2)
	f.combo("j")
	selected(1)
	f.send(tcell.KeyDown, 0)
	f.send(tcell.KeyDown, 0)
	selected(0)
	on(composerID)
	f.combo("r")
	f.see("2/2")
	f.until(func() bool { return len(f.generating) == 0 })
	f.see(m("tui_key_versions"))
	f.send(tcell.KeyLeft, 0)
	f.see("1/2")
	f.send(tcell.KeyRight, 0)
	f.see("2/2")
	f.combo("p")
	f.until(func() bool { return f.list[f.route().id].Draft == "Two" })
	f.combo("p")
	f.until(func() bool { return f.list[f.route().id].Draft == "One" })
	f.combo("n")
	f.combo("n")
	f.until(func() bool { return f.list[f.route().id].Draft == "" })

	// Edit an earlier one.
	f.combo("k")
	f.combo("k")
	f.combo("k")
	selected(3)
	f.combo("e")
	on(editID)
	f.write("!")
	f.combo("s")
	f.see("One!")
	on(composerID)
	selected(3)

	// Letters are for the selected message after Escape, which then leads
	// on to the list.
	f.send(tcell.KeyEscape, 0)
	f.write("j")
	selected(2)
	f.write("jj")
	selected(0)
	f.write("Dn") // no
	f.write("Dy")
	f.unsee("2/2")
	f.write("i")
	on(composerID)
	f.send(tcell.KeyEscape, 0)
	f.send(tcell.KeyEscape, 0)
	f.until(func() bool { return strings.HasPrefix(f.Current(), "chats/") })
	f.write("r")
	f.see(m("chat_sidebar_rename_title"))
	f.send(tcell.KeyEscape, 0)
	f.send(tcell.KeyEscape, 0)
	f.unsee(m("chat_sidebar_rename_title"))
	f.write("m")
	f.see(m("chat_sidebar_export"))
	f.send(tcell.KeyEscape, 0)
	f.unsee(m("chat_sidebar_export"))
	f.write("m")
	f.send(tcell.KeyUp, 0)
	f.send(tcell.KeyEnter, 0)
	f.see(m("chat_sidebar_delete_title"))
	f.see("with 5 messages")
	f.write("n")
	f.unsee(m("chat_sidebar_delete_title"))
	f.send(tcell.KeyTab, 0)
	on(composerID)
	f.combo("\\")
	f.until(func() bool { return strings.HasPrefix(f.Current(), "chats/") })
	f.send(tcell.KeyRight, 0)
	on(composerID)

	f.write("draft")
	f.combo("a") // selects all
	f.write("x")
	f.until(func() bool { return f.list[f.route().id].Draft == "x" && f.menu == nil })
	f.combo("y") // nothing to redo, but not for the message either
	f.do(func() {
		if len(f.notices) > 0 {
			t.Errorf("got %q", f.notices[0].text)
		}
	})
	f.send(tcell.KeyBackspace, 0)
	if got := (shortcut{key: "D", combo: "ctrl+shift+d"}).name(true); got != "Alt+Shift+D" {
		t.Errorf("the key to delete is called %s", got)
	}
	f.do(func() { f.Handle(tcell.NewEventKey(tcell.KeyRune, "s", tcell.ModAlt), f.App.draw) })
	f.see(m("settings_tab_personas"))
	f.send(tcell.KeyEscape, 0)
	f.combo("/")
	on("nav/search")
	f.combo("c")
	f.see(m("tui_quit_question"))
	f.write("n")
	f.unsee(m("tui_quit_question"))
	f.fill("nav/search", "x")
	f.do(func() { f.Handle(tcell.NewEventKey(tcell.KeyRune, "A", tcell.ModCtrl|tcell.ModShift), f.App.draw) })
	f.combo("c") // copies
	f.do(func() {
		if len(f.dialogs) > 0 {
			t.Error("asks to quit instead of copying")
		}
	})
	f.send(tcell.KeyRight, 0)
	f.combo("c")
	f.see(m("tui_quit_question"))
	f.combo("c")
	<-f.ended
}

func TestChatSettings(t *testing.T) {
	var id string
	server := newFakeAI(t)
	prepare(t, network.Offline, func(s *api.Services) {
		server.use(t, s)
		chat, err := s.Data.CreateChat(addCharacter(t, s, "Aria").ID, "Aria", "")
		if err != nil {
			t.Fatal(err)
		}
		id = chat.ID
	})
	f := start(t, nil)
	f.visit(route{page: "chats", id: id})
	f.see("I'm Aria.")
	f.until(func() bool { return f.Focused(composerID) })
	f.send(tcell.KeyTab, 0)
	f.until(func() bool { return f.Focused("chat/options") })
	f.send(tcell.KeyEnter, 0)
	f.until(func() bool { return f.Focused("chat/persona") })
	f.see("✓ " + m("chat_settings_background_none"))
	f.send(tcell.KeyEnter, 0)
	f.until(func() bool { return strings.HasPrefix(f.Current(), "persona/pick/") })
	f.fill("persona/name", "Wren")
	f.fill("persona/description", "Keeps a lighthouse.")
	f.press("persona/create")
	f.see("Hi Wren, I'm Aria.")
	f.tap("chat/reply")
	f.see("Answer 1.")
	if !strings.Contains(server.prompts[0], "Keeps a lighthouse.") {
		t.Errorf("the AI doesn't know the persona: %s", server.prompts[0])
	}
	f.do(func() {
		if f.selectedPersona(f.chats[id].CharacterID).ID == string(f.chats[id].PersonaID) {
			t.Error("changed who the user plays as in other chats")
		}
	})
	f.press("chat/settings/ai")
	f.see(m("ai_tab_provider_label"))
	f.send(tcell.KeyEscape, 0)
	for _, wrong := range []string{"beach", "://example.com/a.png", "ftp://example.com/a.png", "https://", "https://a b/c.png"} {
		f.enter("chat/background/url", wrong)
		f.see("That isn't the web")
		f.do(func() {
			if got := f.page.(*chatPage).newURL; got != wrong {
				t.Errorf("%q became %q", wrong, got)
			}
		})
		f.fill("chat/background/url", "x")
		f.unsee("That isn't the web")
	}
	f.enter("chat/background/url", "https://example.com/a.png")
	f.until(func() bool { return len(f.chats[id].Backgrounds) == 1 && f.page.(*chatPage).newURL == "" })
}

func TestChatList(t *testing.T) {
	var own *data.OwnCharacter
	ids := []string{}
	prepare(t, network.Offline, func(s *api.Services) {
		own = addCharacter(t, s, "Aria")
		for i := range 2 {
			chat, err := s.Data.CreateChat(own.ID, "Aria", "")
			if err != nil {
				t.Fatal(err)
			}
			for range i + 1 {
				if _, _, err = s.Data.AddMessage(chat.ID, data.RoleCharacter, "Hi"); err != nil {
					t.Fatal(err)
				}
			}
			ids = append(ids, chat.ID)
		}
	})
	f := start(t, nil)
	row := "chats/" + own.ID
	f.visit(route{page: "chats"})
	f.see("2 messages")
	f.visit(route{page: "chats", id: ids[0]})
	f.see("1 message ") // of the open one
	f.do(func() { f.focusChats() })
	f.write("?") // is about the list, as the keyboard was there
	f.see(m("chat_sidebar_rename"))
	f.unsee("^O")
	f.send(tcell.KeyEscape, 0)
	f.do(func() { f.App.Focus("nav/chats") })
	f.unsee("e " + m("tui_key_edit"))
	f.do(func() { f.focusChats() })
	f.write("e")
	f.focus("chats/each/" + ids[1])
	f.write("m")
	f.send(tcell.KeyUp, 0)
	f.send(tcell.KeyEnter, 0)
	f.write("y")
	f.until(func() bool { return len(f.list) == 1 && f.Focused(row) && !f.Reachable("chats/each/"+ids[0]) })
}

// TestNoticesCoverNothing compares the page with and without some.
func TestNoticesCoverNothing(t *testing.T) {
	prepare(t, network.Offline, func(s *api.Services) { addCharacter(t, s, "Aria") })
	f := start(t, nil)
	f.see("Aria")
	below := func(skip int) string {
		lines := strings.Split(strings.TrimRight(f.text(), "\n"), "\n")
		return strings.Join(lines[skip:len(lines)-1], "\n")
	}
	before := below(2)
	f.do(func() { f.notify("Hello", noticeInfo, 0) })
	f.see("Hello")
	if got := below(2); got != before {
		t.Errorf("a notice changed the page:\n%s", got)
	}
	f.do(func() { f.notify("Another one", noticeInfo, 0) })
	f.see("Another one")
	if got := below(3); !strings.HasPrefix(before, got[:strings.LastIndexByte(got, '\n')]) {
		t.Errorf("the page isn't just further down:\n%s", got)
	}
	f.settings("data")
	f.see(m("data_tab_local_heading"))
	f.see("Hello")
	f.see("╰") // the end of the settings
	f.see("Esc " + m("user_profile_close"))
}

// TestSelectionAfterSearch goes back to all characters after opening one that
// a search found far down in the list.
func TestSelectionAfterSearch(t *testing.T) {
	prepare(t, network.Offline, func(s *api.Services) {
		for i := range 30 {
			addCharacter(t, s, fmt.Sprintf("Other %d", i))
		}
		addCharacter(t, s, "Wizard")
	})
	f := start(t, nil)
	f.see("Other ")
	f.enter("nav/search", "wizard")
	f.see("Wizard")
	f.until(func() bool { return strings.HasPrefix(f.Current(), "characters/card/") })
	f.send(tcell.KeyEnter, 0)
	f.see("A quiet elf.")
	f.until(func() bool { return f.route().page == "character" })
	f.send(tcell.KeyEscape, 0)
	f.until(func() bool { return f.route().page == "characters" })
	f.focus("nav/search")
	for range "wizard" {
		f.send(tcell.KeyBackspace, 0)
	}
	f.until(func() bool { return f.browser.query == "" })
	f.send(tcell.KeyEnter, 0)
	f.until(func() bool { return strings.HasPrefix(f.Current(), "characters/card/") })
	var first string // the latest, if they were made in different seconds
	f.do(func() {
		results := f.browser.results()
		if c := f.browser.current(results); c != results[0] {
			t.Errorf("%s is selected", c.Name)
		}
		first = results[0].Name
	})
	f.see(first)
	f.see("▎               O") // the bar next to the selected one
}

func TestDeleteWithChats(t *testing.T) {
	var kept, gone string
	prepare(t, network.Offline, func(s *api.Services) {
		for i, id := range []*string{&kept, &gone} {
			*id = addCharacter(t, s, []string{"Aria", "Bob"}[i]).ID
			for range 2 {
				chat, err := s.Data.CreateChat(*id, "Talk", "")
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if _, _, err := s.Data.AddMessage(chat.ID, data.RoleUser, "Hi!"); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	})
	f := start(t, nil)
	f.visit(route{page: "character", id: kept})
	f.press("character/delete")
	f.see(m("char_detail_delete_with_chats"))
	f.see("2 chats with it stay")
	f.press("confirm/yes")
	f.until(func() bool { return f.route().page == "characters" && len(f.own) == 1 })
	f.visit(route{page: "character", id: gone})
	f.press("character/delete")
	f.press("confirm/extra")
	f.until(func() bool { return len(f.own) == 0 && len(f.list) == 2 && len(f.chatsWith(kept)) == 2 })
}
