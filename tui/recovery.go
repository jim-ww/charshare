package tui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"charshare/core/backup"
	"charshare/core/card"
	"charshare/core/data"
	"charshare/core/share"
	"charshare/core/social"
	"charshare/native"
	"charshare/tui/ui"
)

// recovery lets the user pick another character for a chat, because it's gone
// or because they want to.
type recovery struct {
	app       *App
	chatID    string
	done      func()
	query     string
	found     []*data.Character
	searching context.CancelFunc // nil if it isn't
	busy      bool
	failure   string
}

func (p *recovery) draw(r ui.Rect, chat *data.Chat, missing bool) {
	a := p.app
	w := min(r.W-2, 70)
	a.Scroll("chat/recovery", ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y, W: w, H: r.H}, false, func(c *ui.Column) {
		c.Gap(1)
		if missing {
			c.Heading(m("chat_recovery_error_heading"))
			c.Faint(m("tui_chat_recovery_error_body", "id", chat.CharacterID))
			c.Gap(1)
			if c.Flow().Button("chat/recovery/wait", m("chat_recovery_wait_longer"), ui.Plain) {
				timeout := loadTimeout
				if load := a.loads[chat.CharacterID]; load != nil {
					timeout = load.timeout * 2
				}
				a.loadCharacter(chat.CharacterID, timeout)
			}
		} else {
			c.Heading(m("chat_recovery_manual_heading"))
			c.Faint(m("chat_recovery_manual_body"))
			c.Gap(1)
			if c.Flow().Button("chat/recovery/cancel", m("chat_recovery_cancel"), ui.Plain) {
				p.done()
			}
		}
		c.Gap(2)
		c.Error(p.failure)
		field := c.Row(1)
		if p.searching != nil {
			field.W -= 2
			a.Spinner(field.X+field.W+1, field.Y)
		}
		if changed, _ := a.Edit("chat/recovery/query", field, &p.query, ui.Field{Placeholder: m("chat_recovery_search_placeholder")}); changed {
			p.search()
		}
		c.Gap(1)
		words := strings.Fields(strings.ToLower(p.query))
		pick := func(character *data.Character, note string) {
			id := "chat/recovery/pick/" + character.ID
			row := c.Row(1)
			if a.row(id, row, false) && !p.busy {
				p.pick(character)
			}
			x := row.X + 2 + a.Print(row.X+2, row.Y, ui.Truncate(ui.OneLine(character.Name), row.W-12), ui.Style{Color: a.Theme.BaseContent})
			a.Print(x+1, row.Y, note, ui.Style{Color: a.Theme.Faint()})
		}
		for _, own := range a.own {
			if own.Character != nil && social.Matches(own.Character, words) {
				pick(own.Character, m("chat_recovery_yours_badge"))
			}
		}
		for _, character := range p.found {
			pick(character, "")
		}
		c.Gap(1)
		c.Faint("── " + m("chat_recovery_or") + " ──")
		c.Gap(1)
		if c.Flow().Button("chat/recovery/file", m("chat_recovery_upload_label"), ui.Plain) {
			a.openFile(m("chat_recovery_upload_label"), m("char_import_json_formats"), []string{".json", ".png"}, p.upload)
		}
		c.Gap(2)
	})
}

func (p *recovery) search() {
	a := p.app
	if p.searching != nil {
		p.searching()
		p.searching = nil
	}
	query := strings.TrimSpace(p.query)
	if query == "" {
		p.found = nil
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	p.searching, p.failure = cancel, ""
	fetched(a, func(context.Context) ([]*data.Character, error) {
		select { // for more typing
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(saveDelay):
		}
		return a.Social.Search(ctx, query, nil)
	}, func(found []*data.Character, err error) {
		if ctx.Err() != nil {
			return
		}
		cancel()
		p.searching = nil
		if p.found = found; err != nil {
			p.failure = problem(err)
		}
	})
}

func (p *recovery) use(characterID string) {
	p.app.updateChat(p.chatID, map[string]any{"character_id": characterID})
	p.done()
}

func (p *recovery) pick(character *data.Character) {
	if character.Author != p.app.pubkey() {
		p.app.saveCharacter(character, true)
		p.app.cache[character.ID] = character
	}
	p.use(character.ID)
}

func (p *recovery) upload(_ string, content []byte) {
	a := p.app
	p.busy, p.failure = true, ""
	fetched(a, func(ctx context.Context) (*data.OwnCharacter, error) {
		fields, err := backup.ParseCharacter(content)
		if err != nil {
			return nil, err
		}
		return a.Social.SaveCharacter(ctx, social.CharacterDraft{CharacterFields: fields}, true)
	}, func(own *data.OwnCharacter, err error) {
		if p.busy = false; err != nil {
			p.failure = problem(err)
			return
		}
		a.showOwn(own)
		p.use(own.ID)
	})
}

// siteImport waits for a chat site to send a character and a conversation.
type siteImport struct {
	app      *App
	server   native.SiteImport
	failure  string
	messages bool
	handled  bool // sites may send more than one request
	then     func(card card.Draft, history []data.Message)
}

func (a *App) openSiteImport(then func(card card.Draft, history []data.Message)) {
	d := &siteImport{app: a, messages: true, then: then}
	a.dialogs = append(a.dialogs, d)
	if err := d.server.Start(func(body []byte) {
		chat, err := card.ParseSiteChat(body)
		a.Do(func() { d.receive(chat, err) })
	}); err != nil {
		d.failure = err.Error()
	}
}

func (d *siteImport) receive(chat card.SiteChat, err error) {
	if d.handled {
		return
	}
	if err != nil {
		d.failure = m("chat_site_import_no_request_error")
		return
	}
	d.close()
	var history []data.Message
	if d.messages {
		for _, message := range chat.History {
			history = append(history, data.Message{Role: data.Role(message.Role), Content: message.Content})
		}
	}
	d.then(chat.Card, history)
}

func (d *siteImport) close() {
	d.handled = true
	d.app.close(d)
	go d.server.Stop() // waits for the answer that's being sent
}

func (d *siteImport) draw() {
	a := d.app
	if a.Modal("site", 70, 24, func(c *ui.Column) {
		c.Heading(m("chat_site_import_heading"))
		c.Faint(m("chat_site_import_works_with"))
		c.Gap(1)
		c.Label("1. " + m("chat_site_import_step1"))
		c.Label("2. " + m("chat_site_import_step2_before"))
		if c.Flow().Button("site/copy", native.SiteImportURL, ui.Plain) {
			a.Copy(native.SiteImportURL)
			a.notify(m("landing_copied"), noticeSuccess, noticeTime)
		}
		c.Gap(1)
		c.Label("3. " + m("chat_site_import_step3"))
		c.Label("4. " + m("chat_site_import_step4"))
		c.Gap(1)
		c.Checkbox("site/messages", m("chat_site_import_include_messages"), &d.messages)
		c.Gap(1)
		if d.server.Running() {
			a.Spinner(c.X, c.Y)
			a.Print(c.X+2, c.Y, m("chat_site_import_waiting"), ui.Style{Color: a.Theme.Faint()})
			c.Gap(1)
		}
		c.Error(d.failure)
		c.Gap(1)
		flow := c.Flow()
		if flow.Button("site/cancel", m("chat_site_import_cancel"), ui.Plain) {
			d.close()
		}
		flow.End()
	}) {
		d.close()
	}
}

// importSiteChat adds a chat of another site to a character that is here.
func (a *App) importSiteChat(characterID string) {
	a.openSiteImport(func(_ card.Draft, history []data.Message) {
		if c := a.character(characterID); c != nil {
			a.startChat(c, history)
			return
		}
		a.createChat(&data.Character{ID: characterID}, a.personaFor(characterID), history)
	})
}

// sharedPage shows the conversation in a share link.
type sharedPage struct {
	app       *App
	failed    bool
	chat      *data.Chat
	character *data.Character
	userName  string
}

func newSharedPage(a *App, encoded string) *sharedPage {
	p := &sharedPage{app: a}
	a.Forget("shared")
	shared, err := share.Decode(encoded)
	if err != nil {
		p.failed = true
		return p
	}
	p.chat = &data.Chat{ID: "shared"}
	p.chat.Name = shared.ChatName
	for _, message := range shared.Messages {
		at := data.Time(message.CreatedAt)
		p.chat.Messages = append(p.chat.Messages, data.Message{Role: data.Role(message.Role), Content: message.Content, CreatedAt: at, UpdatedAt: at})
	}
	p.character = &data.Character{ID: shared.CharacterID}
	p.character.Name = shared.CharacterName
	if shared.CharacterImageURL != nil {
		p.character.Media = []data.Media{{URL: *shared.CharacterImageURL, Type: "image"}}
	}
	p.userName = m("shared_chat_you")
	if shared.UserName != nil {
		p.userName = *shared.UserName
	}
	return p
}

func (p *sharedPage) leave() {}

func (p *sharedPage) draw(r ui.Rect) {
	a := p.app
	w := min(r.W-2, 100)
	r.X, r.W = r.X+(r.W-w)/2, w
	open := func(at ui.Rect) {
		if a.Button("shared/open", at, m("shared_chat_open_app"), ui.Plain) {
			a.visit(route{page: "characters"})
		}
	}
	width := ui.ButtonWidth(m("shared_chat_open_app"))
	if p.failed {
		c := a.Column(ui.Rect{X: r.X, Y: r.Y + 2, W: r.W})
		c.Faint(m("shared_chat_not_found"))
		c.Gap(1)
		open(ui.Rect{X: c.X, Y: c.Y, W: width, H: 1})
		return
	}
	view := func() { a.visit(route{page: "character", id: p.character.ID}) }
	a.avatar(r.X, r.Y+1, p.character.Name, firstImage(p.character.Media))
	if a.Clicked(ui.Rect{X: r.X, Y: r.Y + 1, W: avatarWidth, H: avatarHeight}) {
		view()
	}
	a.Print(r.X+6, r.Y+1, ui.Truncate(ui.OneLine(p.chat.Name), r.W-width-8), ui.Style{Color: a.Theme.BaseContent, Bold: true})
	name := ui.Truncate(ui.OneLine(p.character.Name), r.W-width-10)
	if a.Button("shared/character", ui.Rect{X: r.X + 5, Y: r.Y + 2, W: ui.ButtonWidth(name), H: 1}, name, ui.Ghost) {
		view()
	}
	open(ui.Rect{X: r.X + r.W - width, Y: r.Y + 1, W: width, H: 1})
	a.Scroll("shared", ui.Rect{X: r.X, Y: r.Y + 4, W: r.W, H: r.H - 4}, false, func(c *ui.Column) {
		for i := range p.chat.Messages {
			message := &p.chat.Messages[i]
			message.ID = "shared/" + strconv.Itoa(i)
			a.drawMessage(c, message, bubbleContext{chat: p.chat, character: p.character, userName: p.userName, readonly: true})
		}
	})
}
