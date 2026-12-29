package social

import (
	"encoding/json/jsontext"
	"fmt"
	"os"
	"strings"
	"testing"

	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/nip19"
	"charshare/core/nostr"
)

// publishAs stores a character, first published at one time and changed at
// another.
func (f *fixture) publishAs(relay string, author byte, name string, published, changed int64, edit func(*data.Character)) string {
	c := &data.Character{ID: data.CharacterID(pubkey(author), strings.ReplaceAll(name, " ", "-")), CreatedAt: data.Time(published) * 1000}
	c.Name = name
	if edit != nil {
		edit(c)
	}
	t := must(characterTemplate(c))
	t.CreatedAt = changed
	f.relays[relay].Store(signed(author, t))
	return c.ID
}

func names(characters []*data.Character) string {
	var out []string
	for _, c := range characters {
		out = append(out, c.Name)
	}
	return strings.Join(out, ",")
}

func ignore(*data.Character) {}

func (f *fixture) prefer(name string, value any) {
	var patch jsonx.Map[jsontext.Value]
	patch.Set(name, must(jsonx.Marshal(value)))
	must(f.Data.UpdatePreferences(patch))
}

func TestBrowseReturnsEverythingOnce(t *testing.T) {
	f := newFixture(t)
	want := map[string]bool{}
	add := func(relay string, n int, at int64) {
		name := fmt.Sprintf("%s%d", relay[6:7], n)
		want[name] = true
		f.publishAs(relay, 2, name, at, at, nil)
	}
	// A busy relay, and one whose few characters are much older.
	for i := range 130 {
		add(relayA, i, 100_000-int64(i))
	}
	for i := range 50 {
		add(relayB, i, 90_000-int64(i)*1000)
	}
	// More in one second than fit in a page.
	for i := range 35 {
		add(relayA, 1000+i, 50_000)
	}
	f.publishAs(relayB, 2, "a5", 99_995, 99_995, nil) // on both
	seen := map[string]bool{}
	emitted := 0
	page, err := f.Browse(t.Context(), false, func(*data.Character) { emitted++ })
	for pages := 0; ; pages++ {
		if err != nil || pages > 50 {
			t.Fatalf("page %d: %v", pages, err)
		}
		if page.More && len(page.Characters) != pageSize {
			t.Errorf("page %d has %d", pages, len(page.Characters))
		}
		for _, c := range page.Characters {
			if seen[c.Name] {
				t.Errorf("%s twice", c.Name)
			}
			seen[c.Name] = true
		}
		if pages == 0 && (names(page.Characters[:3]) != "a0,a1,a2" || emitted < pageSize) {
			t.Errorf("got %s, %d emitted", names(page.Characters), emitted)
		}
		if !page.More {
			break
		}
		page, err = f.BrowseMore(t.Context())
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("missing %s", name)
		}
	}
}

func TestBrowse(t *testing.T) {
	f := newFixture(t)
	f.publishAs(relayA, 2, "old edited", 10, 500, nil)
	f.publishAs(relayA, 2, "new", 400, 400, nil)
	f.publishAs(relayA, 3, "blocked author", 300, 300, nil)
	f.publishAs(relayA, 2, "blocked tag", 300, 300, func(c *data.Character) { c.Tags = []string{"gore"} })
	f.publishAs(relayA, 2, "gone", 300, 300, nil)
	f.publishAs(relayB, 2, "gone", 300, 301, func(c *data.Character) { c.Deleted = true })
	f.relays[relayA].Store(signed(2, nostr.Template{Kind: characterKind, CreatedAt: 600, Content: "junk", Tags: []nostr.Tag{{"d", "junk"}}}))
	f.prefer("blockedAuthors", []string{pubkey(3)})
	f.prefer("blockedTags", []string{"gore"})
	page := must(f.Browse(t.Context(), false, ignore))
	if got := names(page.Characters); got != "new,old edited" || page.More {
		t.Errorf("got %s, more %v", got, page.More)
	}
	page = must(f.Browse(t.Context(), true, ignore))
	if got := names(page.Characters); got != "old edited,new" || page.More {
		t.Errorf("got %s, more %v", got, page.More)
	}
	f.relays[relayA].SetDown(true)
	page = must(f.Browse(t.Context(), false, ignore))
	if got := names(page.Characters); got != "" || page.More {
		t.Errorf("got %s, more %v", got, page.More)
	}
	f.relays[relayB].SetDown(true)
	if _, err := f.Browse(t.Context(), false, ignore); err == nil {
		t.Error("no error")
	}
}

// The web app filters its lists itself, and has to pass this as well (see
// isCharacterBlocked in frontend/src/lib/state/preferences.svelte.ts).
func TestBlocked(t *testing.T) {
	file, err := os.ReadFile("testdata/blocked.json")
	if err != nil {
		t.Fatal(err)
	}
	var tests []struct {
		Author  string   `json:"author"`
		Tags    []string `json:"tags"`
		Blocked bool     `json:"blocked"`
	}
	if err := jsonx.Unmarshal(file, &tests); err != nil {
		t.Fatal(err)
	}
	preferences := &data.Preferences{BlockedAuthors: []string{"them"}, BlockedTags: []string{"horror"}}
	for _, test := range tests {
		c := &data.Character{Author: test.Author, CharacterFields: data.CharacterFields{Tags: test.Tags}}
		if got := Blocked(c, preferences, "me"); got != test.Blocked {
			t.Errorf("%s %v: got %v", test.Author, test.Tags, got)
		}
	}
}

// The web app matches words itself while typing, and has to pass this as well
// (see matchesQuery in frontend/src/lib/state/search.svelte.ts).
func TestMatches(t *testing.T) {
	file, err := os.ReadFile("testdata/matches.json")
	if err != nil {
		t.Fatal(err)
	}
	var tests []struct {
		Name    string   `json:"name"`
		Tags    []string `json:"tags"`
		Words   string   `json:"words"`
		Matches bool     `json:"matches"`
	}
	if err := jsonx.Unmarshal(file, &tests); err != nil {
		t.Fatal(err)
	}
	for _, test := range tests {
		c := &data.Character{CharacterFields: data.CharacterFields{Name: test.Name, Tags: test.Tags}}
		if got := Matches(c, strings.Fields(test.Words)); got != test.Matches {
			t.Errorf("%s %v, %q: got %v", test.Name, test.Tags, test.Words, got)
		}
	}
}

func TestSearch(t *testing.T) {
	f := newFixture(t)
	f.publishAs(relayA, 2, "Aria the Elf", 30, 30, func(c *data.Character) { c.Tags = []string{"Fantasy", "Female"} })
	bob := f.publishAs(relayB, 2, "Bob", 20, 20, func(c *data.Character) { c.Tags = []string{"fantasy", "aria"} })
	f.publishAs(relayA, 3, "Bob fork", 10, 10, func(c *data.Character) { c.ForkedFrom = data.Ref(bob) })
	npub := must(nip19.EncodePublicKeyHex(pubkey(2)))
	f.relays[relayA].Store(signed(3, nostr.Template{Kind: usernameKind, CreatedAt: 1, Tags: []nostr.Tag{{"d", "carol"}}, Content: `{"claimed_at":1,"deleted":false}`}))
	// Someone claims another's key as their name.
	f.relays[relayA].Store(signed(3, nostr.Template{Kind: usernameKind, CreatedAt: 1, Tags: []nostr.Tag{{"d", npub}}, Content: `{"claimed_at":1,"deleted":false}`}))
	for _, test := range []struct {
		query string
		tags  []string
		want  string
	}{
		{"aria", nil, "Aria the Elf,Bob"}, {"ARIA elf", nil, "Aria the Elf"}, {"aria", []string{"Fantasy"}, "Aria the Elf,Bob"},
		{"", []string{"Female"}, "Aria the Elf"}, {"bob", nil, "Bob,Bob fork"}, {"nothing", nil, ""}, {"  ", nil, ""}, {"!", nil, ""},
		{"@" + pubkey(2), []string{"ignored"}, "Aria the Elf,Bob"}, {"@" + npub, nil, "Aria the Elf,Bob"}, {"@Carol", nil, "Bob fork"},
		{"@nobody", nil, ""}, {"@", nil, ""}, {"fork:" + bob, nil, "Bob fork"}, {"fork:x", nil, ""},
		{"aria -female", nil, "Bob"}, {"aria", []string{"-Female"}, "Bob"}, {"aria -aria", nil, "Aria the Elf"}, {"-fantasy", nil, ""}, {"bob -", nil, ""},
	} {
		got, err := f.Search(t.Context(), test.query, test.tags)
		if err != nil || names(got) != test.want {
			t.Errorf("%q %v: got %q, %v, want %q", test.query, test.tags, names(got), err, test.want)
		}
	}
	f.relays[relayA].SetDown(true)
	f.relays[relayB].SetDown(true)
	if _, err := f.Search(t.Context(), "aria", nil); err == nil {
		t.Error("no error")
	}
}
