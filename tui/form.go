package tui

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"charshare/core/ai"
	"charshare/core/backup"
	"charshare/core/card"
	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/languages"
	"charshare/core/social"
	"charshare/core/tags"
	"charshare/tui/ui"
)

// formPage is where the user writes a character.
type formPage struct {
	app      *App
	id       string // or "" for a new one
	ready    bool   // the character was found
	notFound bool
	stop     func()

	fields    data.CharacterFields
	saved     string // the fields before any changes
	localOnly bool
	imported  bool
	history   []data.Message // that came with an imported character
	image     int
	typing    string // ID of the field with the keyboard, as its address isn't finished
	picker    tagPicker
	writing   map[string]*fieldWriter
	saving    bool
	failure   string

	sections map[string]bool // which are open, in this frame
	opened   map[string]bool // and in the last, or nil before the first

	counted  string // what tokens is about
	tokens   characterTokens
	counting bool
}

// fieldWriter is the AI writing a field.
type fieldWriter struct {
	open         bool // to give instructions
	instructions string
	busy         bool
	failure      string
}

// maxCharacterSize is mainly there for someone who pastes a novel.
const maxCharacterSize = 50_000

func newFormPage(a *App, id string) *formPage {
	p := &formPage{app: a, id: id, localOnly: true, writing: map[string]*fieldWriter{}}
	a.Forget("form/")
	if id == "" {
		p.start(data.CharacterFields{Language: "en", CommentsEnabled: true})
		return p
	}
	own := a.ownCharacter(id)
	if own != nil && own.Character != nil && !own.Published {
		p.start(own.Character.CharacterFields)
		return p
	}
	// Later versions would replace what the user is typing.
	p.stop = a.followCharacter(id, func(published *data.Character) {
		if p.ready {
			return
		}
		if published == nil && own != nil {
			published = own.Character
		}
		if p.notFound = published == nil; !p.notFound {
			p.start(published.CharacterFields)
		}
	})
	return p
}

func (p *formPage) start(fields data.CharacterFields) {
	p.set(fields)
	p.saved, p.ready = p.snapshot(), true
}

func (p *formPage) set(fields data.CharacterFields) {
	fields.Media = slices.Clone(fields.Media)
	fields.Tags = slices.Clone(fields.Tags)
	fields.AlternateGreetings = slices.Clone(fields.AlternateGreetings)
	fields.ExampleDialogues = slices.Clone(fields.ExampleDialogues)
	if fields.Language == "" {
		fields.Language = "en"
	}
	p.fields, p.image, p.opened = fields, 0, nil
	p.app.Forget("form/")
}

func (p *formPage) snapshot() string {
	out, _ := jsonx.Marshal(p.fields)
	return string(out)
}

func (p *formPage) leave() {
	if p.stop != nil {
		p.stop()
	}
}

func (p *formPage) mayLeave(leave func()) bool {
	if !p.ready || p.snapshot() == p.saved {
		return true
	}
	p.app.ask(m("char_form_unsaved_changes_title"), m("char_form_unsaved_changes_confirm"), m("char_form_unsaved_changes_leave"), true, func() {
		p.saved = p.snapshot()
		leave()
	})
	return false
}

func (p *formPage) importFile() {
	a := p.app
	a.openFile(m("char_import_json"), m("char_import_json_formats"), []string{".json", ".png"}, func(_ string, content []byte) {
		fields, err := backup.ParseCharacter(content)
		if err != nil {
			a.notifyError(err)
			return
		}
		p.set(fields)
		p.history, p.imported = nil, true
	})
}

func (p *formPage) importSite() {
	p.app.openSiteImport(func(c card.Draft, history []data.Message) {
		fields := backup.FromCard(c)
		if p.id != "" {
			history = nil
		}
		p.set(fields)
		p.history, p.imported = history, true
	})
}

// taken is whether the user has another character with this name already.
func (p *formPage) taken() bool {
	name := strings.TrimSpace(p.fields.Name)
	return slices.ContainsFunc(p.app.own, func(own *data.OwnCharacter) bool {
		return own.Character != nil && strings.EqualFold(strings.TrimSpace(own.Character.Name), name)
	})
}

func (p *formPage) draw(r ui.Rect) {
	a := p.app
	width := min(r.W-2, 150)
	x := r.X + (r.W-width)/2
	heading := m("char_new_heading")
	note, color := "", a.Theme.Faint()
	own := a.ownCharacter(p.id)
	switch {
	case own != nil && own.Character != nil && own.Character.ForkedFrom != "":
		heading = m("tui_edit_fork_heading")
		if note = m("tui_edit_fork_published"); !own.Published {
			note = m("tui_edit_fork_note")
		}
	case p.id != "":
		heading = m("char_edit_heading")
	case p.imported && p.taken():
		note, color = m("char_import_exists", "name", ui.OneLine(strings.TrimSpace(p.fields.Name))), a.Theme.Warning
	}
	a.Print(x, r.Y, heading, ui.Style{Color: a.Theme.BaseContent, Bold: true})
	a.Print(x, r.Y+1, ui.Truncate(note, width), ui.Style{Color: color})
	switch {
	case p.notFound:
		a.Print(x, r.Y+2, m("char_not_found"), ui.Style{Color: a.Theme.Error})
		return
	case !p.ready:
		a.Spinner(x, r.Y+2)
		a.Print(x+2, r.Y+2, m("char_list_loading"), ui.Style{Color: a.Theme.Faint()})
		return
	}
	label := m("char_import_json") + " ▾"
	w := ui.ButtonWidth(label)
	a.Menu("form/import", ui.Rect{X: x + width - w, Y: r.Y, W: w, H: 1}, label, ui.Plain, []ui.Item{
		{Label: m("char_detail_import_chat_from_file"), Do: p.importFile},
		{Label: m("char_detail_import_chat_from_site"), Do: p.importSite},
	})

	p.count()
	footer := 1
	var failure []ui.Line
	if p.failure != "" {
		failure = ui.Wrap([]ui.Span{{Text: p.failure, Style: ui.Style{Color: a.Theme.Error}}}, width)
		footer += len(failure)
	}
	a.Home("form/name")
	p.sections = map[string]bool{}
	a.Scroll("form/scroll", ui.Rect{X: r.X, Y: r.Y + 2, W: r.W, H: r.H - 3 - footer}, false, func(c *ui.Column) {
		c.X, c.W = x, width
		if width < 100 {
			p.drawName(c)
			p.drawTexts(c)
			c.Gap(1)
			p.drawDetails(c)
			return
		}
		left := &ui.Column{UI: a.UI, X: x, Y: c.Y, W: width / 3}
		right := &ui.Column{UI: a.UI, X: x + left.W + 3, Y: c.Y, W: width - left.W - 3}
		p.drawName(left)
		p.drawDetails(left)
		p.drawTexts(right)
		c.Y = max(left.Y, right.Y)
	})
	p.opened = p.sections
	c := &ui.Column{UI: a.UI, X: x, Y: r.Y + r.H - footer, W: width}
	for _, line := range failure {
		a.PrintLine(x, c.Y, line)
		c.Y++
	}
	flow := c.Flow()
	submit, look := m("char_submit_create"), ui.Primary
	if p.id != "" {
		submit = m("char_submit_save")
	}
	if p.saving {
		submit, look = m("char_form_saving"), ui.Disabled
	} else if strings.TrimSpace(p.fields.Name) == "" {
		look = ui.Disabled
	}
	if flow.Button("form/submit", submit, look) {
		p.submit()
	}
	if !p.saving && flow.Button("form/cancel", m("char_form_cancel"), ui.Plain) {
		if p.id != "" {
			a.visit(route{page: "character", id: p.id})
		} else {
			a.visit(route{page: "characters"})
		}
	}
	total := m("char_form_total_tokens", "count", itoa(p.tokens.Total))
	place := flow.Next(ui.Width(total)+1, 1)
	a.Print(place.X+1, place.Y, total, ui.Style{Color: a.Theme.Faint()})
}

// count estimates tokens again after changes, one at a time.
func (p *formPage) count() {
	if p.counting {
		return
	}
	key := p.snapshot()
	if key == p.counted {
		return
	}
	p.counting, p.counted = true, key
	var fields data.CharacterFields
	if jsonx.Unmarshal([]byte(key), &fields) != nil {
		return
	}
	fetched(p.app, func(context.Context) (characterTokens, error) { return countTokens(&fields), nil }, func(n characterTokens, _ error) {
		p.tokens, p.counting = n, false
	})
}

var (
	webAddress = regexp.MustCompile(`(?i)^https?://`)
	videoFile  = regexp.MustCompile(`(?i)\.(mp4|webm|mov|m4v|ogv)$`)
)

func mediaType(address string) string {
	if at := strings.IndexAny(address, "?#"); at >= 0 {
		address = address[:at]
	}
	if videoFile.MatchString(address) {
		return "video"
	}
	return "image"
}

func trimmedMedia(media []data.Media) []data.Media {
	out := []data.Media{}
	for _, item := range media {
		if item.URL = strings.TrimSpace(item.URL); item.URL != "" {
			out = append(out, item)
		}
	}
	return out
}

func trimmed(texts []string) []string {
	out := []string{}
	for _, text := range texts {
		if text = strings.TrimSpace(text); text != "" {
			out = append(out, text)
		}
	}
	return out
}

func (p *formPage) submit() {
	a := p.app
	draft := social.CharacterDraft{ID: p.id, CharacterFields: p.fields}
	draft.Media = trimmedMedia(p.fields.Media)
	draft.AlternateGreetings, draft.ExampleDialogues = trimmed(p.fields.AlternateGreetings), trimmed(p.fields.ExampleDialogues)
	draft.Tags = append([]string{}, p.fields.Tags...)
	p.failure = ""
	for _, item := range draft.Media {
		if !webAddress.MatchString(item.URL) {
			p.failure = m("error_generic", "message", m("char_form_error_image_url", "url", ui.Truncate(item.URL, 60)))
			return
		}
	}
	if raw, err := jsonx.Marshal(draft); err == nil && len(raw) > maxCharacterSize {
		p.failure = m("error_generic", "message", m("char_form_error_too_large", "actualKb", itoa(len(raw)/1000), "limitKb", itoa(maxCharacterSize/1000)))
		return
	}
	localOnly := p.localOnly || !a.registered()
	if p.id != "" {
		localOnly = a.isLocalOnly(p.id)
	}
	previous := a.ownCharacter(p.id)
	republished := previous != nil && previous.Published && previous.Character != nil && previous.Character.Deleted
	if republished {
		a.ask(m("char_detail_republish_confirm_title"), m("char_save_publishes_message"), m("char_save_publishes_confirm"), false, func() { p.save(draft, localOnly, true) })
		return
	}
	p.save(draft, localOnly, false)
}

func (p *formPage) save(draft social.CharacterDraft, localOnly, republished bool) {
	a := p.app
	p.saving = true
	history, snapshot := p.history, p.snapshot()
	written(a, func(ctx context.Context) (*data.OwnCharacter, error) {
		return a.Social.SaveCharacter(ctx, draft, localOnly)
	}, func(own *data.OwnCharacter, err error) {
		if p.saving = false; err != nil {
			p.failure = problem(err)
			return
		}
		a.showOwn(own)
		delete(a.cache, own.ID)
		p.saved = snapshot
		if a.page != p {
			return
		}
		if len(history) > 0 {
			a.createChat(own.Character, "", history)
		} else if a.at > 0 && a.history[a.at-1] == (route{page: "character", id: p.id}) {
			a.at-- // where the user came from
			a.history[a.at].id = own.ID
			a.showRoute()
		} else {
			a.browser.reveal(own.ID)
		}
		done := "char_notice_saved"
		switch {
		case p.id == "" && own.Published, p.id != "" && republished:
			done = "char_notice_published"
		case p.id == "":
			done = "char_notice_created"
		}
		a.notify(m(done, "name", own.Character.Name), noticeSuccess, noticeTime)
	})
}

// write lets the AI write a field.
func (p *formPage) write(field string, done func(string)) {
	a, w, f := p.app, p.writing[field], p.fields
	w.busy, w.failure = true, ""
	about := ai.Card{
		Name: f.Name, Tags: slices.Clone(f.Tags), Description: f.Description, Personality: f.Personality, Scenario: f.Scenario,
		FirstMessage: f.FirstMessage, AlternateGreetings: slices.Clone(f.AlternateGreetings), ExampleDialogues: slices.Clone(f.ExampleDialogues),
	}
	instructions := w.instructions
	settled := a.settled()
	fetched(a, func(ctx context.Context) (string, error) {
		settled()
		return a.AI.Field(ctx, field, about, instructions)
	}, func(text string, err error) {
		if w.busy = false; err != nil {
			w.failure = a.aiProblem(err).text
			return
		}
		w.open, w.instructions = false, ""
		done(text)
	})
}

func (p *formPage) drawWriter(c *ui.Column, field string, done func(string)) {
	w := p.writing[field]
	if w == nil {
		w = &fieldWriter{}
		p.writing[field] = w
	}
	id := "form/write/" + field
	label, look := "✨ "+m("char_form_generate_button"), ui.Plain
	if w.busy {
		label, look = m("char_form_generating"), ui.Disabled
	}
	flow := c.Flow()
	if flow.Button(id, label, look) {
		p.write(field, done)
	}
	arrow := "▾"
	if w.open {
		arrow = "▴"
	}
	if flow.Button(id+"/more", arrow, ui.Plain) {
		w.open = !w.open
	}
	p.app.Explain(id+"/more", m("char_form_generate_extra_title"))
	flow.End()
	if w.open {
		_, entered := p.app.Edit(id+"/instructions", c.Row(1), &w.instructions, ui.Field{Placeholder: m("char_form_generate_extra_placeholder"), Submit: true})
		if entered && !w.busy {
			p.write(field, done)
		}
	}
	c.Error(w.failure)
}

// section can be opened, which puts the keyboard into the field in it.
func (p *formPage) section(c *ui.Column, id, heading string, start bool, field func() string, draw func(*ui.Column)) {
	open := false
	c.Collapse(id, heading, start, func(c *ui.Column) {
		if open = true; p.opened != nil && !p.opened[id] {
			p.app.Focus(field())
		}
		c.Gap(1)
		draw(c)
	})
	p.sections[id] = open
}

// first is the first field of a list, or the button that adds one.
func first(id string, count int) string {
	if count == 0 {
		return id + "/add"
	}
	return id + "/0"
}

func (p *formPage) area(c *ui.Column, id string, value *string, placeholder string, rows int) {
	p.app.Edit(id, c.Row(min(max(p.app.FieldHeight(*value, c.W), rows), 30)), value, ui.Field{Placeholder: placeholder, Multiline: true})
}

func (p *formPage) drawTexts(c *ui.Column) {
	f, tokens := &p.fields, p.tokens
	suffix := func(n int) string { return m("char_form_tokens_suffix", "count", itoa(n)) }
	section := func(field, heading string, count int, start bool, target func() string, draw func(*ui.Column)) {
		p.section(c, "form/section/"+field, heading+suffix(count), start, target, draw)
		c.Gap(1)
	}
	text := func(field, heading, placeholder string, count int, start bool, value *string) {
		section(field, heading, count, start, func() string { return "form/" + field }, func(c *ui.Column) {
			p.drawWriter(c, field, func(text string) { *value = text })
			p.area(c, "form/"+field, value, placeholder, 5)
		})
	}
	text("description", m("char_form_description_heading"), m("char_form_description_placeholder"), tokens.Description, true, &f.Description)
	p.section(c, "form/section/media", m("char_form_image_urls_heading")+p.number(len(f.Media)), false,
		func() string { return first("form/media", len(f.Media)) }, p.drawMedia)
	c.Gap(1)
	text("personality", m("char_form_personality_heading"), m("tui_char_form_personality_placeholder"), tokens.Personality, false, &f.Personality)
	text("scenario", m("char_form_scenario_heading"), m("char_form_scenario_placeholder"), tokens.Scenario, false, &f.Scenario)
	text("first_message", m("char_form_first_message_heading"), m("tui_char_form_first_message_placeholder"), tokens.FirstMessage, false, &f.FirstMessage)
	list := func(field, heading, add, remove, placeholder string, count, rows int, values *[]string) {
		section(field, heading+p.number(len(*values)), count, false, func() string { return first("form/"+field, len(*values)) }, func(c *ui.Column) {
			if field == "example_dialogues" {
				c.Faint(m("char_form_example_dialogues_label") + " {{char}} " + m("char_form_example_dialogues_talks"))
			}
			p.drawWriter(c, field, func(text string) { *values = append(*values, text) })
			for i := range *values {
				inside := &ui.Column{UI: c.UI, X: c.X, Y: c.Y, W: c.W - 4}
				id := "form/" + field + "/" + itoa(i)
				p.area(inside, id, &(*values)[i], placeholder, rows)
				if c.Button(id+"/remove", ui.Rect{X: c.X + c.W - 3, Y: c.Y, W: 3, H: 1}, "✕", ui.Plain) {
					*values = slices.Delete(*values, i, i+1)
					p.app.Forget("form/" + field + "/")
					break
				}
				c.Explain(id+"/remove", remove)
				c.Y = inside.Y + 1
			}
			flow := c.Flow()
			if flow.Button("form/"+field+"/add", add, ui.Plain) {
				*values = append(*values, "")
				p.app.Focus("form/" + field + "/" + itoa(len(*values)-1))
			}
			flow.End()
		})
	}
	list("alternate_greetings", m("tui_first_messages_other"), m("tui_first_messages_add"), m("tui_first_messages_remove"),
		m("tui_first_messages_placeholder"), tokens.Greetings, 3, &f.AlternateGreetings)
	list("example_dialogues", m("char_form_example_dialogues_heading"), m("char_form_add_example"), m("char_form_remove_example_dialogue"),
		"{{user}}: What are you doing here?\n{{char}}: *glances over* Waiting for you, obviously.", tokens.Dialogues, 4, &f.ExampleDialogues)
	section("system_prompt", m("char_form_system_prompt_heading"), tokens.SystemPrompt, false, func() string { return "form/system_prompt" }, func(c *ui.Column) {
		c.Label(m("char_form_system_prompt_body"))
		c.Gap(1)
		c.Faint(ai.DefaultSystemPrompt)
		c.Gap(1)
		p.area(c, "form/system_prompt", &f.SystemPrompt, m("char_form_system_prompt_placeholder"), 6)
	})
}

func (p *formPage) number(n int) string {
	if n == 0 {
		return ""
	}
	return m("char_form_count_suffix", "count", itoa(n))
}

func (p *formPage) drawMedia(c *ui.Column) {
	a, media := p.app, &p.fields.Media
	c.Faint(m("char_form_image_urls_body") + " https://example.com/image.png" + m("char_form_image_urls_body_after"))
	c.Gap(1)
	types := []string{m("char_form_media_type_image"), m("char_form_media_type_video")}
	for i := range *media {
		item, r, id := &(*media)[i], c.Row(1), "form/media/"+itoa(i)
		w := ui.SelectWidth(types)
		end := r.X + r.W
		button := func(name, label, tip string, enabled bool, do func()) {
			look := ui.Ghost
			if !enabled {
				look = ui.Disabled
			}
			if a.Button(id+"/"+name, ui.Rect{X: end, Y: r.Y, W: 3, H: 1}, label, look) {
				do()
			}
			a.Explain(id+"/"+name, tip)
		}
		show := itoa(i + 1)
		if a.Button(id+"/show", ui.Rect{X: r.X, Y: r.Y, W: 4, H: 1}, show, ui.Ghost) {
			p.image = len(slices.DeleteFunc(trimmedMedia((*media)[:i]), func(item data.Media) bool { return !complete(item.URL) }))
		}
		a.Explain(id+"/show", m("char_form_preview_image"))
		if changed, _ := a.Edit(id, ui.Rect{X: r.X + 4, Y: r.Y, W: r.W - w - 15, H: 1}, &item.URL, ui.Field{Placeholder: m("char_form_image_url_placeholder")}); changed {
			item.Type = mediaType(item.URL)
		}
		selected := 0
		if item.Type == "video" {
			selected = 1
		}
		a.Select(id+"/type", ui.Rect{X: end - w - 10, Y: r.Y, W: w, H: 1}, types, selected, func(choice int) { item.Type = []string{"image", "video"}[choice] })
		changed := false
		swap := func(j int) func() {
			return func() { (*media)[i], (*media)[j] = (*media)[j], (*media)[i]; changed = true }
		}
		end -= 9
		button("up", "↑", m("tui_move_up"), i > 0, swap(i-1))
		end += 3
		button("down", "↓", m("tui_move_down"), i < len(*media)-1, swap(i+1))
		end += 3
		button("remove", "✕", m("char_form_remove_image"), true, func() { *media = slices.Delete(*media, i, i+1); changed = true })
		if changed {
			a.Forget("form/media/")
			break
		}
	}
	flow := c.Flow()
	if flow.Button("form/media/add", m("char_form_add_image"), ui.Plain) {
		*media = append(*media, data.Media{Type: "image"})
		a.Focus("form/media/" + itoa(len(*media)-1))
	}
	flow.End()
}

// preview returns the media that may be loaded: hosts shouldn't be asked for
// an address that is still being typed.
func (p *formPage) preview() (media []data.Media, waiting bool) {
	if a := p.app; len(a.dialogs) == 0 && a.menu == nil { // which only take the keyboard for a while
		p.typing = a.Current()
	}
	for i, item := range p.fields.Media {
		item.URL = strings.TrimSpace(item.URL)
		switch {
		case item.URL == "":
		case p.typing == "form/media/"+itoa(i) && p.app.pictures.byURL[item.URL] == nil:
			waiting = true
		case complete(item.URL):
			media = append(media, item)
		}
	}
	return media, waiting
}

func (p *formPage) drawName(c *ui.Column) {
	c.Label(m("char_form_name_label"))
	p.app.Edit("form/name", c.Row(1), &p.fields.Name, ui.Field{Placeholder: m("char_form_name_placeholder")})
	c.Gap(1)
}

func (p *formPage) drawDetails(c *ui.Column) {
	a, f := p.app, &p.fields
	media, waiting := p.preview()
	c.Label(m("char_form_image_label"))
	view := viewer{media: media, name: f.Name, index: p.image, cover: true, change: func(index int) { p.image = index }}
	view.press = func() { a.enlarge(view) }
	height := min(int(float64(c.W)/a.CellRatio()), a.Screen().H/2)
	if len(media) == 0 {
		height = 3
	}
	a.viewer("form/image", c.Row(height), view)
	if waiting {
		c.Faint(m("char_form_image_preview_hint"))
	}
	c.Gap(1)
	c.Label(m("char_form_language_label"))
	all, names, selected := languages.All, []string{}, -1
	for i, language := range all {
		names = append(names, language.Name)
		if language.Code == f.Language {
			selected = i
		}
	}
	if selected < 0 {
		selected = len(names)
		names = append(names, f.Language+" "+m("char_form_language_unrecognized"))
	}
	a.Select("form/language", c.Row(1), names, selected, func(i int) {
		if i < len(all) {
			f.Language = all[i].Code
		}
	})
	c.Gap(1)

	label := m("char_form_tags_label")
	if len(f.Tags) > 0 {
		label += p.number(len(f.Tags))
	}
	p.section(c, "form/tags", label, false, func() string { return "form/tag/custom" }, func(c *ui.Column) {
		p.picker.draw(c, "form/tag", f.Tags, func(tag string) { f.Tags = toggle(f.Tags, tag) })
	})
	if len(f.Tags) > 0 {
		c.Faint(strings.Join(f.Tags, ", "))
	}
	p.drawWriter(c, "tags", func(text string) {
		for _, tag := range tags.Split(text) {
			if !slices.Contains(f.Tags, tag) {
				f.Tags = append(f.Tags, tag)
			}
		}
	})
	flow := c.Flow()
	if flow.Button("form/guidelines", "? "+m("char_form_tag_guidelines_title"), ui.Ghost) {
		not := " " + m("char_form_tag_guidelines_not") + " "
		a.confirm(confirmation{title: m("char_form_tag_guidelines_heading"), confirm: m("char_form_tag_guidelines_got_it"), only: true, message: strings.Join([]string{
			"• " + m("char_form_tag_guidelines_lowercase") + " fantasy," + not + "Fantasy.",
			"• " + m("char_form_tag_guidelines_hyphens") + " monster-girl," + not + "monster girl.",
			"• " + m("char_form_tag_guidelines_separate"),
			"• " + m("char_form_tag_guidelines_pick"),
		}, "\n")})
	}
	flow.End()
	c.Gap(1)

	c.Checkbox("form/nsfw", m("char_form_nsfw_label"), &f.NSFW)
	c.Checkbox("form/comments", m("char_form_comments_enabled_label"), &f.CommentsEnabled)
	if len(media) > 1 {
		c.Checkbox("form/slideshow", m("tui_char_form_slideshow_label"), &f.SlideshowEnabled)
	}
	if p.id != "" {
		return
	}
	if a.registered() {
		c.Checkbox("form/local", m("char_form_keep_local_only_label"), &p.localOnly)
		return
	}
	c.DisabledCheckbox(m("char_form_keep_local_only_label"), true)
	c.Gap(1)
	c.Faint(m("char_form_guest_notice_before"))
	flow = c.Flow()
	if flow.Button("form/account", m("char_form_guest_create_account"), ui.Plain) {
		a.withAccount(func() {}) // which leads back here
	}
	flow.End()
	c.Faint(m("char_form_guest_notice_after"))
}
