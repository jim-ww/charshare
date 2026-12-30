package tui

import (
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"charshare/core/data"
	"charshare/tui/ui"
)

// messageList is what the keys know about the messages of a chat. One of them
// is always selected, even while the user is writing.
type messageList struct {
	selected string // "" for the last one, also as others follow
	reveal   bool   // the selected one
	places   []place
	offset   int // of the scroll area
}

type place struct {
	id          string
	top, bottom int // in the scroll area
}

func (l *messageList) message(path []data.Message) *data.Message {
	if len(path) == 0 {
		return nil
	}
	for i := range path {
		if path[i].ID == l.selected {
			return &path[i]
		}
	}
	return &path[len(path)-1]
}

func (p *chatPage) scrollID() string { return "chat/messages/" + p.id }

// choose selects another message, further down for more than 0.
func (p *chatPage) choose(chat *data.Chat, by int) {
	path := p.app.conversation(chat).path
	message := p.message(path)
	if message == nil {
		return
	}
	at := slices.IndexFunc(path, func(m data.Message) bool { return m.ID == message.ID }) + by
	if at >= len(path)-1 {
		p.latest()
		return
	}
	p.selected, p.reveal = path[max(at, 0)].ID, true
}

func (p *chatPage) latest() {
	p.selected, p.reveal = "", false
	p.app.ScrollToEnd(p.scrollID())
}

func (p *chatPage) arrows(chat *data.Chat) {
	switch a := p.app; {
	case a.Hit("up"):
		p.choose(chat, -1)
	case a.Hit("down"):
		p.choose(chat, 1)
	}
}

// navigate handles the keys for moving through the messages, which work while
// writing as well.
func (p *chatPage) navigate(chat *data.Chat, r ui.Rect) {
	a := p.app
	if a.Focused(editID) || strings.HasPrefix(a.Current(), "chats/") {
		return
	}
	switch {
	case a.Combo("ctrl+k"):
		p.choose(chat, -1)
	case a.Combo("ctrl+j"):
		p.choose(chat, 1)
	case a.Combo("ctrl+u"):
		a.ScrollBy(p.scrollID(), -max(r.H/2, 1))
	case a.Combo("ctrl+d"):
		a.ScrollBy(p.scrollID(), max(r.H/2, 1))
	case a.Combo("ctrl+end"):
		p.latest()
	case a.Combo("ctrl+`", "ctrl+ "):
		p.composer.tall = !p.composer.tall
	case a.Combo("ctrl+shift+e"):
		a.Replace(composerID, &chat.Draft, "")
		a.updateChatSoon(chat.ID, "draft", "")
	case a.Combo("ctrl+shift+y"):
		a.copyText(chat.Draft)
	}
	writing := a.Focused(composerID)
	if writing && (a.Selecting() || strings.Contains(chat.Draft, "\n") || a.FieldHeight(chat.Draft, min(r.W-2, 110)) > 1) {
		return // they move the cursor
	}
	if !writing && !a.Idle() {
		return
	}
	message := p.message(a.conversation(chat).path)
	switch {
	case !writing && a.Hit("enter"):
		a.Focus(composerID)
	case message != nil && (!writing || chat.Draft == "") && a.Hit("left"):
		a.Press("chat/message/" + message.ID + "/previous")
	case message != nil && (!writing || chat.Draft == "") && a.Hit("right"):
		a.Press("chat/message/" + message.ID + "/next")
	default:
		p.arrows(chat)
	}
}

// measureAll uses all cores if there is much to do. Otherwise it returns nil.
func measureAll(n int, needed func(int) bool, measure func(int) int) []int {
	const few = 100
	count := 0
	for i := range n {
		if needed(i) {
			count++
		}
	}
	if count < few {
		return nil
	}
	out := make([]int, n)
	var next atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for {
				start := int(next.Add(few)) - few
				if start >= n {
					return
				}
				for i := start; i < min(start+few, n); i++ {
					if needed(i) {
						out[i] = measure(i)
					}
				}
			}
		})
	}
	wg.Wait()
	return out
}

func (p *chatPage) drawMessages(r ui.Rect, chat *data.Chat, character *data.Character) {
	a := p.app
	conversation := a.conversation(chat)
	path := conversation.path
	selected := p.message(path)
	a.Scroll(p.scrollID(), r, true, func(c *ui.Column) {
		start := c.Y
		p.places = p.places[:0]
		c.X, c.W = c.X+1, c.W-2
		c.Gap(1)
		in := bubbleContext{chat: chat, character: character, userName: a.chatUserName(chat.PersonaID)}
		if in.userName == "" {
			in.userName = m("chat_bubble_default_user_name")
		}
		layout := messageLayout{name: character.Name, userName: in.userName, day: time.Now().Format(time.DateOnly), width: c.W}
		headers := map[headerKey]int{}
		measure := func(i int) int {
			return bubbleHeight(messageText(&path[i], in.userName, len(a.generating) > 0 && a.isStreaming(chat.ID, path[i].ID)), bubbleWidth(c.W))
		}
		// All of a long chat are unknown after opening it and resizing.
		bubbles := measureAll(len(path), func(i int) bool { return conversation.layouts[i].width != c.W }, measure)
		for i := range path {
			message, top := &path[i], c.Y
			in.selected = message == selected
			layout.id, layout.content, layout.selected = message.ID, message.Content, in.selected
			layout.streaming = len(a.generating) > 0 && a.isStreaming(chat.ID, message.ID)
			layout.version, layout.others = 0, 0
			if len(conversation.versions) > 0 {
				if versions := conversation.versions[message.ParentID]; len(versions) > 1 {
					layout.version, layout.others = slices.Index(versions, message.ID), len(versions)
				}
			}
			known := &conversation.layouts[i]
			if layout.height = known.height; layout != *known {
				key := headerKey{user: message.Role == data.RoleUser, streaming: layout.streaming, version: layout.version, others: layout.others}
				bubble := 0
				if bubbles != nil {
					bubble = bubbles[i]
				}
				if bubble == 0 {
					bubble = measure(i)
				}
				layout.height = a.messageHeight(message, in, c.W, bubble, key, headers)
			}
			// Keys can be about the selected one while it's out of view.
			if in.selected || string(chat.EditingMessageID) == message.ID || a.Visible(ui.Rect{Y: c.Y, H: layout.height}, 8) {
				a.drawMessage(c, message, in)
				layout.height = c.Y - top
			} else {
				c.Y += layout.height
			}
			*known = layout
			area := ui.Rect{X: r.X, Y: top, W: r.W - 1, H: c.Y - top}
			p.places = append(p.places, place{message.ID, top - start, c.Y - start})
			if message == selected && p.reveal {
				a.Reveal(area)
			}
			if a.Clicked(area) {
				p.selected = message.ID
			}
		}
	})
	offset := a.ScrollOffset(p.scrollID())
	if offset != p.offset && !p.reveal && selected != nil {
		p.follow(selected.ID, offset, r.H)
	}
	p.offset, p.reveal = offset, false
}

// follow selects a message that can be seen after scrolling.
func (p *chatPage) follow(selected string, offset, height int) {
	if p.app.ScrolledToEnd(p.scrollID()) && p.selected == "" {
		return
	}
	first, last := "", ""
	for _, place := range p.places {
		if place.bottom <= offset || place.top >= offset+height {
			continue
		}
		if place.id == selected {
			return
		}
		if first == "" {
			first = place.id
		}
		last = place.id
	}
	before := slices.IndexFunc(p.places, func(l place) bool { return l.id == selected && l.bottom <= offset })
	if p.selected = last; before >= 0 {
		p.selected = first
	}
}

// focusChats goes to the list of chats.
func (a *App) focusChats() {
	r := a.route()
	if a.view.HideChats {
		a.changeView(func(v *viewSettings) { v.HideChats = false })
	}
	chat := a.list[r.id]
	if r.page != "chats" || chat == nil || a.Screen().W < 90 {
		a.visit(route{page: "chats"})
		return
	}
	a.Focus("chats/" + chat.CharacterID)
}

func (a *App) copyText(text string) {
	if text != "" {
		a.Copy(text)
		a.notify(m("text_copied"), noticeSuccess, noticeTime)
	}
}

// listed is the chat that the keyboard is on in the list, and its row.
func (p *chatPage) listed() (chat *data.ChatSummary, row string) {
	row = p.app.Current()
	if id, ok := strings.CutPrefix(row, "chats/each/"); ok {
		return p.app.list[id], row
	}
	if id, ok := strings.CutPrefix(row, "chats/"); ok {
		for _, group := range p.app.chatGroups() {
			if group.characterID == id {
				return p.shown(group), row
			}
		}
	}
	return nil, ""
}

func (a *App) anotherChat(characterID string, personaID data.Ref) func() {
	return func() {
		if c := a.character(characterID); c != nil {
			a.createChat(c, string(personaID), nil)
		}
	}
}

// switchVersion shows the version after this one, or the first one.
func (p *chatPage) switchVersion(chat *data.Chat, message *data.Message) {
	versions := p.app.conversation(chat).versions[message.ParentID]
	if len(versions) == 0 {
		return
	}
	next := versions[(slices.Index(versions, message.ID)+1)%len(versions)]
	p.app.changeChat(chat.ID, func(chat *data.Chat) { switchBranch(chat, next) }, func() (*data.Chat, error) { return p.app.Data.SwitchBranch(chat.ID, next) })
}

func (p *chatPage) shortcuts() []shortcut {
	a, out := p.app, p.otherShortcuts()
	if a.chats[p.id] == nil || a.generating[p.id] == nil {
		return out
	}
	stop := shortcut{"s", m("tui_key_stop"), func() { a.stopGenerating(p.id) }, "ctrl+s"}
	if a.Focused(editID) {
		stop.combo = "" // it saves
	}
	return append([]shortcut{stop}, out...)
}

func (p *chatPage) otherShortcuts() []shortcut {
	a := p.app
	if chat, row := p.listed(); chat != nil {
		out := []shortcut{
			{"Enter", m("tui_key_open"), func() { a.visit(route{page: "chats", id: chat.ID}) }, ""},
			{"n", m("chat_new_chat_button"), a.anotherChat(chat.CharacterID, chat.PersonaID), ""},
			{"r", m("chat_sidebar_rename"), func() { a.renameChat(chat) }, ""},
			{"m", m("tui_key_menu"), a.press(row + "/menu"), ""},
			{"v", m("chat_sidebar_view_character"), func() { a.visit(route{page: "character", id: chat.CharacterID}) }, ""},
		}
		if len(a.chatsWith(chat.CharacterID)) > 1 {
			out = append(out, shortcut{"e", m("tui_key_all_chats"), func() {
				a.expandedChats[chat.CharacterID] = !a.expandedChats[chat.CharacterID]
				a.Focus("chats/" + chat.CharacterID)
			}, ""})
		}
		return out
	}
	chat := a.chats[p.id]
	if chat == nil {
		return nil
	}
	if a.Focused(editID) {
		label := m("chat_bubble_save")
		for _, message := range chat.Messages {
			if message.ID == string(chat.EditingMessageID) && message.Role == data.RoleUser {
				label = m("chat_bubble_save_only")
			}
		}
		return []shortcut{{"", label, a.press("chat/edit/save"), "ctrl+s"}}
	}
	if a.inNavBar() {
		return nil
	}
	var out []shortcut
	if !a.Focused(composerID) {
		out = append(out, shortcut{"i", m("tui_key_write"), func() { a.Focus(composerID) }, ""})
	}
	free, failure := a.generating[chat.ID] == nil, a.problemIn(chat.ID)
	if failure != nil {
		out = append(out, shortcut{"S", failure.settings(), func() { failure.open(a) }, ""})
	}
	settings := shortcut{"o", m("tui_key_options"), a.press("chat/options"), "ctrl+o"}
	message := p.message(a.conversation(chat).path)
	if message == nil {
		out = append(out, settings)
	} else {
		if message.Role == data.RoleUser && a.unanswered(chat) && free {
			out = append(out, shortcut{"R", m("tui_key_reply"), a.press("chat/reply"), "ctrl+r"})
		}
		if (!a.Focused(composerID) || chat.Draft == "") && len(a.conversation(chat).versions[message.ParentID]) > 1 {
			out = append(out, shortcut{"← →", m("tui_key_versions"), func() { p.switchVersion(chat, message) }, ""})
		}
		id := "chat/message/" + message.ID
		out = append(out, shortcut{"e", m("tui_key_edit"), a.press(id + "/edit"), "ctrl+e"})
		if message.Role == data.RoleCharacter && free {
			out = append(out, shortcut{"R", m("tui_key_regenerate"), a.press(id + "/again"), "ctrl+r"}, settings,
				shortcut{"c", m("tui_key_continue"), a.press(id + "/continue"), "ctrl+t"})
		} else {
			out = append(out, settings)
		}
		out = append(out,
			shortcut{"y", m("tui_key_copy"), func() {
				a.copyText(userMacro.ReplaceAllLiteralString(message.Content, orYou(a.chatUserName(chat.PersonaID))))
			}, "ctrl+y"},
			shortcut{"D", m("tui_key_delete"), a.press(id + "/delete"), "ctrl+shift+d"})
	}
	out = append(out, shortcut{"n", m("chat_new_chat_button"), a.anotherChat(chat.CharacterID, chat.PersonaID), ""})
	if free && !a.unanswered(chat) {
		out = append(out, shortcut{"a", m("tui_key_another"), a.press("chat/reply"), ""})
	}
	if free {
		out = append(out, shortcut{"w", m("chat_composer_generate_for_me"), a.press("chat/draft"), "ctrl+l"})
	}
	out = append(out, shortcut{"p", m("tui_key_persona"), func() { a.chooseChatPersona(chat.ID) }, ""},
		shortcut{"v", m("chat_sidebar_view_character"), func() { a.visit(route{page: "character", id: chat.CharacterID}) }, ""})
	if failure == nil {
		out = append(out, shortcut{"S", m("tui_key_ai_settings"), func() { a.openSettings("ai") }, ""})
	}
	if len(a.chatsWith(chat.CharacterID)) > 1 {
		out = append(out, shortcut{"[", m("tui_key_previous_chat"), a.press("chat/previous"), ""}, shortcut{"]", m("tui_key_next_chat"), a.press("chat/next"), ""})
	}
	return out
}

func orYou(name string) string {
	if name == "" {
		return m("chat_bubble_default_user_name")
	}
	return name
}
