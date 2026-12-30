package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"charshare/tui/ui"
)

// dialog is a box above the page that has to be dealt with first.
type dialog interface{ draw() }

func (a *App) close(d dialog) {
	a.dialogs = slices.DeleteFunc(a.dialogs, func(other dialog) bool { return other == d })
}

type answer int

const (
	canceled answer = iota
	confirmed
	extra
)

type confirmation struct {
	title, message string
	confirm        string // "Confirm" if empty
	cancel         string // "Cancel" if empty
	extra          string // a third choice, if not empty
	combo          string // also confirms, such as "ctrl+c"
	danger         bool
	only           bool // there is nothing to cancel
	then           func(answer)
}

type confirmDialog struct {
	app *App
	confirmation
}

// confirm asks the user, and then calls then.
func (a *App) confirm(c confirmation) {
	if c.confirm == "" {
		c.confirm = m("confirm_dialog_default_confirm")
	}
	if c.cancel == "" {
		c.cancel = m("confirm_dialog_cancel")
	}
	a.dialogs = append(a.dialogs, &confirmDialog{a, c})
}

// ask is for questions of which only a yes matters.
func (a *App) ask(title, message, confirm string, danger bool, yes func()) {
	a.confirm(confirmation{title: title, message: message, confirm: confirm, danger: danger, then: func(answer answer) {
		if answer == confirmed {
			yes()
		}
	}})
}

func (d *confirmDialog) draw() {
	a := d.app
	done := func(answer answer) {
		a.close(d)
		if d.then != nil {
			d.then(answer)
		}
	}
	const width = 60
	height := len(ui.Wrap([]ui.Span{{Text: d.message}}, min(width, a.Screen().W)-5)) + 6
	if a.Modal("confirm", width, height, func(c *ui.Column) {
		switch {
		case a.Hit("y", "Y", d.combo):
			done(confirmed)
		case a.Hit("n", "N"):
			done(canceled)
		}
		c.Heading(d.title)
		c.Gap(1)
		c.Label(d.message)
		c.Gap(1)
		flow := c.Flow()
		look := ui.Primary
		if d.danger {
			look = ui.Danger
		}
		if !d.only && flow.Button("confirm/no", "n "+d.cancel, ui.Plain) {
			done(canceled)
		}
		if d.extra != "" && flow.Button("confirm/extra", d.extra, ui.Danger) {
			done(extra)
		}
		if flow.Button("confirm/yes", "y "+d.confirm, look) {
			done(confirmed)
		}
		flow.End()
	}) {
		done(canceled)
	}
}

type promptDialog struct {
	app     *App
	title   string
	fields  []*promptField
	confirm string
	then    func(values []string)
	check   func(values []string) string // says what is wrong, if set
	failure string
}

type promptField struct {
	label    string // may be empty
	value    string
	password bool
	reveal   bool
}

// prompt asks for texts, none of which may be empty.
func (a *App) prompt(title, confirm string, then func(values []string), fields ...*promptField) *promptDialog {
	if confirm == "" {
		confirm = m("prompt_dialog_default_confirm")
	}
	d := &promptDialog{app: a, title: title, fields: fields, confirm: confirm, then: then}
	a.dialogs = append(a.dialogs, d)
	a.Forget("prompt")
	return d
}

func (d *promptDialog) draw() {
	a := d.app
	complete := !slices.ContainsFunc(d.fields, func(f *promptField) bool { return strings.TrimSpace(f.value) == "" })
	submit := func() {
		if !complete {
			// Enter goes on to what is still missing.
			empty := slices.IndexFunc(d.fields, func(f *promptField) bool { return strings.TrimSpace(f.value) == "" })
			a.Focus("prompt/" + string(rune('a'+empty)))
			return
		}
		var values []string
		for _, f := range d.fields {
			if !f.password { // spaces around a passphrase are part of it
				f.value = strings.TrimSpace(f.value)
			}
			values = append(values, f.value)
		}
		if d.check != nil {
			if d.failure = d.check(values); d.failure != "" {
				return
			}
		}
		a.close(d)
		d.then(values)
	}
	height := 6 + 2*len(d.fields)
	if d.failure != "" {
		height += len(ui.Wrap([]ui.Span{{Text: d.failure}}, min(60, a.Screen().W)-5)) + 1
	}
	if a.Modal("prompt", 60, height, func(c *ui.Column) {
		c.Heading(d.title)
		c.Gap(1)
		for i, f := range d.fields {
			id := "prompt/" + string(rune('a'+i))
			r := c.Row(1)
			if f.password {
				label := revealLabel(f.reveal)
				eye := ui.Rect{X: r.X + r.W - ui.ButtonWidth(label), Y: r.Y, W: ui.ButtonWidth(label), H: 1}
				r.W -= eye.W + 1
				defer func() {
					if a.Button(id+"/eye", eye, label, ui.Plain) {
						f.reveal = !f.reveal
					}
					a.Explain(id+"/eye", m("passphrase_field_toggle_visibility"))
				}()
			}
			if _, entered := a.Edit(id, r, &f.value, ui.Field{Placeholder: f.label, Password: f.password && !f.reveal, Submit: true}); entered {
				submit()
			}
			c.Gap(1)
		}
		if d.failure != "" {
			c.Error(d.failure)
			c.Gap(1)
		}
		flow := c.Flow()
		if flow.Button("prompt/no", m("prompt_dialog_cancel"), ui.Plain) {
			a.close(d)
		}
		look := ui.Primary
		if !complete {
			look = ui.Disabled
		}
		if flow.Button("prompt/yes", d.confirm, look) {
			submit()
		}
		flow.End()
	}) {
		a.close(d)
	}
}

// fileDialog lets the user pick a file, or a name for a new one.
type fileDialog struct {
	app        *App
	title      string
	hint       string
	extensions []string // of files to show, or none when saving
	path       string
	saving     bool
	ordered    bool // the content is from saved data, which may still be changing
	then       func(path string)
	listed     string // the folder that entries are from
	entries    []os.DirEntry
	failure    string
}

// lastFolder is where the user last picked a file.
var lastFolder string

func startFolder() string {
	if lastFolder != "" {
		return lastFolder
	}
	if home, err := os.UserHomeDir(); err == nil {
		if downloads := filepath.Join(home, "Downloads"); isFolder(downloads) {
			return downloads
		}
		return home
	}
	return "."
}

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func expand(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || os.IsPathSeparator(rest[0])) {
		if home, err := os.UserHomeDir(); err == nil {
			return home + rest
		}
	}
	return path
}

// openFile asks for a file and reads it.
func (a *App) openFile(title, hint string, extensions []string, then func(name string, content []byte)) {
	a.pickFile(&fileDialog{title: title, hint: hint, extensions: extensions, path: startFolder() + string(filepath.Separator)}, func(path string) {
		type file struct{ content []byte }
		stored(a, func() (file, error) {
			content, err := os.ReadFile(path)
			return file{content}, err
		}, func(f file, err error) {
			if err != nil {
				a.notifyError(err)
				return
			}
			then(filepath.Base(path), f.content)
		})
	})
}

// saveFile asks where to save a file, and builds it then. The returned dialog
// may get a hint.
func (a *App) saveFile(name string, build func() ([]byte, error), done func()) *fileDialog {
	d := &fileDialog{title: m("tui_file_save"), path: filepath.Join(startFolder(), name), saving: true}
	a.pickFile(d, func(path string) {
		write := func() {
			work := func() (struct{}, error) {
				content, err := build()
				if err != nil {
					return struct{}{}, err
				}
				return struct{}{}, os.WriteFile(path, content, 0o600)
			}
			finish := func(_ struct{}, err error) {
				if err != nil {
					a.notify(m("data_tab_export_failed", "message", err.Error()), noticeError, 0)
					return
				}
				if done != nil {
					done()
				}
				a.notify(m("tui_file_saved", "path", path), noticeSuccess, noticeTime)
			}
			if d.ordered {
				stored(a, work, finish)
			} else {
				written(a, func(context.Context) (struct{}, error) { return work() }, finish)
			}
		}
		if _, err := os.Lstat(path); err == nil {
			a.ask(m("tui_file_replace"), path, m("import_conflict_replace"), true, write)
			return
		}
		write()
	})
	return d
}

func (a *App) pickFile(d *fileDialog, then func(path string)) {
	d.app, d.then, d.listed = a, then, "\x00"
	a.dialogs = append(a.dialogs, d)
	a.Forget("file")
}

func (d *fileDialog) list(folder string) {
	if folder == d.listed {
		return
	}
	d.listed, d.failure, d.entries = folder, "", nil
	fetched(d.app, func(context.Context) ([]os.DirEntry, error) {
		entries, err := os.ReadDir(folder)
		entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool {
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				return false
			}
			return d.saving || !slices.Contains(d.extensions, strings.ToLower(filepath.Ext(e.Name())))
		})
		slices.SortStableFunc(entries, func(a, b os.DirEntry) int {
			switch {
			case a.IsDir() == b.IsDir():
				return strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
			case a.IsDir():
				return -1
			}
			return 1
		})
		return entries, err
	}, func(entries []os.DirEntry, err error) {
		if folder != d.listed {
			return
		}
		if d.entries = entries; err != nil {
			d.failure = err.Error()
		}
	})
}

func (d *fileDialog) draw() {
	a := d.app
	folder, name := filepath.Split(expand(d.path))
	if folder == "" {
		folder = "." + string(filepath.Separator)
	}
	d.list(folder)
	finish := func(path string) {
		if isFolder(path) {
			d.path = strings.TrimRight(path, string(filepath.Separator)) + string(filepath.Separator)
			a.CursorToEnd("file/path")
			return
		}
		if absolute, err := filepath.Abs(path); err == nil {
			path = absolute
		}
		lastFolder = filepath.Dir(path)
		a.close(d)
		d.then(path)
	}
	label := m("tui_file_open")
	if d.saving {
		label = m("prompt_dialog_default_confirm")
	}
	const width, height = 76, 24
	if a.Modal("file", width, height, func(c *ui.Column) {
		c.Heading(d.title)
		if d.hint != "" {
			c.Faint(d.hint)
		}
		c.Gap(1)
		if _, entered := a.Edit("file/path", c.Row(1), &d.path, ui.Field{Submit: true}); entered && strings.TrimSpace(d.path) != "" {
			finish(expand(strings.TrimSpace(d.path)))
		}
		c.Gap(1)
		c.Error(d.failure)
		box := a.ModalRect(width, height)
		list := c.Row(max(box.Y+box.H-4-c.Y, 4))
		a.Scroll("file/list/"+folder, list, false, func(c *ui.Column) {
			show := func(name, path string) {
				if a.Button("file/entry/"+name, c.Row(1), name, ui.Ghost) {
					a.Focus("file/path")
					if d.saving && !isFolder(path) {
						d.path = path
						a.CursorToEnd("file/path")
						return
					}
					finish(path)
				}
			}
			if parent := filepath.Dir(filepath.Clean(folder)); parent != filepath.Clean(folder) {
				show("../", parent)
			}
			for _, e := range d.entries {
				entry := e.Name()
				hidden := strings.HasPrefix(entry, ".") && !strings.HasPrefix(name, ".")
				if hidden || !d.saving && !strings.Contains(strings.ToLower(entry), strings.ToLower(name)) {
					continue
				}
				if e.IsDir() {
					entry += "/"
				}
				show(entry, filepath.Join(folder, e.Name()))
			}
		})
		c.Gap(1)
		flow := c.Flow()
		if flow.Button("file/no", m("prompt_dialog_cancel"), ui.Plain) {
			a.close(d)
		}
		if flow.Button("file/yes", label, ui.Primary) && strings.TrimSpace(d.path) != "" {
			finish(expand(strings.TrimSpace(d.path)))
		}
		flow.End()
	}) {
		a.close(d)
	}
}

// safeName turns a name into one for a file.
func safeName(name, fallback string) string {
	var out strings.Builder
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			out.WriteRune(r)
		} else if !strings.HasSuffix(out.String(), "_") {
			out.WriteByte('_')
		}
	}
	if out.Len() == 0 {
		return fallback
	}
	return out.String()
}
