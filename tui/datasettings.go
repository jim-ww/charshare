package tui

import (
	"context"
	"errors"
	"slices"

	"charshare/core/backup"
	"charshare/core/network"
	"charshare/core/vault"
	"charshare/native"
	"charshare/tui/ui"
)

var categories = []backup.Category{backup.Account, backup.Characters, backup.SavedCharacters, backup.Personas, backup.Chats, backup.Preferences}

type dataForm struct {
	everything bool
	left       []backup.Category // not to export
	importing  bool
	failure    string
	summaries  []backup.Summary
	encrypted  bool
	busy       bool // changing the encryption
}

func (f *dataForm) load(a *App) {
	a.imageBackup.list()
	stored(a, a.Vault.Status, func(status vault.Status, err error) {
		if err == nil {
			f.encrypted = status.Encrypted
		}
	})
}

// exportData asks where to save categories.
func (a *App) exportData(chosen ...backup.Category) {
	a.saveUnsaved()
	stored(a, func() (backup.File, error) { return a.Backup.Export(chosen) }, func(file backup.File, err error) {
		if err != nil {
			a.notify(m("data_tab_export_failed", "message", err.Error()), noticeError, 0)
			return
		}
		a.saveFile(file.Name, func() ([]byte, error) { return file.Data, nil }, nil)
	})
}

func (s *settings) importData(name string, content []byte) {
	a, f, file := s.app, &s.data, backup.File{Name: name, Data: content}
	f.importing, f.failure, f.summaries = true, "", nil
	a.saveUnsaved()
	restore := func(replace []backup.Item, done func([]backup.Summary)) {
		fetched(a, func(ctx context.Context) ([]backup.Summary, error) { return a.Backup.Import(ctx, file, replace) }, func(summaries []backup.Summary, err error) {
			if err != nil {
				f.importing, f.failure = false, problem(err)
				a.reload() // some may have been imported
				return
			}
			done(summaries)
		})
	}
	restore(nil, func(summaries []backup.Summary) {
		finish := func(replaced []backup.Summary) {
			for i := range summaries {
				summary, changed := &summaries[i], 0
				for _, r := range replaced {
					if r.Category == summary.Category {
						changed = r.Updated
					}
				}
				summary.Updated += changed
				summary.Skipped += len(summary.Conflicts) - changed
			}
			f.importing, f.summaries = false, summaries
			a.reload()
		}
		var conflicts []backup.Item
		for _, summary := range summaries {
			conflicts = append(conflicts, summary.Conflicts...)
		}
		a.chooseReplaced(conflicts, nil, func(chosen []backup.Item) {
			if len(chosen) == 0 {
				finish(nil)
				return
			}
			restore(chosen, finish)
		})
	})
}

// chooseReplaced asks about one conflicting item after the other.
func (a *App) chooseReplaced(conflicts, chosen []backup.Item, done func([]backup.Item)) {
	if len(conflicts) == 0 {
		done(chosen)
		return
	}
	item := conflicts[0]
	message := "characters_restore_conflict_message"
	switch item.Category {
	case backup.Chats:
		message = "chats_restore_conflict_message"
	case backup.Personas:
		message = "personas_restore_conflict_message"
	}
	a.confirm(confirmation{
		title: m("import_conflict_title"), message: m(message, "name", item.Name),
		confirm: m("import_conflict_replace"), extra: m("import_conflict_replace_all"),
		then: func(answer answer) {
			switch answer {
			case extra:
				done(append(chosen, conflicts...))
				return
			case confirmed:
				chosen = append(chosen, item)
			}
			a.chooseReplaced(conflicts[1:], chosen, done)
		},
	})
}

// reload shows everything again after changes to the saved data.
func (a *App) reload() {
	a.load(func(err error) { a.phase, a.failure = failed, m("storage_open_failed", "message", err.Error()) })
}

func (s *settings) drawData(c *ui.Column) {
	a, f := s.app, &s.data
	divide := func() {
		c.Gap(1)
		c.Line()
		c.Gap(1)
	}
	c.Heading(m("data_tab_local_heading"))
	c.Faint(m("tui_data_local_body"))
	c.Gap(1)

	c.Heading(m("data_tab_export_heading"))
	if c.Radio("settings/export/everything", m("data_tab_export_everything"), f.everything) {
		f.everything = true
	}
	if c.Radio("settings/export/choose", m("data_tab_choose_export"), !f.everything) {
		f.everything = false
	}
	c.Gap(1)
	inside := &ui.Column{UI: a.UI, X: c.X + 2, Y: c.Y, W: c.W - 2}
	if !f.everything {
		flow := inside.Flow()
		if flow.Button("settings/export/all", m("data_tab_select_all"), ui.Ghost) {
			f.left = nil
		}
		if flow.Button("settings/export/none", m("data_tab_select_none"), ui.Ghost) {
			f.left = slices.Clone(categories)
		}
		flow.End()
	}
	var chosen []backup.Category
	for _, category := range categories {
		label, on := m("data_category_"+string(category)+"_label"), f.everything || !slices.Contains(f.left, category)
		if f.everything {
			inside.DisabledCheckbox(label, true)
		} else if inside.Checkbox("settings/export/"+string(category), label, &on) {
			if f.left = slices.DeleteFunc(f.left, func(c backup.Category) bool { return c == category }); !on {
				f.left = append(f.left, category)
			}
		}
		if on {
			chosen = append(chosen, category)
		}
		about := &ui.Column{UI: a.UI, X: inside.X + 4, Y: inside.Y, W: inside.W - 4}
		about.Faint(m("data_category_" + string(category) + "_description"))
		inside.Y = about.Y
	}
	c.Y = inside.Y + 1
	if s.button(c, "export", m("data_tab_download"), enabled(ui.Primary, len(chosen) > 0)) {
		a.exportData(chosen...)
	}
	c.Faint(m("data_tab_download_hint"))
	divide()

	c.Heading(m("data_tab_import_heading"))
	c.Faint(m("data_tab_import_body"))
	if s.button(c, "import", m("tui_choose_file"), enabled(ui.Plain, !f.importing)) {
		a.openFile(m("data_tab_import_heading"), "", []string{".json", ".zip"}, s.importData)
	}
	if f.importing {
		c.Faint(m("data_tab_importing"))
	}
	c.Error(f.failure)
	for _, summary := range f.summaries {
		count := ""
		if summary.Category != backup.Account && summary.Category != backup.Preferences {
			count = " (" + itoa(summary.Added+summary.Updated) + ")"
		}
		text := m("data_tab_imported_count", "category", m("data_category_"+string(summary.Category)+"_label"), "count", count)
		if summary.Skipped > 0 {
			text += " — " + m("data_tab_skipped_unchanged", "skipped", itoa(summary.Skipped))
		}
		c.Text(text, ui.Style{Color: a.Theme.Success})
	}
	divide()

	images := &a.imageBackup
	missing, total := images.missing()
	c.Heading(m("media_backup_heading"))
	c.Faint(m("media_backup_body"))
	c.Faint(m("media_backup_status", "backedUp", itoa(total-len(missing)), "total", itoa(total)))
	label := m("media_backup_button")
	if images.running {
		label = m("media_backup_running_button")
		c.Faint(m("media_backup_progress", "done", itoa(images.done), "total", itoa(images.total)))
	}
	blocked := a.policy.Allow(network.Read) != nil
	flow := c.Flow()
	if flow.Button("settings/images/run", label, enabled(ui.Plain, !blocked && !images.running && images.names != nil && len(missing) > 0)) {
		images.run()
	}
	if flow.Button("settings/images/clear", m("media_backup_clear_button"), enabled(ui.Ghost, !images.running && len(images.names) > 0)) {
		a.ask(m("media_backup_clear_heading"), m("media_backup_clear_confirm"), "", true, func() {
			images.clear(func() { a.notify(m("media_backup_cleared_done"), noticeSuccess, noticeTime) })
		})
	}
	flow.End()
	if blocked {
		c.Faint(m("tui_image_blocked"))
	}
	divide()

	c.Heading(m("data_tab_encryption_heading"))
	if f.encrypted {
		c.Faint(m("data_tab_encryption_enabled_body"))
		flow := c.Flow()
		if flow.Button("settings/encryption/change", m("data_tab_encryption_change_passphrase_button"), enabled(ui.Plain, !f.busy)) {
			s.changePassphrase()
		}
		if flow.Button("settings/encryption/disable", m("data_tab_encryption_disable_button"), enabled(ui.Danger, !f.busy)) {
			s.disableEncryption()
		}
		flow.End()
	} else {
		c.Faint(m("data_tab_encryption_body"))
		if s.button(c, "encryption/enable", m("data_tab_encryption_enable_button"), enabled(ui.Primary, !f.busy)) {
			s.enableEncryption()
		}
	}
	c.Gap(1)
	keychain := !a.keychainOff
	if c.Checkbox("settings/encryption/keychain", m("data_tab_keychain_label"), &keychain) && !f.busy {
		s.useKeychain(keychain)
	}
	c.Faint(m("data_tab_keychain_body"))
	divide()

	c.Text(m("data_tab_danger_heading"), ui.Style{Color: a.Theme.Error, Bold: true})
	c.Label(m("data_tab_delete_all_chats_heading"))
	c.Faint(m("data_tab_delete_all_chats_body"))
	if s.button(c, "delete-chats", m("data_tab_delete_all_chats_button"), ui.Danger) {
		a.ask(m("data_tab_delete_all_chats_heading"), m("data_tab_delete_all_chats_confirm"), "", true, a.deleteAllChats)
	}
}

// changeEncryption runs one change at a time.
func (s *settings) changeEncryption(change func() error, done func()) {
	a, f := s.app, &s.data
	f.busy = true
	stored(a, func() (struct{}, error) { return struct{}{}, change() }, func(_ struct{}, err error) {
		f.busy = false
		switch {
		case errors.Is(err, vault.ErrPassphrase):
			a.notify(m("data_tab_encryption_wrong_passphrase_error"), noticeError, noticeTime)
		case err != nil:
			a.notifyError(err)
		default:
			done()
		}
	})
}

func (s *settings) useKeychain(use bool) {
	a, f := s.app, &s.data
	f.busy = true
	fetched(a, func(context.Context) (struct{}, error) { return struct{}{}, a.keychain.Use(use) }, func(_ struct{}, err error) {
		f.busy, a.keychainOff = false, a.keychain.Off()
		switch {
		case err != nil && !use && a.keychainOff:
			a.notify(m("data_tab_keychain_forget_failed", "message", err.Error()), noticeWarning, 0)
		case err != nil:
			a.notifyError(err)
		}
	})
}

// remember offers to save a new passphrase in the keychain.
func (a *App) remember(passphrase string) {
	if a.keychainOff {
		return
	}
	a.confirm(confirmation{
		title: m("tui_remember_title"), message: m("tui_remember_body"),
		confirm: m("tui_remember_yes"), cancel: m("tui_remember_no"),
		then: func(answer answer) {
			fetched(a, func(context.Context) (struct{}, error) {
				if answer != confirmed {
					return struct{}{}, errors.Join(native.SetRemembering(false), a.keychain.Forget()) // an older one
				}
				return struct{}{}, errors.Join(native.SetRemembering(true), a.keychain.Save(passphrase))
			}, func(_ struct{}, err error) { a.notifyError(err) })
		},
	})
}

// checkRepeated compares the last two values, as a typo in a passphrase that
// can't be seen would lock the user out.
func checkRepeated(values []string) string {
	if n := len(values); values[n-1] != values[n-2] {
		return m("tui_passphrase_mismatch")
	}
	return ""
}

func (s *settings) enableEncryption() {
	a := s.app
	d := a.prompt(m("data_tab_encryption_set_passphrase_title"), "", func(values []string) {
		s.changeEncryption(func() error { return a.Vault.Enable(values[0]) }, func() {
			s.data.encrypted = true
			a.notify(m("data_tab_encryption_enabled_done"), noticeSuccess, noticeTime)
			a.remember(values[0])
		})
	}, &promptField{label: m("data_tab_encryption_new_passphrase_title"), password: true},
		&promptField{label: m("tui_passphrase_repeat"), password: true})
	d.check = checkRepeated
}

func (s *settings) changePassphrase() {
	a := s.app
	d := a.prompt(m("data_tab_encryption_change_passphrase_title"), "", func(values []string) {
		s.changeEncryption(func() error { return a.Vault.ChangePassphrase(values[0], values[1]) }, func() {
			a.notify(m("data_tab_encryption_passphrase_changed_done"), noticeSuccess, noticeTime)
			a.remember(values[1])
		})
	}, &promptField{label: m("data_tab_encryption_current_passphrase_title"), password: true},
		&promptField{label: m("data_tab_encryption_new_passphrase_title"), password: true},
		&promptField{label: m("tui_passphrase_repeat"), password: true})
	d.check = checkRepeated
}

func (s *settings) disableEncryption() {
	a := s.app
	a.prompt(m("data_tab_encryption_current_passphrase_title"), "", func(values []string) {
		s.changeEncryption(func() error {
			err := a.Vault.Disable(values[0])
			if err == nil {
				a.keychain.Forget() // there may be nothing to forget
			}
			return err
		}, func() {
			s.data.encrypted = false
			a.notify(m("data_tab_encryption_disabled_done"), noticeSuccess, noticeTime)
		})
	}, &promptField{password: true})
}
