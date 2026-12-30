package tui

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/share"
	"charshare/tui/ui"
)

const (
	sidebarWidth = 34
	wideSettings = 130 // from here on they are next to the chat
	webURL       = "https://jim-ww.github.io/charshare"
)

// chatPage has the list of chats, and the chosen one if there is an ID.
type chatPage struct {
	app      *App
	id       string
	greeting bool // being added
	composer composer
	recovery *recovery // to pick another character
	manual   bool      // the user wants to
	settings bool
	newURL   string // of a background
	badURL   bool
	messageList
}

func newChatPage(a *App, id string, pick bool) *chatPage {
	p := &chatPage{app: a, id: id, manual: pick}
	a.Forget("chat/")
	if id != "" {
		a.Focus(composerID)
		if chat := a.chats[id]; chat != nil {
			a.editGoesOn(chat)
		}
	}
	return p
}

// editGoesOn is for one that was open when the user left the chat.
func (a *App) editGoesOn(chat *data.Chat) {
	if chat.EditingMessageID != "" {
		a.Focus(editID)
	}
}

// leave deletes the chat if it never became a conversation.
func (p *chatPage) leave() {
	a := p.app
	if r := a.route(); r.page == "chats" && r.id == p.id {
		return
	}
	if chat := a.chats[p.id]; chat != nil && len(chat.Messages) <= 1 && a.generating[p.id] == nil {
		a.deleteChat(p.id)
	}
}

func (p *chatPage) draw(r ui.Rect) {
	a := p.app
	if p.id != "" {
		a.MainScroll("chat/messages/" + p.id)
		a.Home(composerID)
	}
	main := r
	if wide := r.W >= 90 && !a.view.HideChats; wide || p.id == "" {
		side := r
		if wide {
			side.W = sidebarWidth
			main.X, main.W = side.W+1, r.W-side.W-1
			for y := range r.H {
				a.Print(side.W, r.Y+y, "│", ui.Style{Color: a.Theme.Base300})
			}
		}
		p.drawSidebar(side)
		if !wide {
			return
		}
	}
	chat := a.chats[p.id]
	switch {
	case p.id == "":
		c := a.Column(ui.Rect{X: main.X + 2, Y: main.Y + main.H/2 - 1, W: main.W - 4})
		c.Print(main.X+main.W/2-1, c.Y, "💬", ui.Style{Color: a.Theme.Faint()})
		c.Gap(1)
		for _, line := range ui.Wrap([]ui.Span{{Text: m("chats_empty_state"), Style: ui.Style{Color: a.Theme.Faint()}}}, c.W) {
			a.PrintLine(c.X+(c.W-lineWidth(line))/2, c.Y, line)
			c.Y++
		}
	case chat != nil:
		p.drawChat(main, chat)
	case a.list[p.id] == nil:
		a.Print(main.X+2, main.Y+1, data.ErrChatNotFound.Error(), ui.Style{Color: a.Theme.Faint()})
	case a.chatFailures[p.id] != nil:
		c := a.Column(ui.Rect{X: main.X + 2, Y: main.Y + 1, W: main.W - 4})
		c.Error(a.chatFailures[p.id].Error())
		c.Gap(1)
		if c.Flow().Button("chat/retry", m("core_retry"), ui.Primary) {
			a.openChat(p.id)
		}
	default:
		a.Spinner(main.X+2, main.Y+1)
		a.Print(main.X+4, main.Y+1, m("core_loading"), ui.Style{Color: a.Theme.Faint()})
	}
}

func lineWidth(line ui.Line) (width int) {
	for _, span := range line {
		width += ui.Width(span.Text)
	}
	return width
}

// The list of chats.

type chatGroup struct {
	characterID string
	chats       []*data.ChatSummary // most recent first
}

// chatGroups must not be changed. It's worked out again after chats change.
func (a *App) chatGroups() []chatGroup {
	if a.groups == nil {
		a.groups = a.groupChats()
	}
	return a.groups
}

func (a *App) groupChats() []chatGroup {
	out := []chatGroup{}
	at := map[string]int{}
	for _, id := range a.chatOrder {
		chat := a.list[id]
		i, known := at[chat.CharacterID]
		if !known {
			i = len(out)
			at[chat.CharacterID] = i
			out = append(out, chatGroup{characterID: chat.CharacterID})
		}
		out[i].chats = append(out[i].chats, chat)
	}
	latest := func(x, y *data.ChatSummary) int { return cmp.Compare(y.LastActivity, x.LastActivity) }
	for _, group := range out {
		slices.SortStableFunc(group.chats, latest)
	}
	slices.SortStableFunc(out, func(x, y chatGroup) int { return latest(x.chats[0], y.chats[0]) })
	return out
}

// shown is the chat that a group's row stands for: the open one, or the most
// recent.
func (p *chatPage) shown(group chatGroup) *data.ChatSummary {
	for _, chat := range group.chats {
		if chat.ID == p.id {
			return chat
		}
	}
	return group.chats[0]
}

func (a *App) messageCount(chat *data.ChatSummary) string {
	count := chat.Shown
	if count == 1 {
		return m("chat_message_count_one")
	}
	return m("chat_message_count", "count", strconv.Itoa(count))
}

// row is a part of a list that can be opened.
func (a *App) row(id string, r ui.Rect, selected bool) bool {
	focused, pressed := a.Pressable(id, r)
	fill, bar := a.Theme.Base200, ui.Style{Color: a.Theme.Border()}
	if focused {
		fill, bar.Color = a.Theme.Base300.Mix(a.Theme.Primary, 0.25), a.Theme.Primary
	}
	if focused || selected {
		a.Fill(r, fill)
		for y := range r.H {
			a.Print(r.X, r.Y+y, "▎", bar)
		}
	}
	return pressed
}

func (p *chatPage) drawSidebar(r ui.Rect) {
	a := p.app
	list := r
	if chat := a.list[p.id]; chat != nil {
		if c := a.character(chat.CharacterID); c != nil {
			// A square, unless that leaves no space for the list.
			height := min(int(float64(r.W-2)/a.CellRatio())+1, r.H/2)
			list.H -= height + 1
			a.viewer("chat/image", ui.Rect{X: r.X + 1, Y: r.Y + r.H - height, W: r.W - 2, H: height}, viewer{
				media: c.Media, name: c.Name, index: int(chat.ImageIndex), cover: true,
				press:  func() { a.enlargeChatImage(chat, c) },
				change: func(index int) { a.updateChat(chat.ID, map[string]any{"image_index": index}) },
			})
		}
	}
	a.Scroll("chats", list, false, func(c *ui.Column) {
		defer a.Group("chats")()
		groups, start := a.chatGroups(), ""
		if len(groups) > 0 {
			start = "chats/" + groups[0].characterID
			if chat := a.list[p.id]; chat != nil {
				start = "chats/" + chat.CharacterID
			} else {
				a.Home(start)
			}
			a.StartGroup("chats", start)
		}
		if len(groups) == 0 {
			c.Gap(1)
			c.X, c.W = c.X+1, c.W-2
			c.Faint(m("chat_sidebar_no_conversations"))
		}
		for _, group := range groups {
			p.drawGroup(c, group)
		}
		if current := a.Current(); len(groups) > 0 && strings.HasPrefix(current, "chats/") && !a.Reachable(current) {
			a.Focus(start) // as that chat is gone
		}
	})
}

func (p *chatPage) drawGroup(c *ui.Column, group chatGroup) {
	a, shown := p.app, p.shown(group)
	id := "chats/" + group.characterID
	expanded := a.expandedChats[group.characterID] && len(group.chats) > 1

	r := c.Row(3)
	width := r.W
	buttons := func() {}
	if len(group.chats) > 1 {
		label := strconv.Itoa(len(group.chats)) + " ▾"
		if expanded {
			label = strconv.Itoa(len(group.chats)) + " ▴"
		}
		width -= ui.ButtonWidth(label)
		x := r.X + width - 3
		buttons = func() {
			defer a.MouseOnly()()
			if a.Button(id+"/more", ui.Rect{X: x, Y: r.Y, W: ui.ButtonWidth(label), H: 1}, label, ui.Ghost) {
				a.expandedChats[group.characterID] = !expanded
			}
			a.Explain(id+"/more", m("chat_sidebar_show_other_conversations"))
		}
	}
	width -= 3
	if a.row(id, ui.Rect{X: r.X, Y: r.Y, W: width, H: 2}, p.id == shown.ID && !expanded) || a.Focused(id) && a.Hit("right") {
		a.visit(route{page: "chats", id: shown.ID})
	}
	if !expanded && !a.Visible(r, 5) && !a.Focused(id) { // keys can be about the one with the keyboard
		return
	}
	a.needCharacter(group.characterID)
	character := a.character(group.characterID)
	name, image := m("chat_sidebar_unknown_character"), ""
	if character != nil {
		name, image = character.Name, firstImage(character.Media)
	}
	if a.Visible(r, 5) {
		a.avatar(r.X+1, r.Y, orUnknown(character), image)
	}
	text := width - 7
	a.Print(r.X+6, r.Y, ui.Truncate(ui.OneLine(name), text), ui.Style{Color: a.Theme.BaseContent, Bold: true})
	about := a.messageCount(shown)
	if character == nil || shown.Name != character.Name {
		about = ui.Truncate(ui.OneLine(shown.Name), max(text-ui.Width(about)-3, 0)) + " · " + about
	}
	a.Print(r.X+6, r.Y+1, ui.Truncate(about, text), ui.Style{Color: a.Theme.Faint()})
	buttons()
	p.chatMenu(id+"/menu", ui.Rect{X: r.X + r.W - 3, Y: r.Y, W: 3, H: 1}, shown)
	if !expanded {
		return
	}
	c.Y--
	for _, chat := range group.chats {
		r := c.Row(1)
		id := "chats/each/" + chat.ID
		if a.row(id, ui.Rect{X: r.X + 5, Y: r.Y, W: r.W - 8, H: 1}, p.id == chat.ID) || a.Focused(id) && a.Hit("right") {
			a.visit(route{page: "chats", id: chat.ID})
		}
		count := a.messageCount(chat)
		name := ui.Truncate(ui.OneLine(chat.Name), max(r.W-10-ui.Width(count), 0))
		x := r.X + 6 + a.Print(r.X+6, r.Y, name, ui.Style{Color: a.Theme.BaseContent})
		a.Print(x+1, r.Y, count, ui.Style{Color: a.Theme.Faint()})
		p.chatMenu(id+"/menu", ui.Rect{X: r.X + r.W - 3, Y: r.Y, W: 3, H: 1}, chat)
	}
	c.Gap(1)
}

func orUnknown(c *data.Character) string {
	if c == nil {
		return "?"
	}
	return c.Name
}

func (p *chatPage) chatMenu(id string, r ui.Rect, chat *data.ChatSummary) {
	a := p.app
	defer a.MouseOnly()()
	a.Menu(id, r, "⋮", ui.Ghost, []ui.Item{
		{Label: m("chat_sidebar_rename"), Do: func() { a.renameChat(chat) }},
		{Label: m("chat_sidebar_share_link"), Do: func() { a.shareChat(chat) }},
		{Label: m("chat_sidebar_export"), Do: func() {
			a.saveFile(safeName(chat.Name, "chat")+".json", func() ([]byte, error) {
				out, err := a.Data.ExportChat(chat.ID)
				return []byte(out), err
			}, nil).ordered = true
		}},
		{Label: m("chat_sidebar_view_character"), Do: func() { a.visit(route{page: "character", id: chat.CharacterID}) }},
		{Label: m("tui_key_persona"), Do: func() { a.chooseChatPersona(chat.ID) }},
		{Label: m("tui_chat_change_character"), Do: func() { a.visit(route{page: "chats", id: chat.ID, query: "pick"}) }},
		{Label: m("tui_chat_import_file"), Do: func() { a.importChat(chat.CharacterID) }},
		{Label: m("tui_chat_import_site"), Do: func() { a.importSiteChat(chat.CharacterID) }},
		{Label: m("chat_sidebar_delete"), Do: func() {
			about := m("tui_chat_delete_message", "name", chat.Name, "count", a.messageCount(chat), "date", time.UnixMilli(int64(chat.LastActivity)).Format("Jan 2, 2006, 15:04"))
			a.ask(m("chat_sidebar_delete_title"), about, m("chat_sidebar_delete_confirm"), true, func() {
				if a.route().id == chat.ID {
					a.visit(route{page: "chats"})
				}
				a.deleteChat(chat.ID)
			})
		}},
	})
	a.Explain(id, m("chat_sidebar_more_options"))
}

func (a *App) renameChat(chat *data.ChatSummary) {
	a.prompt(m("chat_sidebar_rename_title"), m("chat_sidebar_rename_confirm"), func(values []string) {
		if values[0] != chat.Name {
			a.updateChat(chat.ID, map[string]any{"name": values[0]})
		}
	}, &promptField{value: chat.Name})
}

func (a *App) enlargeChatImage(chat *data.ChatSummary, c *data.Character) {
	a.enlarge(viewer{
		media: c.Media, name: c.Name, index: int(chat.ImageIndex),
		change: func(index int) { a.updateChat(chat.ID, map[string]any{"image_index": index}) },
	})
}

func (a *App) shareChat(chat *data.ChatSummary) {
	c := a.character(chat.CharacterID)
	if c == nil {
		return
	}
	shared := share.Chat{Version: share.FormatVersion, ChatName: chat.Name, CharacterID: c.ID, CharacterName: c.Name}
	if image := firstImage(c.Media); image != "" {
		shared.CharacterImageURL = &image
	}
	if name := a.chatUserName(chat.PersonaID); name != "" {
		shared.UserName = &name
	}
	stored(a, func() (string, error) {
		chat, err := a.Data.Chat(chat.ID)
		if err != nil {
			return "", err
		}
		for _, message := range chat.ActivePath() {
			shared.Messages = append(shared.Messages, share.Message{Role: string(message.Role), Content: message.Content, CreatedAt: int64(message.CreatedAt)})
		}
		return share.Encode(shared)
	}, func(encoded string, err error) {
		if err != nil {
			a.notifyError(err)
			return
		}
		a.Copy(webURL + "/shared?d=" + encoded)
		a.notify(m("chat_sidebar_share_link_copied"), noticeSuccess, noticeTime)
	})
}

// chatUserName is who the user plays as in a chat, or "".
func (a *App) chatUserName(personaID data.Ref) string {
	if p := a.persona(string(personaID)); p != nil {
		return a.personaName(p)
	}
	if a.account != nil && a.account.Profile != nil {
		return a.account.Profile.Username
	}
	return ""
}

// The chosen chat.

func (p *chatPage) drawChat(r ui.Rect, chat *data.Chat) {
	a := p.app
	a.needCharacter(chat.CharacterID)
	character := a.character(chat.CharacterID)
	load := a.loads[chat.CharacterID]
	if missing := character == nil && load != nil && load.failed; missing || p.manual {
		if p.recovery == nil {
			p.recovery = &recovery{app: a, chatID: chat.ID, done: func() { a.replace(route{page: "chats", id: chat.ID}) }}
		}
		p.recovery.draw(r, chat, !p.manual)
		return
	}
	p.recovery = nil

	if background := string(chat.ActiveBackground); background != "" {
		if picture := a.pictures.get(background); picture.Picture != nil {
			a.Backdrop(r, picture.Picture)
		}
	}
	if p.settings {
		if a.Screen().W >= wideSettings {
			side := ui.Rect{X: r.X + r.W - sidebarWidth, Y: r.Y, W: sidebarWidth, H: r.H}
			r.W -= sidebarWidth
			a.Fill(side, a.Theme.Base100)
			for y := range side.H {
				a.Print(side.X, side.Y+y, "│", ui.Style{Color: a.Theme.Base300})
			}
			side.X, side.W = side.X+2, side.W-2
			a.Scroll("chat/settings", side, false, func(c *ui.Column) { p.drawSettings(c, chat) })
		} else if a.Modal("chat/settings", 44, 24, func(c *ui.Column) {
			a.Home("chat/persona")
			p.drawSettings(c, chat)
		}) {
			p.settings = false
		}
	}

	defer p.drawHeader(r, chat, character) // so that Tab goes there after the message box
	r.Y, r.H = r.Y+1, r.H-1
	if character == nil {
		a.Print(r.X+2, r.Y+1, m("char_list_loading"), ui.Style{Color: a.Theme.Faint()})
		return
	}
	p.greet(chat, character)
	p.navigate(chat, r)
	r.H -= p.composer.draw(a, r, chat, character)
	if a.Focused(composerID) {
		p.arrows(chat) // that the composer has no use for
	}
	p.drawMessages(r, chat, character)
}

func (p *chatPage) drawHeader(r ui.Rect, chat *data.Chat, character *data.Character) {
	a := p.app
	defer a.Group("chat/header")()
	a.StartGroup("chat/header", "chat/options")
	header := &ui.Column{UI: a.UI, X: r.X, Y: r.Y, W: r.W}
	left := header.Flow()
	if (a.Screen().W < 90 || a.view.HideChats) && left.Button("chat/list", "☰ "+m("navbar_nav_chats"), ui.Plain) {
		a.focusChats()
	}
	siblings := slices.Clone(a.chatsWith(chat.CharacterID))
	slices.SortStableFunc(siblings, func(x, y *data.ChatSummary) int { return cmp.Compare(x.CreatedAt, y.CreatedAt) })
	if len(siblings) > 1 {
		at := slices.IndexFunc(siblings, func(c *data.ChatSummary) bool { return c.ID == chat.ID })
		if left.Button("chat/back", m("chat_thread_switcher_back"), ui.Plain) {
			a.visit(route{page: "character", id: chat.CharacterID})
		}
		look := func(possible bool) ui.Look {
			if possible {
				return ui.Plain
			}
			return ui.Disabled
		}
		if left.Button("chat/previous", "‹", look(at > 0)) {
			a.visit(route{page: "chats", id: siblings[at-1].ID})
		}
		position := m("chat_thread_switcher_position", "current", strconv.Itoa(at+1), "total", strconv.Itoa(len(siblings)))
		if r.W < 80 {
			position = strconv.Itoa(at+1) + "/" + strconv.Itoa(len(siblings))
		}
		place := left.Next(ui.Width(position), 1)
		a.Print(place.X, place.Y, position, ui.Style{Color: a.Theme.BaseContent})
		if left.Button("chat/next", "›", look(at < len(siblings)-1)) {
			a.visit(route{page: "chats", id: siblings[at+1].ID})
		}
	}
	newChat, settings := "+ "+m("chat_new_chat_button"), "⚙ "+m("chat_settings_heading")
	if r.W < 80 {
		newChat, settings = "+", "⚙"
	}
	x := r.X + r.W - ui.ButtonWidth(settings)
	if a.Button("chat/new", ui.Rect{X: x - ui.ButtonWidth(newChat) - 1, Y: r.Y, W: ui.ButtonWidth(newChat), H: 1}, newChat, ui.Plain) && character != nil {
		a.createChat(character, string(chat.PersonaID), nil)
	}
	a.Explain("chat/new", m("chat_new_chat_button"))
	if a.Button("chat/options", ui.Rect{X: x, Y: r.Y, W: ui.ButtonWidth(settings), H: 1}, settings, ui.Plain) {
		p.settings = !p.settings
		switch wide := a.Screen().W >= wideSettings; {
		case wide && p.settings:
			a.Focus("chat/persona")
		case wide:
			a.Focus(composerID)
		}
	}
	a.Explain("chat/options", m("chat_settings_heading"))
}

func greeting(c *data.Character) string {
	greetings := append([]string{c.FirstMessage}, c.AlternateGreetings...)
	return greetings[rand.IntN(len(greetings))]
}

// greet starts an empty chat with one of the character's greetings.
func (p *chatPage) greet(chat *data.Chat, c *data.Character) {
	if p.greeting || chat.RootID != "" || c.FirstMessage == "" {
		return
	}
	p.greeting = true
	greeting, id := greeting(c), chat.ID
	p.app.readChat(id, func() (*data.Chat, error) {
		chat, err := p.app.Data.Chat(id)
		if err != nil || chat.RootID != "" {
			return chat, err
		}
		chat, _, err = p.app.Data.AddMessage(id, data.RoleCharacter, greeting)
		return chat, err
	}, func(err error) {
		if err != nil {
			p.app.notifyError(err)
			return // trying again would fail again
		}
		p.greeting = false
	})
}

func (p *chatPage) drawSettings(c *ui.Column, chat *data.Chat) {
	a := p.app
	top := c.Row(1)
	a.Print(top.X, top.Y, m("chat_settings_heading"), ui.Style{Color: a.Theme.BaseContent, Bold: true})
	if a.Button("chat/settings/close", ui.Rect{X: top.X + top.W - 3, Y: top.Y, W: 3, H: 1}, "✕", ui.Ghost) {
		p.settings = false
	}
	a.Explain("chat/settings/close", m("chat_settings_close"))
	c.Gap(1)
	c.Label(m("tui_chat_persona_label"))
	if a.Button("chat/persona", c.Row(1), orYou(a.chatUserName(chat.PersonaID))+" ▾", ui.Plain) {
		a.chooseChatPersona(chat.ID)
	}
	c.Gap(1)
	c.Label(m("chat_settings_ai_label"))
	if model := strings.TrimSpace(a.preferences.Provider.Model); model != "" {
		c.Faint(m("tui_chat_ai_model", "model", model))
	}
	if a.Button("chat/settings/ai", c.Row(1), m("tui_key_ai_settings")+"…", ui.Plain) {
		a.openSettings("ai")
	}
	c.Gap(1)
	c.Label(m("chat_settings_background_label"))
	use := func(url string) {
		a.updateChat(chat.ID, map[string]any{"active_background": data.Ref(url)})
	}
	none, look := m("chat_settings_background_none"), ui.Plain
	if chat.ActiveBackground == "" {
		none, look = "✓ "+none, ui.Selected
	}
	if a.Button("chat/background/none", c.Row(1), none, look) {
		use("")
	}
	for _, url := range chat.Backgrounds {
		c.Gap(1)
		r := c.Row(4)
		id := "chat/background/" + url
		if a.row(id, ui.Rect{X: r.X, Y: r.Y, W: r.W - 4, H: r.H}, string(chat.ActiveBackground) == url) {
			use(url)
		}
		a.Explain(id, m("chat_settings_background_use")+": "+url)
		if picture := a.pictures.get(url); picture.err != nil {
			a.Print(r.X+2, r.Y, ui.Truncate("⚠ "+url, r.W-7), ui.Style{Color: a.Theme.Faint()})
		} else {
			a.Image(ui.Rect{X: r.X + 1, Y: r.Y, W: r.W - 5, H: r.H}, picture.Picture, true, a.Theme.Base300)
		}
		if a.Button(id+"/delete", ui.Rect{X: r.X + r.W - 3, Y: r.Y, W: 3, H: 1}, "✕", ui.Danger) {
			a.changeChat(chat.ID, nil, func() (*data.Chat, error) { return a.Data.RemoveBackground(chat.ID, url) })
		}
		a.Explain(id+"/delete", m("chat_settings_background_delete"))
	}
	c.Gap(1)
	r := c.Row(1)
	add := ui.ButtonWidth(m("chat_settings_background_add"))
	changed, entered := a.Edit("chat/background/url", ui.Rect{X: r.X, Y: r.Y, W: r.W - add - 1, H: 1}, &p.newURL, ui.Field{Placeholder: m("chat_settings_background_placeholder"), Submit: true})
	p.badURL = p.badURL && !changed
	if (a.Button("chat/background/add", ui.Rect{X: r.X + r.W - add, Y: r.Y, W: add, H: 1}, m("chat_settings_background_add"), ui.Plain) || entered) && strings.TrimSpace(p.newURL) != "" {
		if address := strings.TrimSpace(p.newURL); isImageAddress(address) {
			p.newURL = ""
			a.changeChat(chat.ID, nil, func() (*data.Chat, error) { return a.Data.AddBackground(chat.ID, address) })
		} else {
			p.badURL = true
		}
	}
	if p.badURL {
		c.Error(m("chat_settings_background_invalid"))
	}
}

// generate runs a reply of the AI in a chat, unless one is being written.
func (a *App) generate(chatID string, r aiReply) {
	if err := a.policy.Allow(network.AI); err != nil {
		a.chatErrors[chatID] = a.aiProblem(err)
		if r.done != nil {
			r.done(err)
		}
		return
	}
	a.reply(chatID, r)
}

func (a *App) stopGenerating(chatID string) {
	if g := a.generating[chatID]; g != nil {
		g.cancel()
	}
}

const composerID, editID = "chat/composer", "chat/edit"
