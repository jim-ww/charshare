package tui

import (
	"context"
	"slices"

	"charshare/core/backup"
	"charshare/tui/ui"
)

// importDialog shows what is in a backup, lets the user choose what to
// import, and tells what happened.
type importDialog struct {
	app       *App
	file      backup.File
	contents  []backup.Contents // nil until it was read
	left      []backup.Category // not to import
	importing bool
	done      bool
	failure   string
	summaries []backup.Summary
}

func (a *App) importData(name string, content []byte) {
	d := &importDialog{app: a, file: backup.File{Name: name, Data: content}}
	a.dialogs = append(a.dialogs, d)
	a.Forget("import/")
	fetched(a, func(context.Context) ([]backup.Contents, error) { return backup.Inspect(d.file) }, func(contents []backup.Contents, err error) {
		if err != nil {
			d.done, d.failure = true, problem(err)
			return
		}
		d.contents = contents
		if account := d.account(); account != nil && (d.isCurrent(account) || d.replacesAccount(account)) {
			d.left = []backup.Category{backup.Account}
		}
	})
}

func (d *importDialog) account() *backup.Contents {
	for i := range d.contents {
		if d.contents[i].Category == backup.Account {
			return &d.contents[i]
		}
	}
	return nil
}

func (d *importDialog) isCurrent(account *backup.Contents) bool {
	return account.PublicKey == d.app.pubkey()
}

// replacesAccount is whether the user would lose the account they have.
func (d *importDialog) replacesAccount(account *backup.Contents) bool {
	return d.app.registered() && !d.isCurrent(account)
}

func (d *importDialog) start() {
	a := d.app
	d.importing = true
	var only []backup.Category
	for _, c := range d.contents {
		if !slices.Contains(d.left, c.Category) {
			only = append(only, c.Category)
		}
	}
	a.saveUnsaved()
	restore := func(replace []backup.Item, done func([]backup.Summary)) {
		written(a, func(ctx context.Context) ([]backup.Summary, error) {
			return a.Backup.Import(ctx, d.file, only, replace)
		}, func(summaries []backup.Summary, err error) {
			if err != nil {
				d.importing, d.done, d.failure = false, true, problem(err)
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
			d.importing, d.done, d.summaries = false, true, summaries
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

func (d *importDialog) draw() {
	a := d.app
	if a.Modal("import", 70, max(a.ScrollHeight("import/scroll"), 6)+2, func(c *ui.Column) {
		c.Heading(m("data_tab_import_heading"))
		c.Faint(d.file.Name)
		c.Gap(1)
		switch {
		case d.done:
			d.drawResult(c)
		case d.contents == nil || d.importing:
			a.Spinner(c.X, c.Y)
			a.Print(c.X+2, c.Y, m("data_tab_importing"), ui.Style{Color: a.Theme.Faint()})
			c.Gap(1)
		default:
			d.drawChoice(c)
		}
	}) && !d.importing {
		a.close(d)
	}
}

func (d *importDialog) drawChoice(c *ui.Column) {
	a := d.app
	c.Label(m("data_tab_import_choose"))
	c.Gap(1)
	for i := range d.contents {
		contents := &d.contents[i]
		category := contents.Category
		label := m("data_category_" + string(category) + "_label")
		switch {
		case category != backup.Account && category != backup.Preferences:
			label += " (" + itoa(contents.Count) + ")"
		case contents.Username != "":
			label += ": " + ui.OneLine(contents.Username)
		}
		on := !slices.Contains(d.left, category)
		if c.Checkbox("import/"+string(category), label, &on) {
			d.left = toggle(d.left, category)
		}
		about := &ui.Column{UI: a.UI, X: c.X + 4, Y: c.Y, W: c.W - 4}
		switch {
		case category == backup.Preferences:
			about.Faint(m("data_tab_import_preferences"))
		case category != backup.Account:
		case d.replacesAccount(contents):
			about.Error(m("data_tab_import_account_replaces", "name", ui.OneLine(a.accountName())))
			flow := about.Flow()
			if flow.Button("import/backup", m("account_tab_backup_current"), ui.Plain) {
				a.exportData(backup.Account)
			}
			flow.End()
		case d.isCurrent(contents):
			about.Faint(m("data_tab_import_account_same"))
		default:
			about.Faint(m("data_tab_import_account_guest"))
		}
		c.Y = about.Y
	}
	c.Gap(1)
	flow := c.Flow()
	if flow.Button("import/no", m("confirm_dialog_cancel"), ui.Plain) {
		a.close(d)
	}
	if flow.Button("import/yes", m("data_tab_import_heading"), enabled(ui.Primary, len(d.left) < len(d.contents))) {
		d.start()
	}
	flow.End()
}

func (d *importDialog) drawResult(c *ui.Column) {
	a := d.app
	c.Error(d.failure)
	for _, summary := range d.summaries {
		count := ""
		if summary.Category != backup.Account && summary.Category != backup.Preferences {
			count = " (" + itoa(summary.Added+summary.Updated) + ")"
		}
		text := m("data_tab_imported_count", "category", m("data_category_"+string(summary.Category)+"_label"), "count", count)
		if summary.Skipped > 0 {
			text += " — " + m("data_tab_skipped_unchanged", "skipped", itoa(summary.Skipped))
		}
		c.Text("✓ "+text, ui.Style{Color: a.Theme.BaseContent})
	}
	c.Gap(1)
	a.Home("import/close")
	flow := c.Flow()
	if flow.Button("import/close", m("user_profile_close"), ui.Primary) {
		a.close(d)
	}
	flow.End()
}
