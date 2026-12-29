package social

import (
	"encoding/json/jsontext"
	"fmt"
	"strings"
	"testing"

	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/nostr"
)

func describe(comments []*Comment) string {
	names := map[string]string{"": "-"}
	for _, c := range comments {
		names[c.ID] = c.Content
	}
	var out []string
	for _, c := range comments {
		s := c.Content + ">" + names[string(c.ParentID)]
		if c.Deleted {
			s += "!"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (f *fixture) comments(t *testing.T, id string) []*Comment {
	t.Helper()
	comments, err := f.Comments(t.Context(), id)
	if err != nil {
		t.Error(err)
	}
	return comments
}

// commented has a character by user 2, whose relay is C, with a comment by
// user 3.
func commented(t *testing.T) (f *fixture, character string, comment *Comment) {
	f = newFixture(t)
	f.relays[relayA].Store(signed(2, nostr.Template{Kind: relayListKind, CreatedAt: 1, Tags: []nostr.Tag{{"r", relayC}}}))
	character = f.publishAs(relayC, 2, "Aria", 10, 10, func(c *data.Character) { c.CommentsEnabled = true })
	f.switchTo(t, 3, true)
	if err := f.PostComment(t.Context(), character, "", "first"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(f.comments(t, character)) == 1 })
	comment = f.comments(t, character)[0]
	f.switchTo(t, 1, true)
	return f, character, comment
}

func (f *fixture) comment(relay, content string) *nostr.Event {
	for _, e := range f.relays[relay].Events() {
		if e.Kind == commentKind && e.Content == content {
			return &e
		}
	}
	return nil
}

func TestCommentTags(t *testing.T) {
	f, character, first := commented(t)
	event := f.character(relayC, character)
	address, author, other := characterAddress(character), pubkey(2), pubkey(3)
	waitFor(t, func() bool { return f.comment(relayC, "first") != nil && f.comment(relayA, "first") != nil })
	want := fmt.Sprintf("[[A %[1]s %[2]s] [K 31333] [P %[3]s %[2]s] [a %[1]s %[2]s] [e %[4]s %[2]s %[3]s] [k 31333] [p %[3]s %[2]s]]", address, relayC, author, event.ID)
	if got := fmt.Sprint(f.comment(relayC, "first").Tags); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if err := f.PostComment(t.Context(), character, first.ID, "reply"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return f.comment(relayC, "reply") != nil })
	want = fmt.Sprintf("[[A %[1]s %[2]s] [K 31333] [P %[3]s %[2]s] [e %[4]s  %[5]s] [k 1111] [p %[5]s ]]", address, relayC, author, first.ID, other)
	if got := fmt.Sprint(f.comment(relayC, "reply").Tags); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if got := describe(f.comments(t, character)); got != "first>- reply>first" && got != "reply>first first>-" {
		t.Errorf("got %s", got)
	}
}

func TestThreads(t *testing.T) {
	f, character, first := commented(t)
	address := characterAddress(character)
	reply := func(author byte, at int64, content, parent string, more ...nostr.Tag) string {
		tags := append([]nostr.Tag{{"A", address}, {"K", "31333"}, {"e", parent}, {"k", "1111"}}, more...)
		e := signed(author, nostr.Template{Kind: commentKind, CreatedAt: at, Content: content, Tags: tags})
		f.relays[relayC].Store(e)
		return e.ID
	}
	second := reply(4, 2000, "second", first.ID)
	third := reply(5, 3000, "third", second, nostr.Tag{"a", address}) // as older versions did
	reply(4, 4000, "orphan", strings.Repeat("0", 64))
	f.relays[relayC].Store(signed(4, nostr.Template{Kind: commentKind, Content: "other", Tags: []nostr.Tag{{"A", "30023:x:y"}, {"a", address}}}))
	if got := describe(f.comments(t, character)); got != "first>- second>first third>first orphan>-" {
		t.Errorf("got %s", got)
	}
	// Someone else can't delete it, but the relay may show that they tried.
	f.relays[relayC].Store(signed(4, nostr.Template{Kind: deletionKind, CreatedAt: 5000, Tags: []nostr.Tag{{"e", third}}}))
	f.relays[relayA].Store(signed(4, nostr.Template{Kind: deletionKind, CreatedAt: 5000, Tags: []nostr.Tag{{"e", second}, {"k", "1111"}}}))
	if got := describe(f.comments(t, character)); got != "first>- second>first! third>first orphan>-" {
		t.Errorf("got %s", got)
	}
}

func TestPostCommentRefuses(t *testing.T) {
	f, character, first := commented(t)
	quiet := f.publishAs(relayC, 2, "Quiet", 10, 10, nil)
	for _, test := range []struct{ character, replyTo, content, want string }{
		{character, "", " \n", "empty"}, {character, "", strings.Repeat("😀", 1001), "2000 character limit"},
		{quiet, "", "x", "turned off"}, {data.CharacterID(pubkey(2), "gone"), "", "x", "not found"},
		{character, strings.Repeat("0", 64), "x", "Comment not found"},
	} {
		if err := f.PostComment(t.Context(), test.character, test.replyTo, test.content); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("got %v, want %s", err, test.want)
		}
	}
	if err := f.PostComment(t.Context(), character, "", strings.Repeat("😀", 1000)); err != nil {
		t.Error(err)
	}
	if err := f.DeleteComment(t.Context(), first.ID); err == nil || !strings.Contains(err.Error(), "Only the author") {
		t.Errorf("got %v", err)
	}
	f.switchTo(t, 3, true)
	if err := f.PostComment(t.Context(), character, first.ID, "x"); err == nil || !strings.Contains(err.Error(), "your own") {
		t.Errorf("got %v", err)
	}
	f.switchTo(t, 3, false)
	if err := f.PostComment(t.Context(), character, "", "x"); err != data.ErrNoAccount {
		t.Errorf("got %v", err)
	}
}

func TestDeleteComment(t *testing.T) {
	f, character, first := commented(t)
	f.switchTo(t, 3, true)
	for _, relay := range f.relays {
		relay.Refuse("no")
	}
	if err := f.DeleteComment(t.Context(), first.ID); err == nil || f.comments(t, character)[0].Deleted {
		t.Errorf("no relay was asked: %v", err)
	}
	for _, relay := range f.relays {
		relay.Refuse("")
	}
	kept := *f.comment(relayA, "first")
	if err := f.DeleteComment(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		return f.comment(relayA, "first") == nil && f.comment(relayB, "first") == nil && f.comment(relayC, "first") == nil
	})
	f.relays[relayB].Store(kept) // a relay that ignores the request
	own, err := f.OwnComments(t.Context())
	if err != nil || describe(own) != "first>-!" || own[0].CharacterID != character {
		t.Errorf("got %s, %v", describe(own), err)
	}
	requests := 0
	for _, e := range f.relays[relayC].Events() {
		if e.Kind == deletionKind && fmt.Sprint(e.Tags) == "[[e "+first.ID+"] [k 1111]]" {
			requests++
		}
	}
	if requests != 1 {
		t.Errorf("%d requests", requests)
	}
}

func TestLikes(t *testing.T) {
	t.Run("character", func(t *testing.T) {
		f, character, _ := commented(t)
		event := f.character(relayC, character)
		testLikes(t, f, LikeTarget{ID: character}, fmt.Sprintf("[[e %s %s %[3]s] [p %[3]s %[2]s] [a %[4]s %[2]s %[3]s] [k 31333]]", event.ID, relayC, pubkey(2), event.Address()))
	})
	t.Run("comment", func(t *testing.T) {
		f, _, first := commented(t)
		testLikes(t, f, LikeTarget{ID: first.ID, Author: first.Author}, fmt.Sprintf("[[e %s  %[2]s] [p %[2]s ] [k 1111]]", first.ID, pubkey(3)))
	})
}

func testLikes(t *testing.T, f *fixture, target LikeTarget, wantTags string) {
	check := func(target LikeTarget, liked bool, count int) {
		t.Helper()
		var got Likes
		waitFor(t, func() bool {
			got = must(f.Likes(t.Context(), target))
			return got.Count != nil && *got.Count == count
		})
		if got.Liked != liked {
			t.Errorf("got %+v", got)
		}
	}
	check(target, false, 0)
	if got, err := f.ToggleLike(t.Context(), target); err != nil || !got.Liked {
		t.Fatalf("got %+v, %v", got, err)
	}
	var tags string
	waitFor(t, func() bool {
		for _, e := range f.relays[relayA].Events() {
			if e.Kind == reactionKind {
				tags = fmt.Sprint(e.Tags)
			}
		}
		return tags != ""
	})
	if tags != wantTags {
		t.Errorf("got %s\nwant %s", tags, wantTags)
	}
	check(target, true, 1)
	waitFor(t, func() bool { return f.newest(relayB, reactionKind, "") != nil })
	kept := *f.newest(relayB, reactionKind, "")
	if got, err := f.ToggleLike(t.Context(), target); err != nil || got.Liked {
		t.Fatalf("got %+v, %v", got, err)
	}
	waitFor(t, func() bool {
		return f.newest(relayB, reactionKind, "") == nil && f.newest(relayA, reactionKind, "") == nil
	})
	f.relays[relayB].Store(kept) // a relay that ignores the request
	check(target, false, 1)
	f.relays[relayA].CantCount, f.relays[relayB].CantCount = true, true
	if got := must(f.Likes(t.Context(), target)); got.Count != nil {
		t.Errorf("got %d", *got.Count)
	}
	if _, err := f.ToggleLike(t.Context(), LikeTarget{ID: "junk"}); err == nil {
		t.Error("no error")
	}
}

func TestBlockedComments(t *testing.T) {
	f, character, comment := commented(t)
	if comment.Blocked {
		t.Error("blocked at first")
	}
	raw, err := jsonx.Marshal([]string{comment.Author})
	if err != nil {
		t.Fatal(err)
	}
	var change jsonx.Map[jsontext.Value]
	change.Set("blockedAuthors", raw)
	if _, err := f.Data.UpdatePreferences(change); err != nil {
		t.Fatal(err)
	}
	if comments := f.comments(t, character); len(comments) != 1 || !comments[0].Blocked {
		t.Errorf("got %+v", comments)
	}
	f.switchTo(t, 3, true) // who wrote it
	if comments := f.comments(t, character); len(comments) != 1 || comments[0].Blocked {
		t.Errorf("the user's own is blocked: %+v", comments)
	}
}
