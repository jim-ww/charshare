package tui

import (
	"context"
	"strings"
	"time"

	"charshare/core/data"
	"charshare/tui/ui"
)

// personaDialog lets the user choose who they play as.
type personaDialog struct {
	app               *App
	selected          func() *data.Persona
	pick              func(id string)
	search            string
	name, description string
}

// choosePersona is for new chats with a character.
func (a *App) choosePersona(characterID string) {
	a.Forget("persona/")
	a.dialogs = append(a.dialogs, &personaDialog{
		app: a, selected: func() *data.Persona { return a.selectedPersona(characterID) },
		pick: func(id string) { a.selectPersona(characterID, id) },
	})
}

func (a *App) chooseChatPersona(chatID string) {
	a.Forget("persona/")
	a.dialogs = append(a.dialogs, &personaDialog{
		app: a, selected: func() *data.Persona {
			if chat := a.chats[chatID]; chat != nil {
				return a.persona(string(chat.PersonaID))
			}
			return nil
		},
		pick: func(id string) { a.updateChat(chatID, map[string]any{"persona_id": data.Ref(id)}) },
	})
}

func (d *personaDialog) draw() {
	a := d.app
	if a.Modal("persona/dialog", 60, 28, func(c *ui.Column) {
		a.Home("persona/search")
		c.Heading(m("persona_selector_choose_heading"))
		if c.Flow().Button("persona/manage", m("persona_selector_manage"), ui.Plain) {
			a.close(d)
			a.openSettings("personas")
		}
		c.Gap(2)
		a.Edit("persona/search", c.Row(1), &d.search, ui.Field{Placeholder: m("persona_selector_search_placeholder")})
		c.Gap(1)
		selected, found := d.selected(), false
		for _, p := range a.personas {
			name := a.personaName(p)
			if !strings.Contains(strings.ToLower(name), strings.ToLower(strings.TrimSpace(d.search))) {
				continue
			}
			if !found {
				a.Home("persona/pick/" + p.ID)
			}
			found = true
			look := ui.Plain
			if p == selected {
				name, look = "✓ "+name, ui.Selected
				a.Home("persona/pick/" + p.ID)
			}
			if a.Button("persona/pick/"+p.ID, c.Row(1), name, look) {
				d.pick(p.ID)
				a.close(d)
			}
		}
		if !found {
			c.Faint(m("persona_selector_no_match"))
		}
		c.Gap(1)
		c.Faint("── " + m("persona_selector_or_create") + " ──")
		c.Gap(1)
		a.Edit("persona/name", c.Row(1), &d.name, ui.Field{Placeholder: m("persona_selector_name_placeholder")})
		c.Gap(1)
		a.Edit("persona/description", c.Row(min(max(ui.FieldHeight(d.description, c.W), 3), 8)), &d.description, ui.Field{Placeholder: m("persona_selector_description_placeholder"), Multiline: true})
		c.Gap(1)
		look := ui.Primary
		if strings.TrimSpace(d.name) == "" {
			look = ui.Disabled
		}
		flow := c.Flow()
		if flow.Button("persona/create", m("persona_selector_create_and_use"), look) {
			var created *data.Persona
			a.changePersonas(func() (err error) {
				created, err = a.Data.CreatePersona(strings.TrimSpace(d.name), strings.TrimSpace(d.description))
				return err
			}, func(err error) {
				if err != nil {
					a.notifyError(err)
					return
				}
				d.pick(created.ID)
				a.close(d)
			})
		}
		if flow.Button("persona/cancel", m("confirm_dialog_cancel"), ui.Plain) {
			a.close(d)
		}
		flow.End()
	}) {
		a.close(d)
	}
}

type profileDialog struct {
	app     *App
	pubkey  string
	profile *data.Profile
	loading bool
	search  string // for their characters
}

func (a *App) showProfile(pubkey string) {
	d := &profileDialog{app: a, pubkey: pubkey, loading: true, search: "@" + pubkey}
	a.dialogs = append(a.dialogs, d)
	a.loadFollowed()
	fetched(a, func(ctx context.Context) (*data.Profile, error) { return a.Social.Profile(ctx, pubkey) }, func(p *data.Profile, _ error) {
		if d.loading, d.profile = false, p; p == nil && pubkey == a.pubkey() {
			d.profile = a.account.Profile // which may be unknown to relays
		}
		if d.profile == nil || d.profile.Username == "" {
			return
		}
		// Someone else may have claimed the name.
		name := d.profile.Username
		fetched(a, func(ctx context.Context) (string, error) { return a.Social.FindAuthor(ctx, name) }, func(found string, _ error) {
			if found == pubkey {
				d.search = "@" + name
			}
		})
	})
}

func (d *profileDialog) draw() {
	a := d.app
	if a.Modal("profile", 70, 22, func(c *ui.Column) {
		c.Faint(m("user_profile_heading"))
		c.Gap(1)
		switch p := d.profile; {
		case d.loading:
			c.Faint(m("user_profile_loading"))
		case p == nil:
			c.Faint(m("user_profile_not_found"))
		default:
			name, initial := m("user_profile_unnamed"), d.pubkey
			if p.Username != "" {
				name, initial = "@"+p.Username, p.Username
			}
			a.avatar(c.X, c.Y, initial, p.ImageURL)
			about := &ui.Column{UI: a.UI, X: c.X + 6, Y: c.Y, W: c.W - 6}
			about.Heading(ui.OneLine(name))
			about.Faint(m("user_profile_joined") + " " + time.UnixMilli(int64(p.CreatedAt)).Format("Jan 2, 2006"))
			flow := about.Flow()
			if d.pubkey != a.pubkey() {
				label, look := m("user_profile_follow"), ui.Primary
				if a.followed[d.pubkey] {
					label, look = m("user_profile_unfollow"), ui.Plain
				}
				if flow.Button("profile/follow", label, look) {
					if !a.registered() {
						a.close(d) // as it covers the settings
					}
					a.withAccount(func() { a.toggleFollow(d.pubkey) })
				}
			}
			flow.End()
			c.Y = about.Y
			c.Gap(1)
			c.Faint(m("user_profile_description_heading"))
			description := p.Description
			if description == "" {
				description = m("user_profile_no_description")
			}
			c.Label(description)
			c.Gap(1)
			c.Faint(m("user_profile_id_heading"))
			c.Label(d.pubkey)
		}
		c.Gap(1)
		flow := c.Flow()
		if flow.Button("profile/characters", m("user_profile_characters"), ui.Plain) {
			a.close(d)
			a.visit(route{page: "characters", query: d.search})
		}
		if d.pubkey != a.pubkey() {
			label := m("tui_key_block")
			if a.isBlocked(d.pubkey) {
				label = m("char_card_unblock_author")
			}
			if flow.Button("profile/block", label, ui.Plain) {
				a.toggleBlocked(d.pubkey)
			}
		}
		if flow.Button("profile/close", m("user_profile_close"), ui.Primary) {
			a.close(d)
		}
		flow.End()
	}) {
		a.close(d)
	}
}
