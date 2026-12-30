package tui

import (
	"context"
	"encoding/json/jsontext"
	"maps"
	"slices"
	"time"

	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/network"
	"charshare/core/social"
	"charshare/core/tokens"
	"charshare/tui/ui"
)

// saveDelay collects changes that come with every keystroke.
const saveDelay = 400 * time.Millisecond

// patch turns fields into the JSON that data takes.
func patch(fields map[string]any) (out jsonx.Map[jsontext.Value]) {
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		raw, err := jsonx.Marshal(fields[name])
		if err != nil {
			panic(err)
		}
		out.Set(name, raw)
	}
	return out
}

// apply shows a change before it's saved.
func apply(target any, fields map[string]any) {
	raw, err := jsonx.Marshal(patch(fields))
	if err == nil {
		err = jsonx.Unmarshal(raw, target)
	}
	if err != nil {
		panic(err)
	}
}

// Preferences.

func (a *App) changePreferences(fields map[string]any, change func(jsonx.Map[jsontext.Value]) (*data.Preferences, error)) {
	a.preferenceEdits++
	stored(a, func() (*data.Preferences, error) { return change(patch(fields)) }, func(p *data.Preferences, err error) {
		a.preferenceEdits--
		if err != nil {
			a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
		} else if a.preferenceEdits == 0 {
			a.showPreferences(p)
		}
	})
}

func (a *App) showPreferences(p *data.Preferences) {
	a.preferences = p
	a.Theme = ui.FindTheme(p.Theme)
}

func (a *App) set(name string, value any) {
	fields := map[string]any{name: value}
	next := *a.preferences
	apply(&next, fields)
	a.showPreferences(&next)
	a.changePreferences(fields, a.Data.UpdatePreferences)
}

// setProvider changes a setting of the active AI provider.
func (a *App) setProvider(name string, value any) {
	fields := map[string]any{name: value}
	next := *a.preferences
	apply(&next.Provider, fields)
	a.preferences = &next
	a.changePreferences(fields, a.Data.UpdateProvider)
}

// toggle adds an entry to a list, or removes it.
func toggle[T comparable](list []T, entry T) []T {
	if slices.Contains(list, entry) {
		return slices.DeleteFunc(slices.Clone(list), func(other T) bool { return other == entry })
	}
	return append(slices.Clone(list), entry)
}

func (a *App) toggleHidden(c *data.Character) {
	a.set("hiddenCharacterIds", toggle(a.preferences.HiddenCharacterIDs, c.ID))
	isHidden := func() bool { return slices.Contains(a.preferences.HiddenCharacterIDs, c.ID) }
	if name := ui.OneLine(c.Name); isHidden() {
		n := a.notify(m("char_hidden_notice", "name", name), noticeSuccess, noticeTime)
		n.label, n.do = m("author_blocked_undo"), func() {
			if isHidden() {
				a.toggleHidden(c)
			}
		}
	} else {
		a.notify(m("char_unhidden_notice", "name", name), noticeSuccess, noticeTime)
	}
}

func (a *App) isBlocked(author string) bool {
	return slices.Contains(a.preferences.BlockedAuthors, author)
}

// blocked returns the authors and tags that the user doesn't want to see.
func (a *App) blocked() []string {
	return append(slices.Clone(a.preferences.BlockedAuthors), a.preferences.BlockedTags...)
}

func (a *App) blockShortcut(author string) shortcut {
	label := m("tui_key_block")
	if a.isBlocked(author) {
		label = m("char_card_unblock_author")
	}
	return shortcut{"b", label, func() { a.toggleBlocked(author) }, ""}
}

// mention is how a user is shown to others.
func (a *App) mention(pubkey string) string { return "@" + ui.OneLine(a.username(pubkey)) }

func (a *App) toggleBlocked(author string) {
	a.set("blockedAuthors", toggle(a.preferences.BlockedAuthors, author))
	if name := a.mention(author); a.isBlocked(author) {
		n := a.notify(m("tui_blocked_author", "name", name), noticeSuccess, noticeTime)
		n.label, n.do = m("author_blocked_undo"), func() {
			if a.isBlocked(author) {
				a.toggleBlocked(author)
			}
		}
	} else {
		a.notify(m("tui_unblocked_author", "name", name), noticeSuccess, noticeTime)
	}
}

func (a *App) toggleHiddenComment(id string) {
	a.set("hiddenCommentIds", toggle(a.preferences.HiddenCommentIDs, id))
}

// Network access.

const networkKey = "charshare:tui-network"

type networkSettings struct {
	network.Settings
	Chosen bool `json:"chosen"` // by the user
}

func (a *App) loadNetwork() (networkSettings, error) {
	var out networkSettings
	_, err := a.Vault.Get(networkKey, &out)
	switch out.Mode {
	case network.Offline, network.Download, network.Full:
	default:
		out = networkSettings{Settings: network.Settings{Mode: network.Offline}}
	}
	return out, err
}

func (a *App) useNetwork(s networkSettings) {
	a.network = s
	a.policy.Set(s.Settings)
}

func (a *App) setNetwork(s network.Settings) {
	next := networkSettings{s, true}
	more := a.network.Mode == network.Offline && s.Mode != network.Offline
	a.useNetwork(next)
	a.save(func() error { return a.Vault.Set(networkKey, next) }, nil)
	a.pictures.retry()
	if more {
		a.showAccount(*a.account)
		a.refresh()
	}
}

// Where the app starts, and how it looks.

const viewKey = "charshare:tui-view"

type viewSettings struct {
	Start string `json:"start"` // "characters", "chats", or "" for where the user left
	Page  string `json:"page"`  // shown last
	Chat  string `json:"chat"`

	PlainKeys    bool `json:"plainKeys"` // no vim keys in text fields
	MovingBlocks bool `json:"movingBlocks"`
	HideChats    bool `json:"hideChats"` // the list, next to a chat
}

func (a *App) changeView(change func(*viewSettings)) {
	next := a.view
	if change(&next); next == a.view {
		return
	}
	a.useView(next)
	a.save(func() error { return a.Vault.Set(viewKey, next) }, nil)
}

func (a *App) useView(v viewSettings) {
	a.view = v
	a.Vim, a.MovingBlocks = !v.PlainKeys, v.MovingBlocks
}

func (a *App) startRoute() route {
	page := a.view.Start
	if page == "" {
		page = a.view.Page
	}
	if page != "chats" {
		return route{page: "characters"}
	}
	r := route{page: page}
	if a.view.Start == "" && a.chats[a.view.Chat] != nil {
		r.id = a.view.Chat
	}
	return r
}

func (a *App) rememberRoute(r route) {
	if r.page == "characters" || r.page == "chats" {
		a.changeView(func(v *viewSettings) { v.Page, v.Chat = r.page, r.id })
	}
}

// Account.

func (a *App) registered() bool { return a.account != nil && a.account.Registered }

func (a *App) pubkey() string {
	if a.account == nil {
		return ""
	}
	return a.account.Keyring.PublicKey
}

// withAccount does something that guests can't. They get to where they can make
// an account, after which it's done.
func (a *App) withAccount(do func()) {
	if a.registered() {
		do()
		return
	}
	a.openSettings("account")
	a.menu.then = do
}

func (a *App) showAccount(account data.Account) {
	if a.backupNotice != nil && account.Keyring.PublicKey != a.pubkey() {
		a.dismiss(a.backupNotice) // it's about another account
	}
	a.account, a.profileSynced = &account, false
	if a.stopProfile != nil {
		a.stopProfile()
		a.stopProfile = nil
	}
	if !account.Registered || a.policy.Allow(network.Read) != nil {
		return
	}
	following, stop := context.WithCancel(a.ctx)
	a.stopProfile = stop
	go a.Social.FollowProfile(following, func(u social.ProfileUpdate) {
		a.Do(func() {
			if following.Err() != nil {
				return
			}
			a.account.Profile, a.profileSynced = u.Profile, true
			if u.RenamedFrom != "" {
				n := a.notify(m("account_renamed", "from", u.RenamedFrom, "to", u.Profile.Username), noticeWarning, 0)
				n.label, n.do = m("account_renamed_action"), func() { a.openSettings("account") }
			}
		})
	})
}

// userNames gets usernames of others, and returns the one to show for now.
func (a *App) username(pubkey string) string {
	if pubkey == a.pubkey() && a.account.Profile != nil && a.account.Profile.Username != "" {
		return a.account.Profile.Username
	}
	name, known := a.names[pubkey]
	if !known {
		a.names[pubkey] = ""
		fetched(a, func(ctx context.Context) (*data.Profile, error) { return a.Social.Profile(ctx, pubkey) }, func(p *data.Profile, err error) {
			if p != nil {
				a.names[pubkey] = p.Username
			}
		})
	}
	if name == "" {
		return pubkey[:min(8, len(pubkey))] + "…"
	}
	return name
}

func (a *App) loadFollowed() {
	me := a.pubkey()
	if me == "" || a.followedFor == me {
		return
	}
	a.followedFor = me
	change := a.followedChange
	fetched(a, a.Social.Following, func(keys []string, err error) {
		switch {
		case a.followedFor != me:
		case err != nil:
			a.followedFor = "" // try again next time
		case change == a.followedChange:
			a.showFollowed(keys)
		}
	})
}

func (a *App) showFollowed(keys []string) {
	a.followed = map[string]bool{}
	for _, key := range keys {
		a.followed[key] = true
	}
}

func (a *App) toggleFollow(pubkey string) {
	a.followedChange++
	change, follow := a.followedChange, !a.followed[pubkey]
	a.followed[pubkey] = follow
	fetched(a, func(ctx context.Context) ([]string, error) {
		if follow {
			return a.Social.Follow(ctx, pubkey)
		}
		return a.Social.Unfollow(ctx, pubkey)
	}, func(keys []string, err error) {
		if err != nil {
			a.followed[pubkey] = !follow
			a.notifyError(err)
		} else if change == a.followedChange {
			a.showFollowed(keys)
		}
	})
}

// Personas.

func (a *App) persona(id string) *data.Persona {
	for _, p := range a.personas {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (a *App) personaName(p *data.Persona) string {
	username := ""
	if a.account != nil && a.account.Profile != nil {
		username = a.account.Profile.Username
	}
	return p.DisplayName(username)
}

// selectedPersona is the one last used with a character, or the first.
func (a *App) selectedPersona(characterID string) *data.Persona {
	if p := a.persona(a.preferences.PersonaSelections[characterID]); p != nil {
		return p
	}
	if len(a.personas) > 0 {
		return a.personas[0]
	}
	return nil
}

func (a *App) selectPersona(characterID, id string) {
	selections := maps.Clone(a.preferences.PersonaSelections)
	if selections == nil {
		selections = map[string]string{}
	}
	selections[characterID] = id
	a.set("personaSelections", selections)
}

// changePersonas makes a change and shows all of them again.
func (a *App) changePersonas(change func() error, done func(error)) {
	stored(a, func() ([]*data.Persona, error) {
		if err := change(); err != nil {
			return nil, err
		}
		return a.Data.Personas()
	}, func(all []*data.Persona, err error) {
		if err == nil {
			a.personas = all
		}
		done(err)
	})
}

// Characters.

func (a *App) ownCharacter(id string) *data.OwnCharacter {
	for _, own := range a.own {
		if own.ID == id {
			return own
		}
	}
	return nil
}

func (a *App) isLocalOnly(id string) bool {
	own := a.ownCharacter(id)
	return own != nil && !own.Published
}

// isOwn is also true for restored characters of another account.
func (a *App) isOwn(id string) bool {
	own := a.ownCharacter(id)
	return own != nil && own.Character != nil
}

func (a *App) showOwn(own *data.OwnCharacter) {
	for i := range a.own {
		if a.own[i].ID == own.ID {
			a.own[i] = own
			return
		}
	}
	a.own = append(a.own, own)
}

func (a *App) savedCharacter(id string) *data.SavedCharacter {
	for _, saved := range a.saved {
		if saved.Character.ID == id {
			return saved
		}
	}
	return nil
}

func (a *App) saveCharacter(c *data.Character, auto bool) {
	before := a.savedCharacter(c.ID)
	shown := &data.SavedCharacter{Character: c, Auto: auto && (before == nil || before.Auto)}
	a.showSaved(shown)
	stored(a, func() (*data.SavedCharacter, error) { return a.Data.SaveCharacter(c, auto) }, func(saved *data.SavedCharacter, err error) {
		if err != nil {
			a.notifyError(err)
			saved = before
		}
		if a.savedCharacter(c.ID) != shown {
			return // changed again since
		}
		if a.unshowSaved(c.ID); saved != nil {
			a.saved = append(a.saved, saved)
		}
	})
}

func (a *App) showSaved(saved *data.SavedCharacter) {
	a.unshowSaved(saved.Character.ID)
	a.saved = append(a.saved, saved)
}

func (a *App) unshowSaved(id string) {
	a.saved = slices.DeleteFunc(a.saved, func(s *data.SavedCharacter) bool { return s.Character.ID == id })
}

// toggleSaved saves a copy, or removes it. If it may be the last one, the user
// has to confirm that.
func (a *App) toggleSaved(c *data.Character) {
	if a.savedCharacter(c.ID) == nil {
		a.saveCharacter(c, false)
		return
	}
	remove := func() {
		before := a.savedCharacter(c.ID)
		a.unshowSaved(c.ID)
		stored(a, func() (struct{}, error) { return struct{}{}, a.Data.RemoveSavedCharacter(c.ID) }, func(_ struct{}, err error) {
			if err == nil {
				return
			}
			a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
			if before != nil && a.savedCharacter(c.ID) == nil {
				a.showSaved(before)
			}
		})
	}
	if c.Deleted {
		a.ask(m("char_detail_unsave_deleted_confirm_title"), m("char_detail_unsave_deleted_confirm_message"), m("char_card_unsave"), true, remove)
		return
	}
	fetched(a, func(ctx context.Context) (*data.Character, error) { return a.Social.Character(ctx, c.ID) }, func(published *data.Character, _ error) {
		if published == nil {
			a.ask(m("char_detail_unsave_unreachable_confirm_title"), m("char_detail_unsave_unreachable_confirm_message"), m("char_card_unsave"), true, remove)
			return
		}
		remove()
	})
}

func (a *App) syncCharacters() {
	go a.Social.SyncCharacters(a.ctx, func(own *data.OwnCharacter) { a.Do(func() { a.showOwn(own) }) })
}

// character returns what is known about a character without asking relays.
func (a *App) character(id string) *data.Character {
	if own := a.ownCharacter(id); own != nil && own.Character != nil {
		return own.Character
	}
	if c := a.cache[id]; c != nil {
		return c
	}
	if saved := a.savedCharacter(id); saved != nil {
		return saved.Character
	}
	return nil
}

// followCharacter reports the published version, or nil if no relay has it,
// and later ones until stop is called.
func (a *App) followCharacter(id string, update func(*data.Character)) (stop func()) {
	following, stop := context.WithCancel(a.ctx)
	go func() {
		err := a.Social.FollowCharacter(following, id, func(u social.CharacterUpdate) {
			a.Do(func() {
				if following.Err() != nil {
					return
				}
				if c := u.Character; c != nil {
					if own := a.ownCharacter(id); own != nil && own.Published && (own.Character == nil || c.UpdatedAt > own.Character.UpdatedAt) {
						next := *own
						next.Character = c
						a.showOwn(&next)
					}
					if saved := a.savedCharacter(id); saved != nil && c.UpdatedAt > saved.Character.UpdatedAt {
						saved.Character = c
					}
				}
				update(u.Character)
			})
		})
		if err != nil && following.Err() == nil {
			a.Do(func() { update(nil) })
		}
	}()
	return stop
}

// characterLoad is the search for a character that a chat refers to.
type characterLoad struct {
	timeout time.Duration
	stop    func()
	failed  bool
}

const loadTimeout = 8 * time.Second

func (a *App) needCharacter(id string) {
	if a.cache[id] == nil && a.loads[id] == nil && !a.isOwn(id) {
		a.loadCharacter(id, loadTimeout)
	}
}

func (a *App) loadCharacter(id string, timeout time.Duration) {
	if old := a.loads[id]; old != nil {
		old.stop()
	}
	load := &characterLoad{timeout: timeout}
	a.loads[id] = load
	load.stop = a.followCharacter(id, func(c *data.Character) {
		if c != nil {
			a.cache[id] = c
		}
		load.failed = a.character(id) == nil
	})
	time.AfterFunc(timeout, func() {
		load.stop()
		a.Do(func() { load.failed = a.character(id) == nil })
	})
}

// characterTokens estimates how much of the context each field takes.
type characterTokens struct {
	Description, Personality, Scenario, SystemPrompt, FirstMessage, Greetings, Dialogues, Total int
}

func countTokens(c *data.CharacterFields) (n characterTokens) {
	count := func(into *int, texts ...string) {
		for _, text := range texts {
			got := tokens.Count(text)
			*into += got
			n.Total += got
		}
	}
	count(&n.Description, c.Description)
	count(&n.Personality, c.Personality)
	count(&n.Scenario, c.Scenario)
	count(&n.SystemPrompt, c.SystemPrompt)
	count(&n.FirstMessage, c.FirstMessage)
	count(&n.Greetings, c.AlternateGreetings...)
	count(&n.Dialogues, c.ExampleDialogues...)
	return n
}

// tokensOf returns zeros until they are counted.
func (a *App) tokensOf(c *data.Character) characterTokens {
	n, known := a.counts[c]
	if !known {
		if len(a.counts) > 5000 {
			clear(a.counts)
		}
		a.counts[c] = n
		fields := c.CharacterFields
		fetched(a, func(context.Context) (characterTokens, error) { return countTokens(&fields), nil }, func(n characterTokens, _ error) {
			a.counts[c] = n
		})
	}
	return n
}
