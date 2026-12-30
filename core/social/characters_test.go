package social

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"strings"
	"testing"
	"time"

	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/nostr"
)

func draft(name string) CharacterDraft {
	return CharacterDraft{CharacterFields: data.CharacterFields{
		Name: name, Description: "d", Tags: []string{"Fantasy", "elf"}, Media: []data.Media{{URL: "http://x/a.png", Type: "image"}}, NSFW: true, Language: "en",
	}}
}

// characterEvents returns the versions of a character on a relay.
func (f *fixture) character(relay, id string) *nostr.Event {
	_, name := data.SplitCharacterID(id)
	return f.newest(relay, characterKind, name)
}

func (f *fixture) onRelay(t *testing.T, relay, id string) *data.Character {
	t.Helper()
	var c *data.Character
	waitFor(t, func() bool {
		if e := f.character(relay, id); e != nil {
			c = parseCharacter(*e)
		}
		return c != nil
	})
	return c
}

func (f *fixture) sync(t *testing.T) (updated []*data.OwnCharacter) {
	t.Helper()
	if err := f.SyncCharacters(t.Context(), func(own *data.OwnCharacter) { updated = append(updated, own) }); err != nil {
		t.Error(err)
	}
	return updated
}

func TestPublishCharacter(t *testing.T) {
	f := newFixture(t)
	own, err := f.SaveCharacter(t.Context(), draft("Aria's Aria Übung 2"), false)
	if err != nil {
		t.Fatal(err)
	}
	c := own.Character
	if !own.Published || !*own.KeepPublished || c.Version != 1 || c.Author != f.account.PublicKey || c.CreatedAt != 1_000_000 {
		t.Errorf("got %+v", c)
	}
	// Publishing only waits for the first relay.
	waitFor(t, func() bool { return f.character(relayA, own.ID) != nil })
	event := f.character(relayA, own.ID)
	_, name := data.SplitCharacterID(own.ID)
	want := fmt.Sprintf("[[d %s] [n aria] [n s] [n übung] [n 2] [t Fantasy] [t elf] [published_at 1000] [content-warning nsfw]]", name)
	if got := fmt.Sprint(event.Tags); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if got := must(f.Character(t.Context(), own.ID)); !got.Same(c) {
		t.Errorf("got %+v, want %+v", got, c)
	}
	// Edits within the same second still win.
	edited := draft("Bea")
	edited.ID = own.ID
	own, err = f.SaveCharacter(t.Context(), edited, true) // published ones stay published
	if err != nil || !own.Published || own.Character.Version != 2 || own.Character.CreatedAt != 1_000_000 {
		t.Fatalf("got %+v, %v", own, err)
	}
	if got := must(f.Character(t.Context(), own.ID)); got.Name != "Bea" {
		t.Errorf("got %+v", got)
	}
	f.switchTo(t, 2, true)
	if _, err := f.SaveCharacter(t.Context(), edited, false); err != errNotAuthor {
		t.Errorf("got %v", err)
	}
	if _, err := f.DeleteCharacter(t.Context(), own.ID, false); err != errNotAuthor {
		t.Errorf("got %v", err)
	}
}

func TestParseCharacter(t *testing.T) {
	event := func(content string, tags ...nostr.Tag) nostr.Event {
		return signed(2, nostr.Template{Kind: characterKind, CreatedAt: 100, Content: content, Tags: tags})
	}
	d, published := nostr.Tag{"d", "x"}, nostr.Tag{"published_at", "50"}
	me := pubkey(1)
	// The content can't pretend to be someone else's.
	c := parseCharacter(event(`{"name":"n","author":"`+me+`","id":"`+me+`:x","created_at":1,"tags":["fake"],"media":[{"url":"a","type":"image"},{"url":"b","type":"script"}]}`,
		d, published, nostr.Tag{}, nostr.Tag{"t"}, nostr.Tag{"a", "30023:" + me + ":y"}, nostr.Tag{"a", "31333:" + me + ":y:z"}))
	if c.Author != pubkey(2) || c.ID != pubkey(2)+":x" || c.CreatedAt != 50_000 || len(c.Tags) != 0 || len(c.Media) != 1 || string(c.ForkedFrom) != me+":y:z" {
		t.Errorf("got %+v", c)
	}
	if c := parseCharacter(event(`{"name":""}`, d, nostr.Tag{"published_at", "9999"})); c == nil || c.CreatedAt != 100_000 {
		t.Errorf("a character from the future: %+v", c)
	}
	for _, e := range []nostr.Event{
		event(`{"name":"n"}`, published), event(`{"name":"n"}`, d), event(`{"name":1}`, d, published), event(`{}`, d, published),
		event(`x`, d, published), event(`{"name":"n","version":"1"}`, d, published), event(`{"name":"n"}`, d, nostr.Tag{"published_at", "x"}),
	} {
		if c := parseCharacter(e); c != nil {
			t.Errorf("%s %v: got %+v", e.Content, e.Tags, c)
		}
	}
}

func TestLocalCharacter(t *testing.T) {
	f := newFixture(t)
	f.switchTo(t, 1, false)
	own, err := f.SaveCharacter(t.Context(), draft("Aria"), true)
	if err != nil || own.Published || own.Character.Version != 1 {
		t.Fatalf("got %+v, %v", own, err)
	}
	edited := draft("Bea")
	edited.ID = own.ID
	if own, err = f.SaveCharacter(t.Context(), edited, true); err != nil || own.Character.Version != 2 || own.Character.Name != "Bea" {
		t.Fatalf("got %+v, %v", own, err)
	}
	if _, err := f.PublishCharacter(t.Context(), own.ID); err != data.ErrNoAccount {
		t.Errorf("got %v", err)
	}
	fork := must(f.ForkCharacter(own.Character))
	if fork.ID == own.ID || string(fork.Character.ForkedFrom) != own.ID || fork.Character.Version != 1 || fork.Published {
		t.Errorf("got %+v", fork.Character)
	}
	if len(f.relays[relayA].Received()) != 0 {
		t.Error("published something")
	}
	f.save(t, "account-registered", true)
	published, err := f.PublishCharacter(t.Context(), fork.ID)
	if err != nil || published.ID != fork.ID || !*published.KeepPublished {
		t.Fatalf("got %+v, %v", published, err)
	}
	if got := f.onRelay(t, relayA, fork.ID); string(got.ForkedFrom) != own.ID {
		t.Errorf("got %+v", got)
	}
	if left, err := f.DeleteCharacter(t.Context(), own.ID, false); left != nil || err != nil || len(must(f.Data.OwnCharacters())) != 1 {
		t.Errorf("got %+v, %v", left, err)
	}
}

func TestDeleteAndRestoreCharacter(t *testing.T) {
	f := newFixture(t)
	own := must(f.SaveCharacter(t.Context(), draft("Aria"), false))
	deleted, err := f.DeleteCharacter(t.Context(), own.ID, false)
	if err != nil || !deleted.Character.Deleted || deleted.Character.DeletedAt == nil || deleted.Character.Name != "Aria" {
		t.Fatalf("got %+v, %v", deleted, err)
	}
	var request nostr.Event
	waitFor(t, func() bool {
		for _, e := range f.relays[relayA].Events() {
			if e.Kind == deletionKind {
				request = e
			}
		}
		return request.ID != ""
	})
	if got, want := fmt.Sprint(request.Tags), "[[a "+characterAddress(own.ID)+"] [k 31333]]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	// The relay honored the request, but others can still see it was deleted.
	if got := must(f.Character(t.Context(), own.ID)); got == nil || !got.Deleted {
		t.Errorf("got %+v", got)
	}
	f.sync(t)
	sent := len(f.relays[relayA].Received())
	if again, err := f.DeleteCharacter(t.Context(), own.ID, false); err != nil || again == nil || !again.Character.Deleted {
		t.Errorf("got %+v, %v", again, err)
	}
	if left, err := f.DeleteCharacter(t.Context(), own.ID, true); left != nil || err != nil || len(must(f.Data.OwnCharacters())) != 0 {
		t.Errorf("got %+v, %v", left, err)
	}
	if got := len(f.relays[relayA].Received()); got != sent {
		t.Error("deleting the remaining copy published something")
	}
	if err := f.Data.SaveOwnCharacter(deleted); err != nil {
		t.Fatal(err)
	}
	restored, err := f.RestoreCharacter(t.Context(), own.ID)
	if err != nil || restored.Character.Deleted || restored.Character.DeletedAt != nil || restored.Character.Version != 3 {
		t.Fatalf("got %+v, %v", restored, err)
	}
	if got := must(f.Character(t.Context(), own.ID)); got.Deleted {
		t.Errorf("got %+v", got)
	}
	if left, err := f.DeleteCharacter(t.Context(), own.ID, true); left != nil || err != nil || len(must(f.Data.OwnCharacters())) != 0 {
		t.Errorf("got %+v, %v", left, err)
	}
}

func TestSyncCharacters(t *testing.T) {
	t.Run("lost", func(t *testing.T) {
		f := newFixture(t)
		kept := must(f.SaveCharacter(t.Context(), draft("Kept"), false))
		dropped := must(f.SaveCharacter(t.Context(), draft("Dropped"), false))
		must(f.KeepPublished(dropped.ID, false))
		f.now = f.now.Add(time.Hour)
		f.setRelays(relayC)
		if updated := f.sync(t); len(updated) != 0 {
			t.Errorf("got %+v", updated)
		}
		if e := f.character(relayC, kept.ID); e == nil || e.ID != kept.Event.ID {
			t.Errorf("got %+v, want the original event", e)
		}
		if f.character(relayC, dropped.ID) != nil {
			t.Error("published a character the user doesn't want to keep published")
		}
	})
	t.Run("saved by an older version", func(t *testing.T) {
		f := newFixture(t)
		own := must(f.SaveCharacter(t.Context(), draft("Aria"), false))
		must(f.Data.ChangeOwnCharacter(own.ID, func(own *data.OwnCharacter) bool { own.Event, own.KeepPublished = nil, nil; return true }))
		f.now = f.now.Add(time.Hour)
		f.setRelays(relayC)
		f.sync(t)
		if e := f.character(relayC, own.ID); e == nil || e.CreatedAt != own.Event.CreatedAt || e.Content != own.Event.Content {
			t.Errorf("got %+v, want %+v", e, own.Event)
		}
	})
	t.Run("changed on another device", func(t *testing.T) {
		f := newFixture(t)
		own := must(f.SaveCharacter(t.Context(), draft("Aria"), false))
		other := *own.Character
		other.Name = "Bea"
		f.relays[relayB].Store(signed(1, func() nostr.Template { x := must(characterTemplate(&other)); x.CreatedAt = 2000; return x }()))
		if updated := f.sync(t); len(updated) != 1 || updated[0].Character.Name != "Bea" {
			t.Errorf("got %+v", updated)
		}
		if got := must(f.Data.OwnCharacter(own.ID)); got.Character.Name != "Bea" {
			t.Errorf("got %+v", got.Character)
		}
		if updated := f.sync(t); len(updated) != 0 {
			t.Errorf("got %+v", updated)
		}
	})
	t.Run("deleted on another device", func(t *testing.T) {
		f := newFixture(t)
		own := must(f.SaveCharacter(t.Context(), draft("Aria"), false))
		gone := signed(1, nostr.Template{Kind: deletionKind, CreatedAt: 2000, Tags: []nostr.Tag{{"a", characterAddress(own.ID)}}})
		waitFor(t, func() bool { return f.character(relayA, own.ID) != nil && f.character(relayB, own.ID) != nil })
		f.relays[relayA].Store(gone)
		f.relays[relayB].Store(gone)
		before := len(f.relays[relayA].Received())
		if updated := f.sync(t); len(updated) != 1 || !updated[0].Character.Deleted {
			t.Errorf("got %+v", updated)
		}
		if len(f.relays[relayA].Received()) != before {
			t.Error("brought it back")
		}
	})
	t.Run("relays down", func(t *testing.T) {
		f := newFixture(t)
		must(f.SaveCharacter(t.Context(), draft("Aria"), false))
		f.relays[relayA].SetDown(true)
		f.relays[relayB].SetDown(true)
		if err := f.SyncCharacters(t.Context(), func(*data.OwnCharacter) { t.Error("changed") }); err == nil {
			t.Error("no error")
		}
	})
	t.Run("already published", func(t *testing.T) {
		f := newFixture(t)
		own := must(f.SaveCharacter(t.Context(), draft("Aria"), false))
		must(f.Data.ChangeOwnCharacter(own.ID, func(own *data.OwnCharacter) bool { own.Published, own.Event = false, nil; return true }))
		if updated := f.sync(t); len(updated) != 1 || !updated[0].Published {
			t.Errorf("got %+v", updated)
		}
	})
}

func TestFollowCharacter(t *testing.T) {
	f := newFixture(t)
	bob := &data.Character{ID: data.CharacterID(pubkey(2), "x"), CharacterFields: data.CharacterFields{Name: "one"}}
	store := func(name string, at int64) {
		bob.Name = name
		x := must(characterTemplate(bob))
		x.CreatedAt = at
		f.relays[relayA].Store(signed(2, x))
	}
	updates := make(chan CharacterUpdate, 10)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- f.FollowCharacter(ctx, bob.ID, func(u CharacterUpdate) { updates <- u }) }()
	if u := <-updates; u.Character != nil {
		t.Errorf("got %+v", u.Character)
	}
	store("one", 10)
	first := (<-updates).Character
	if first.Name != "one" {
		t.Errorf("got %+v", first)
	}
	must(f.Data.SaveCharacter(first, true))
	store("two", 20)
	if u := <-updates; u.Character.Name != "two" {
		t.Errorf("got %+v", u.Character)
	}
	if saved := must(f.Data.SavedCharacters()); saved[0].Character.Name != "two" || !saved[0].Auto {
		t.Errorf("got %+v", saved[0])
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if err := f.FollowCharacter(t.Context(), "junk", func(u CharacterUpdate) { updates <- u }); err != nil || (<-updates).Character != nil {
		t.Errorf("got %v", err)
	}
}

func TestImportCharacter(t *testing.T) {
	f := newFixture(t)
	bring := func(c data.Character, replace bool) data.Restored {
		t.Helper()
		results, err := f.ImportCharacters(t.Context(), []ImportedCharacter{{&c, true}}, replace)
		if err != nil {
			t.Error(err)
		}
		return results[0]
	}
	c := data.Character{ID: data.CharacterID(f.account.PublicKey, "x"), Author: f.account.PublicKey, Version: 2, CharacterFields: data.CharacterFields{Name: "a"}}
	changed, newer, older := c, c, c
	changed.Name = "b"
	newer.Version, older.Version = 3, 1
	for i, test := range []struct {
		c       data.Character
		replace bool
		want    data.Restored
	}{
		{c, false, data.Added}, {c, false, data.Skipped}, {changed, false, data.Conflict}, {changed, true, data.Updated},
		{older, true, data.Skipped}, {newer, false, data.Updated},
	} {
		if got := bring(test.c, test.replace); got != test.want {
			t.Errorf("%d: got %s, want %s", i, got, test.want)
		}
	}
	if own := must(f.Data.OwnCharacter(c.ID)); own.Published || own.Character.Version != 3 || !*own.KeepPublished {
		t.Errorf("got %+v", own)
	}
	published := must(f.SaveCharacter(t.Context(), draft("Aria"), false))
	if got := bring(*published.Character, true); got != data.Skipped {
		t.Errorf("got %s", got)
	}
	if err := f.Data.RemoveOwnCharacter(published.ID); err != nil {
		t.Fatal(err)
	}
	stale := *published.Character
	stale.Name = "stale"
	if got := bring(stale, false); got != data.Added || must(f.Data.OwnCharacter(stale.ID)).Character.Name != "Aria" {
		t.Errorf("got %s", got)
	}
	theirs := c
	theirs.Author, theirs.ID = pubkey(2), data.CharacterID(pubkey(2), "x")
	if bring(theirs, false) != data.Added || bring(theirs, false) != data.Updated || len(must(f.Data.SavedCharacters())) != 1 {
		t.Error("not saved")
	}
	last := c
	last.ID = data.CharacterID(f.account.PublicKey, "last")
	if _, err := f.ImportCharacters(t.Context(), []ImportedCharacter{{&last, false}, {&data.Character{ID: "junk", Author: f.account.PublicKey}, false}}, false); err == nil {
		t.Error("no error")
	}
	if must(f.Data.OwnCharacter(last.ID)) == nil {
		t.Error("lost the one before the invalid one")
	}
}

func TestOldCharacterData(t *testing.T) {
	f := newFixture(t)
	f.save(t, "my-characters", jsontext.Value(`{"p:a":{"id":"p:a","published":false,"character":{"id":"p:a","name":"A","version":1,"forked_from":null,"deleted_at":null}},
		"p:b":{"id":"p:b","published":true},"p:c":{"id":3}}`))
	all := must(f.Data.OwnCharacters())
	if len(all) != 2 || all[0].Character.Media == nil {
		t.Fatalf("got %+v", all)
	}
	must(f.KeepPublished("p:a", true))
	raw := must(jsonx.Marshal(must(f.Data.OwnCharacter("p:b"))))
	if string(raw) != `{"id":"p:b","published":true}` {
		t.Errorf("got %s", raw)
	}
	if _, err := f.KeepPublished("missing", true); err != data.ErrCharacterNotFound {
		t.Errorf("got %v", err)
	}
	if _, err := f.PublishCharacter(t.Context(), "p:a"); err != errOldKeys {
		t.Errorf("got %v", err)
	}
	if !strings.Contains(string(must(jsonx.Marshal(all[0]))), `"media":[]`) {
		t.Error("missing fields must not be null")
	}
}
