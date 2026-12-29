package tui

import (
	"context"
	"strings"

	"charshare/core/backup"
	"charshare/core/data"
	"charshare/core/identity"
	"charshare/core/network"
	"charshare/tui/ui"
)

type accountForm struct {
	view      string // "", "login" or "create" for guests
	editing   bool
	fields    identity.ProfileFields
	saving    bool
	failure   string
	switching bool
	key       string
	busy      bool
	keyError  string
	imported  bool
}

func (s *settings) drawAccount(c *ui.Column) {
	a, f := s.app, &s.account
	switch {
	case !a.registered() && f.view == "":
		c.Gap(2)
		c.Heading(m("account_tab_choice_heading"))
		c.Faint(m("account_tab_choice_body"))
		c.Gap(1)
		if s.button(c, "create", m("account_tab_create_account"), ui.Primary) {
			f.view, f.fields, f.failure = "create", identity.ProfileFields{}, ""
			a.Forget("settings/profile/")
			a.Focus("settings/profile/username")
		}
		c.Gap(1)
		if s.button(c, "login", m("account_tab_login_button"), ui.Plain) {
			f.view, f.keyError, f.imported = "login", "", false
			a.Focus("settings/key")
		}
	case !a.registered():
		if s.button(c, "back", m("account_tab_back"), ui.Ghost) {
			f.view = ""
		}
		c.Gap(1)
		if f.view == "create" {
			c.Heading(m("account_tab_create_heading"))
			c.Faint(m("tui_create_account_public"))
			c.Gap(1)
			s.drawProfileForm(c, m("account_tab_create_account"), m("account_tab_creating"), nil, func(fields identity.ProfileFields) {
				fetched(a, func(ctx context.Context) (data.Account, error) { return a.Social.Register(ctx, fields) }, func(account data.Account, err error) {
					if f.saving = false; err != nil {
						f.failure = problem(err)
						return
					}
					f.view = ""
					a.showAccount(account)
					a.profileSynced = true
					n := a.notify(m("account_tab_publish_backup_notice"), noticeWarning, 0)
					n.label, n.do = m("tui_save_account_backup"), func() { a.exportData(backup.Account) }
					n.stays, a.backupNotice = true, n
					if s.then != nil {
						if a.menu == s {
							a.menu = nil
						}
						s.then()
						s.then = nil
					}
				})
			})
			return
		}
		c.Heading(m("account_tab_login_heading"))
		s.drawLogin(c)
		c.Gap(1)
		c.Heading(m("account_tab_guest_heading"))
		c.Faint(m("account_tab_guest_body"))
	default:
		s.drawProfile(c)
	}
}

func (s *settings) drawProfileForm(c *ui.Column, submit, working string, cancel func(), save func(identity.ProfileFields)) {
	a, f := s.app, &s.account
	c.Label(m("account_tab_username_label"))
	if _, entered := a.Edit("settings/profile/username", c.Row(1), &f.fields.Username, ui.Field{Submit: true}); entered {
		a.Focus("settings/profile/description")
	}
	c.Gap(1)
	c.Label(m("account_tab_description_label"))
	s.area(c, "profile/description", &f.fields.Description, "", 3)
	c.Gap(1)
	c.Label(m("account_tab_image_url_label"))
	_, entered := a.Edit("settings/profile/image", c.Row(1), &f.fields.ImageURL, ui.Field{Placeholder: m("account_tab_image_url_placeholder"), Submit: true})
	c.Gap(1)
	if f.saving {
		submit = working
	}
	flow := c.Flow()
	usable := !f.saving && strings.TrimSpace(f.fields.Username) != ""
	if (flow.Button("settings/profile/save", submit, enabled(ui.Primary, usable)) || entered) && usable {
		f.saving, f.failure = true, ""
		fields := f.fields
		fields.ImageURL = strings.TrimSpace(fields.ImageURL)
		save(fields)
	}
	if cancel != nil && flow.Button("settings/profile/cancel", m("account_tab_cancel"), ui.Plain) {
		cancel()
	}
	flow.End()
	c.Error(f.failure)
}

// signIn replaces the account with the one of a key or backup.
func (s *settings) signIn(secret string) {
	a, f := s.app, &s.account
	f.busy, f.keyError, f.imported = true, "", false
	stored(a, func() (data.Account, error) { return a.Data.ImportAccount(secret) }, func(account data.Account, err error) {
		if f.busy = false; err != nil {
			f.keyError = problem(err)
			return
		}
		f.key, f.imported, f.editing = "", true, false
		a.switchAccount(account)
		if s.then != nil && a.menu == s { // back to what needs one, which may look different now
			a.menu = nil
			a.notify(m("account_tab_switched"), noticeSuccess, noticeTime)
		}
		s.then = nil
	})
}

// switchAccount forgets what was only about the previous account.
func (a *App) switchAccount(account data.Account) {
	a.followed, a.followedFor = map[string]bool{}, ""
	a.followedChange++
	clear(a.likes)
	if a.menu != nil {
		a.menu.comments, a.menu.ownRelays, a.menu.ownRelaysState = nil, "", ownRelaysUnknown
	}
	a.showAccount(account)
	a.loadFollowed()
	a.syncCharacters()
}

func (s *settings) drawLogin(c *ui.Column) {
	a, f := s.app, &s.account
	c.Label(m("tui_secret_key_label"))
	_, entered := a.Edit("settings/key", c.Row(1), &f.key, ui.Field{Placeholder: m("account_tab_login_key_placeholder"), Password: true, Submit: true})
	c.Gap(1)
	label, usable := m("account_tab_login_button"), !f.busy && strings.TrimSpace(f.key) != ""
	if f.busy {
		label = m("account_tab_login_key_busy")
	}
	if (s.button(c, "key-login", label, enabled(ui.Primary, usable)) || entered) && usable {
		s.signIn(f.key)
	}
	c.Faint("── " + m("account_tab_login_or") + " ──")
	c.Faint(m("account_tab_login_file_body"))
	if s.button(c, "key-file", m("tui_choose_file"), enabled(ui.Plain, !f.busy)) {
		a.openFile(m("account_tab_login_heading"), "", []string{".json"}, func(_ string, content []byte) { s.signIn(string(content)) })
	}
	c.Error(f.keyError)
}

func (s *settings) drawProfile(c *ui.Column) {
	a, f, t := s.app, &s.account, s.app.Theme
	switch {
	case a.policy.Allow(network.Read) != nil:
		c.Faint(m("tui_profile_offline"))
	case a.profileSynced:
		c.Faint("✓ " + m("account_tab_synced"))
	default:
		c.Faint(m("account_tab_syncing"))
	}
	c.Gap(1)
	var profile identity.ProfileFields
	if p := a.account.Profile; p != nil {
		profile = identity.ProfileFields{Username: p.Username, Description: p.Description, ImageURL: string(p.ImageURL)}
	}
	if f.editing {
		s.drawProfileForm(c, m("account_tab_save_profile"), m("account_tab_saving"), func() { f.editing = false }, func(fields identity.ProfileFields) {
			fetched(a, func(ctx context.Context) (data.Account, error) { return a.Social.UpdateProfile(ctx, fields) }, func(account data.Account, err error) {
				if f.saving = false; err != nil {
					f.failure = problem(err)
					return
				}
				f.editing = false
				a.account, a.profileSynced = &account, true
				a.notify(m("account_tab_saved"), noticeSuccess, noticeTime)
			})
		})
	} else {
		a.avatar(c.X, c.Y, profile.Username, profile.ImageURL)
		about := &ui.Column{UI: a.UI, X: c.X + 6, Y: c.Y, W: c.W - 6}
		about.Heading(ui.OneLine(profile.Username))
		if profile.Description != "" {
			about.Faint(ui.Truncate(ui.OneLine(profile.Description), about.W))
		}
		if s.button(about, "profile-edit", m("account_tab_edit_profile"), ui.Plain) {
			f.editing, f.fields, f.failure = true, profile, ""
			a.Forget("settings/profile/")
			a.Focus("settings/profile/username")
		}
		c.Y = max(about.Y, c.Y+3)
	}
	c.Line()
	c.Gap(1)
	c.Heading(m("account_tab_backup_heading"))
	c.Faint(m("account_tab_backup_body"))
	if s.button(c, "account-export", m("tui_save_account_backup"), ui.Plain) {
		a.exportData(backup.Account)
	}
	c.Gap(1)
	c.Heading(m("account_tab_switch_heading"))
	c.Faint(m("account_tab_switch_body"))
	if !f.switching {
		if s.button(c, "switch", m("account_tab_switch_button"), ui.Plain) {
			f.switching, f.keyError, f.imported = true, "", false
			a.Focus("settings/key")
		}
	} else {
		c.Gap(1)
		s.drawLogin(c)
		if f.imported {
			c.Text(m("account_tab_switched"), ui.Style{Color: t.Success})
		}
		if s.button(c, "switch-cancel", m("account_tab_cancel"), ui.Ghost) {
			f.switching, f.key = false, ""
		}
	}
	c.Gap(1)
	c.Line()
	c.Gap(1)
	c.Heading(m("account_tab_logout_heading"))
	c.Faint(m("tui_logout_body"))
	if s.button(c, "logout", m("account_tab_logout_button"), ui.Danger) {
		a.ask(m("account_tab_logout_heading"), m("tui_logout_confirm"), "", true, func() {
			stored(a, a.Data.LogOut, func(account data.Account, err error) {
				if err != nil {
					a.notifyError(err)
					return
				}
				s.account = accountForm{}
				a.switchAccount(account)
			})
		})
	}
}
