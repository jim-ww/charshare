package backup

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"charshare/core/data"
	"charshare/core/nostr"
	"charshare/core/social"
	"charshare/core/store"
	"charshare/core/vault"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// newBackup has an empty store and no network.
func newBackup(t *testing.T) *Backup {
	t.Helper()
	files := must(store.OpenFile(t.TempDir()))
	t.Cleanup(func() { files.Close() })
	d := data.New(must(vault.Open(files, vault.NativeKDF)))
	offline := func() error { return errors.New("offline") }
	return &Backup{Data: d, Social: social.New(d, nostr.NewPool(nil, offline, offline))}
}

var all = []Category{Account, Characters, SavedCharacters, Personas, Chats, Preferences}

func filled(t *testing.T) *Backup {
	b := newBackup(t)
	must(b.Data.ImportAccount(`{"version":2,"nsec":"nsec1vl029mgpspedva04g90vltkh6fvh240zqtv9k0t9af8935ke9laqsnlfe5","username":"jo é","description":"hi"}`))
	must(b.Data.Personas()) // creates the automatic one
	must(b.Data.CreatePersona("Ann", "x"))
	own := must(b.Social.SaveCharacter(t.Context(), social.CharacterDraft{CharacterFields: data.CharacterFields{Name: "Own"}}, true))
	must(b.Social.KeepPublished(own.ID, true))
	must(b.Data.SaveCharacter(&data.Character{ID: "a:b", Author: "a", CharacterFields: data.CharacterFields{Name: "Saved"}}, false))
	chat := must(b.Data.CreateChat(own.ID, "Talk", ""))
	_, _, err := b.Data.AddMessage(chat.ID, data.RoleUser, "hello 😀")
	if err != nil {
		t.Fatal(err)
	}
	must(b.Data.UpdatePreferences(object{}))
	return b
}

func summarize(summaries []Summary) string {
	var out []string
	for _, s := range summaries {
		names := []string{}
		for _, c := range s.Conflicts {
			names = append(names, c.Name)
		}
		out = append(out, fmt.Sprintf("%s:%d/%d/%d%v", s.Category, s.Added, s.Updated, s.Skipped, names))
	}
	return strings.Join(out, " ")
}

func TestRoundTrip(t *testing.T) {
	from := filled(t)
	file := must(from.Export(all))
	if !strings.HasPrefix(file.Name, "charshare-export-20") || !strings.HasSuffix(file.Name, ".zip") {
		t.Errorf("got name %s", file.Name)
	}
	to := newBackup(t)
	got := summarize(must(to.Import(t.Context(), file, nil, nil)))
	if want := "preferences:0/0/0[] account:0/0/0[] characters:1/0/0[] savedCharacters:1/0/0[] personas:2/0/0[] chats:1/0/0[]"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	for _, category := range all {
		if a, b := must(from.Export([]Category{category})), must(to.Export([]Category{category})); a.Name != b.Name || !bytes.Equal(a.Data, b.Data) {
			t.Errorf("%s changed:\n%s\n%s", category, a.Data, b.Data)
		}
	}
	got = summarize(must(to.Import(t.Context(), file, nil, nil)))
	if want := "preferences:0/0/0[] account:0/0/0[] characters:0/0/1[] savedCharacters:0/1/0[] personas:0/0/2[] chats:0/0/1[]"; got != want {
		t.Errorf("again: got  %s\nwant %s", got, want)
	}
	if name := must(from.Export([]Category{Account})).Name; !strings.HasPrefix(name, "charshare-account-jo_-20") {
		t.Errorf("got name %s", name)
	}
	if own := must(to.Data.OwnCharacters()); len(own) != 1 || own[0].KeepPublished == nil || !*own[0].KeepPublished {
		t.Error("lost the setting to keep it published")
	}
}

func TestImportSome(t *testing.T) {
	from := filled(t)
	file := must(from.Export(all))
	account := must(from.Data.Identity())
	for _, c := range must(Inspect(file)) {
		want := map[Category]int{Characters: 1, SavedCharacters: 1, Personas: 2, Chats: 1}[c.Category]
		if c.Count != want || c.Category == Account && (c.PublicKey != account.Keyring.PublicKey || c.Username != "jo é") {
			t.Errorf("got %+v", c)
		}
	}
	to := newBackup(t)
	before := must(to.Data.Identity())
	got := summarize(must(to.Import(t.Context(), file, []Category{Chats, SavedCharacters}, nil)))
	if want := "savedCharacters:1/0/0[] chats:1/0/0[]"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if must(to.Data.Identity()) != before {
		t.Error("replaced the account")
	}
	if got := must(to.Import(t.Context(), file, []Category{}, nil)); len(got) > 0 {
		t.Errorf("got %+v", got)
	}
	if _, err := Inspect(File{"account.json", []byte(`{"nsec":"junk"}`)}); err == nil {
		t.Error("no error")
	}
}

func TestConflicts(t *testing.T) {
	b := filled(t)
	file := must(b.Export([]Category{Personas, Chats, Account}))
	personas := must(b.Data.Personas())
	chats, _, _ := b.Data.Chats()
	for _, p := range personas {
		must(b.Data.UpdatePersona(p.ID, p.DisplayName("jo é"), "changed"))
	}
	must(b.Data.UpdateChat(chats[0].ID, []byte(`{"name":"Renamed"}`)))
	summaries := must(b.Import(t.Context(), file, nil, nil))
	if got, want := summarize(summaries), "account:0/0/0[] personas:0/0/0[jo é Ann] chats:0/0/0[Talk]"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if must(b.Data.Personas())[1].Description != "changed" {
		t.Error("replaced without asking")
	}
	got := summarize(must(b.Import(t.Context(), file, nil, summaries[1].Conflicts[1:])))
	if want := "personas:0/1/0[]"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	personas = must(b.Data.Personas())
	if personas[0].Description != "changed" || personas[1].Description != "x" {
		t.Errorf("got %q, %q", personas[0].Description, personas[1].Description)
	}
}

func TestDetect(t *testing.T) {
	for _, test := range []struct {
		name, content, want string
	}{
		{"charshare-savedCharacters-2026-01-01.json", "[]", "savedCharacters"},
		{"charshare-characters-2026-01-01.json", "[]", "characters"},
		{"CHARSHARE-CHATS.JSON", "[]", "chats"},
		{"x.json", `[{"auto_name":true}]`, "personas"},
		{"x.json", `[{"messages":[],"character_id":""}]`, "chats"},
		{"x.json", "\uFEFF" + `[{"personality":""}]`, "characters"},
		{"x.json", `{"nsec":"x"}`, "account"},
		{"x.json", `{"theme":"x"}`, "preferences"},
		{"x.json", `{"nothing":"here"}`, "couldn't tell what kind of data this is."},
		{"x.json", `[]`, "couldn't tell what kind of data this is."},
		{"x.json", `"text"`, "couldn't tell what kind of data this is."},
		{"chats.json", `{}`, "not a valid chats export."},
		{"chats.json", `null`, "not a valid chats export."},
		{"preferences.json", `[]`, "not a valid preferences export."},
		{"chats.json", `[`, "not valid JSON."},
	} {
		p, err := parse(File{test.name, []byte(test.content)})
		got := fmt.Sprint(err)
		if err == nil {
			got = string(p.category)
		}
		if got != test.want {
			t.Errorf("%s %s: got %s, want %s", test.name, test.content, got, test.want)
		}
	}
}

func TestDamagedFiles(t *testing.T) {
	b := newBackup(t)
	archive := func(files ...string) []byte {
		var out bytes.Buffer
		w := zip.NewWriter(&out)
		for i := 0; i < len(files); i += 2 {
			must(must(w.Create(files[i])).Write([]byte(files[i+1])))
		}
		w.Close()
		return out.Bytes()
	}
	for _, file := range []File{
		{"x.zip", []byte("PK junk")}, {"chats.json", []byte("[null]")}, {"chats.json", []byte("[5]")}, {"personas.json", []byte(`[{"name":"x"}]`)},
		{"savedCharacters.json", []byte("[{}]")}, {"account.json", []byte(`{"nsec":"junk"}`)}, {"chats.json", nil},
		// Nothing is imported if a part can't be read.
		{"x.zip", archive("preferences.json", `{"theme":"dark"}`, "personas.json", `[{"id":"new","name":"x"}]`, "chats.json", "[")},
	} {
		if _, err := b.Import(t.Context(), file, nil, nil); err == nil {
			t.Errorf("%s %q: no error", file.Name, file.Data)
		}
	}
	if n := len(must(b.Data.Personas())); n != 1 {
		t.Errorf("%d personas", n)
	}
	if _, err := b.Export(nil); err == nil {
		t.Error("no error")
	}
}
