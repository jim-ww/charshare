// Package backup exports and imports everything a user has, as JSON files that
// are bundled in a ZIP if there is more than one.
package backup

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/jsonx"
	"charshare/core/social"
)

type Category string

const (
	Account         Category = "account"
	Characters      Category = "characters"
	SavedCharacters Category = "savedCharacters"
	Personas        Category = "personas"
	Chats           Category = "chats"
	Preferences     Category = "preferences"
)

type File struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

// Backup reads and writes the user's data.
type Backup struct {
	Data   *data.Data
	Social *social.Client
}

type object = jsonx.Map[jsontext.Value]

var unsafeInFilename = regexp.MustCompile(`[^a-zA-Z0-9-_]+`)

func fileName(what, extension string) string {
	return "charshare-" + what + "-" + time.Now().UTC().Format(time.DateOnly) + extension
}

// Export returns a JSON file, or a ZIP for more than one category.
func (b *Backup) Export(categories []Category) (File, error) {
	var files []File
	for _, category := range categories {
		content, err := b.export(category)
		if err != nil {
			return File{}, err
		}
		what := string(category)
		if category == Account {
			account, err := b.Data.Identity()
			if err != nil {
				return File{}, err
			}
			if account.Profile != nil && account.Profile.Username != "" {
				what += "-" + unsafeInFilename.ReplaceAllString(strings.TrimSpace(account.Profile.Username), "_")
			}
		}
		files = append(files, File{fileName(what, ".json"), content})
	}
	switch len(files) {
	case 0:
		return File{}, errors.New("nothing to export")
	case 1:
		return files[0], nil
	}
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, file := range files {
		w, err := archive.CreateHeader(&zip.FileHeader{Name: file.Name, Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return File{}, err
		}
		if _, err := w.Write(file.Data); err != nil {
			return File{}, err
		}
	}
	if err := archive.Close(); err != nil {
		return File{}, err
	}
	return File{fileName("export", ".zip"), out.Bytes()}, nil
}

func (b *Backup) export(category Category) ([]byte, error) {
	var content any
	var err error
	switch category {
	case Account:
		text, err := b.Data.ExportAccount()
		return []byte(text), err
	case Characters:
		content, err = b.ownCharacters()
	case SavedCharacters:
		var saved []*data.SavedCharacter
		saved, err = b.Data.SavedCharacters()
		characters := []*data.Character{}
		for _, s := range saved {
			characters = append(characters, s.Character)
		}
		content = characters
	case Personas:
		content, err = b.Data.Personas()
	case Chats:
		content, _, err = b.Data.Chats()
	case Preferences:
		content, err = b.Data.Preferences()
	default:
		err = fmt.Errorf("unknown category %q", category)
	}
	if err != nil {
		return nil, err
	}
	return jsonx.MarshalIndent(content)
}

const keepPublishedField = "keep_published"

// ownCharacters adds a setting that isn't part of published characters.
func (b *Backup) ownCharacters() ([]object, error) {
	all, err := b.Data.OwnCharacters()
	if err != nil {
		return nil, err
	}
	out := []object{}
	for _, own := range all {
		if own.Character == nil {
			continue
		}
		raw, err := jsonx.Marshal(own.Character)
		if err != nil {
			return nil, err
		}
		var fields object
		if err := jsonx.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		keep := own.KeepPublished != nil && *own.KeepPublished
		fields.Set(keepPublishedField, jsontext.Value(fmt.Sprint(keep)))
		out = append(out, fields)
	}
	return out, nil
}

// Item is one of the things in a backup.
type Item struct {
	Category Category `json:"category"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
}

// Summary tells what happened with a category. The numbers are zero for the
// account and preferences, which aren't lists.
type Summary struct {
	Category  Category `json:"category"`
	Added     int      `json:"added"`
	Updated   int      `json:"updated"`
	Skipped   int      `json:"skipped"`   // as they are the same here
	Conflicts []Item   `json:"conflicts"` // not imported, as they differ from what is here
}

// Contents tells what a backup has of a category.
type Contents struct {
	Category Category `json:"category"`
	Count    int      `json:"count"` // 0 for the account and preferences
	// Of the account.
	PublicKey string `json:"publicKey,omitzero"`
	Username  string `json:"username,omitzero"`
}

// Inspect tells what is in a backup, for the user to choose from.
func Inspect(file File) ([]Contents, error) {
	parts, err := read(file)
	if err != nil {
		return nil, err
	}
	var out []Contents
	for _, p := range parts {
		contents := Contents{Category: p.category, Count: len(p.items)}
		if p.category == Account {
			account, err := identity.ParseBackup(string(p.raw))
			if err != nil {
				return nil, err
			}
			contents.PublicKey = account.Keyring.PublicKey
			if account.ProfileFields != nil {
				contents.Username = account.ProfileFields.Username
			}
		}
		if i := slices.IndexFunc(out, func(c Contents) bool { return c.Category == p.category }); i >= 0 {
			out[i].Count += contents.Count
			continue
		}
		out = append(out, contents)
	}
	return out, nil
}

// Import adds what a backup has, or only some categories of it. It leaves
// conflicting items alone, for the caller to ask the user about and import
// again with only those, which replaces what is here.
func (b *Backup) Import(ctx context.Context, file File, only []Category, replace []Item) ([]Summary, error) {
	parts, err := read(file)
	if err != nil {
		return nil, err
	}
	summaries := []Summary{}
	for _, p := range parts {
		if only != nil && !slices.Contains(only, p.category) {
			continue
		}
		summary, err := b.restore(ctx, p, replace)
		if err != nil {
			return summaries, err
		}
		if summary != nil {
			summaries = append(summaries, *summary)
		}
	}
	return summaries, nil
}

// read returns the parts of a backup in the order to restore them.
func read(file File) ([]*part, error) {
	files := []File{file}
	if bytes.HasPrefix(file.Data, []byte("PK")) {
		var err error
		if files, err = unpack(file.Data); err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
	}
	var parts []*part
	for _, file := range files {
		p, err := parse(file)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		parts = append(parts, p)
	}
	// The preferences have the relays that others need, and the account decides
	// whose characters are the user's.
	order := []Category{Preferences, Account}
	slices.SortStableFunc(parts, func(a, b *part) int {
		rank := func(c Category) int { return (slices.Index(order, c) + len(order) + 1) % (len(order) + 1) }
		return cmp.Compare(rank(a.category), rank(b.category))
	})
	return parts, nil
}

// maxUnpacked is far more than anyone has, but stops files made to fill the
// memory.
const maxUnpacked = 1 << 30

func unpack(packed []byte) ([]File, error) {
	archive, err := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	if err != nil {
		return nil, err
	}
	var files []File
	left := int64(maxUnpacked)
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		r, err := entry.Open()
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(io.LimitReader(r, left+1))
		r.Close()
		if err != nil {
			return nil, err
		}
		if left -= int64(len(content)); left < 0 {
			return nil, errors.New("the file is too large")
		}
		files = append(files, File{entry.Name, content})
	}
	return files, nil
}

// part is a parsed file, checked before anything gets changed.
type part struct {
	category Category
	raw      []byte
	items    []jsontext.Value // for lists
	fields   object           // for preferences
}

func parse(file File) (*part, error) {
	raw := bytes.TrimPrefix(file.Data, []byte("\uFEFF"))
	if !jsontext.Value(raw).IsValid(jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true)) {
		return nil, errors.New("not valid JSON.")
	}
	p := &part{raw: raw}
	isList := jsonx.Unmarshal(raw, &p.items) == nil && p.items != nil
	isObject := !isList && jsonx.Unmarshal(raw, &p.fields) == nil && p.fields.Len() > 0
	p.category = detect(file.Name, p)
	switch p.category {
	case "":
		return nil, errors.New("couldn't tell what kind of data this is.")
	case Account:
	case Preferences:
		if !isObject {
			return nil, errors.New("not a valid preferences export.")
		}
	default:
		if !isList {
			return nil, fmt.Errorf("not a valid %s export.", p.category)
		}
	}
	return p, nil
}

// detect goes by the name that Export gives, and otherwise by the content.
func detect(name string, p *part) Category {
	name = strings.ToLower(name)
	// "savedCharacters" also contains "characters".
	for _, category := range []Category{SavedCharacters, Preferences, Characters, Personas, Account, Chats} {
		if strings.Contains(name, strings.ToLower(string(category))) {
			return category
		}
	}
	fields := p.fields
	if len(p.items) > 0 {
		jsonx.Unmarshal(p.items[0], &fields)
	}
	has := func(names ...string) bool {
		return !slices.ContainsFunc(names, func(name string) bool {
			_, ok := fields.Get(name)
			return !ok
		})
	}
	switch {
	case p.items == nil && has("nsec"):
		return Account
	case p.items == nil && (has("providerConfigs") || has("theme")):
		return Preferences
	case p.items == nil:
		return ""
	case has("auto_name"):
		return Personas
	case has("messages", "character_id"):
		return Chats
	case has("system_prompt") || has("personality"):
		// Saved ones look the same.
		return Characters
	}
	return ""
}

// restore returns nil if there was nothing to do.
func (b *Backup) restore(ctx context.Context, p *part, replace []Item) (*Summary, error) {
	summary := &Summary{Category: p.category, Conflicts: []Item{}}
	switch p.category {
	case Account:
		if replace != nil {
			return nil, nil
		}
		_, err := b.Data.ImportAccount(string(p.raw))
		return summary, err
	case Preferences:
		if replace != nil {
			return nil, nil
		}
		_, err := b.Data.ImportPreferences(p.fields)
		return summary, err
	}
	account, err := b.Data.Identity()
	if err != nil {
		return nil, err
	}
	username := ""
	if account.Profile != nil {
		username = account.Profile.Username
	}
	var (
		items      []Item
		characters []social.ImportedCharacter
		restores   []func(*data.Data) (data.Restored, error)
		invalid    error // keeps the items after it from being restored
	)
	for _, raw := range p.items {
		item := Item{Category: p.category}
		character := social.ImportedCharacter{}
		var add func(*data.Data) (data.Restored, error)
		switch p.category {
		case Characters, SavedCharacters:
			var c data.Character
			var own struct {
				KeepPublished bool `json:"keep_published"`
			}
			invalid = jsonx.Unmarshal(raw, &c)
			jsonx.Unmarshal(raw, &own)
			item.ID, item.Name = c.ID, c.Name
			character = social.ImportedCharacter{Character: &c, KeepPublished: own.KeepPublished}
			add = func(d *data.Data) (data.Restored, error) { return social.ImportSavedCharacter(d, &c) }
		case Personas:
			var persona data.Persona
			invalid = jsonx.Unmarshal(raw, &persona)
			item.ID, item.Name = persona.ID, persona.DisplayName(username)
			add = func(d *data.Data) (data.Restored, error) { return d.RestorePersona(&persona, replace != nil) }
		case Chats:
			var chat data.Chat
			invalid = jsonx.Unmarshal(raw, &chat)
			item.ID, item.Name = chat.ID, chat.Name
			add = func(d *data.Data) (data.Restored, error) { return d.RestoreChat(&chat, replace != nil) }
		}
		if invalid == nil && item.ID == "" {
			invalid = errors.New("the backup has an item without an ID")
		}
		if invalid != nil {
			break
		}
		if replace != nil && !slices.ContainsFunc(replace, func(r Item) bool { return r.Category == item.Category && r.ID == item.ID }) {
			continue
		}
		items, characters, restores = append(items, item), append(characters, character), append(restores, add)
	}
	var results []data.Restored
	if p.category == Characters {
		results, err = b.Social.ImportCharacters(ctx, characters, replace != nil)
	} else {
		err = b.Data.Batch(func(d *data.Data) error {
			for _, restore := range restores {
				result, err := restore(d)
				if err != nil {
					return err
				}
				results = append(results, result)
			}
			return nil
		})
	}
	if err = cmp.Or(err, invalid); err != nil {
		return nil, err
	}
	for i, result := range results {
		switch result {
		case data.Added:
			summary.Added++
		case data.Updated:
			summary.Updated++
		case data.Skipped:
			summary.Skipped++
		case data.Conflict:
			summary.Conflicts = append(summary.Conflicts, items[i])
		}
	}
	if replace != nil && len(items) == 0 {
		return nil, nil
	}
	return summary, nil
}
