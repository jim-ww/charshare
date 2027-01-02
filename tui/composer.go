package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/tokens"
	"charshare/tui/ui"
)

// composer is where the user writes messages. The text itself is the draft of
// the chat.
type composer struct {
	history int    // how many messages of the user back is shown, or 0 for the draft
	draft   string // while history is shown
	tall    bool

	counted    promptKey // what historyTokens is about
	promptSize int
	draftText  string // what draftSize is about
	draftSize  int
}

// promptKey changes with what the AI would get.
type promptKey struct {
	chatID    string
	character *data.Character
	persona   string
	messages  int
	last      string
	updated   float64
}

func (c *composer) set(a *App, chat *data.Chat, text string) {
	chat.Draft = text
	a.updateChatSoon(chat.ID, "draft", text)
	a.CursorToEnd(composerID)
}

// draw returns how many rows it takes at the end of the area.
func (c *composer) draw(a *App, r ui.Rect, chat *data.Chat, character *data.Character) int {
	t := a.Theme
	width := min(r.W-2, 110)
	x := r.X + (r.W-width)/2
	field := min(max(a.FieldHeight(chat.Draft, width), 3), max(min(r.H/3, 12), 3))
	if c.tall {
		field = max(r.H/2, 3)
	}
	a.checkAI()
	var notice interface {
		height(t *ui.Theme, width int) int
		draw(a *App, c *ui.Column)
	}
	if failure := a.problemIn(chat.ID); a.setup.downloading() {
		notice = setupNotice{a.setup}
	} else if failure != nil {
		notice = failure
	} else if a.aiNeeded {
		notice = setupNotice{a.setup}
	}
	height := field + 1
	if notice != nil {
		height += notice.height(t, width)
	}
	top := r.Y + r.H - height

	g := a.generating[chat.ID]
	c.browseHistory(a, chat)
	changed, submitted := a.Edit(composerID, ui.Rect{X: x, Y: top, W: width, H: field}, &chat.Draft,
		ui.Field{Placeholder: m("tui_composer_placeholder"), Multiline: true, Submit: true})
	if changed {
		c.history = 0
		a.updateChatSoon(chat.ID, "draft", chat.Draft)
	}

	bar := top + field
	if notice != nil {
		notice.draw(a, a.Column(ui.Rect{X: x, Y: bar + 1, W: width}))
	}

	defer a.MouseOnly()()
	draft, look := "✳ "+m("chat_composer_generate_for_me"), ui.Plain
	if g != nil && g.draft {
		draft = "■ " + m("chat_composer_stop")
	} else if g != nil {
		look = ui.Disabled
	}
	if a.Button("chat/draft", ui.Rect{X: x, Y: bar, W: ui.ButtonWidth(draft), H: 1}, draft, look) {
		if g != nil {
			g.cancel()
		} else {
			c.generate(a, chat, character)
		}
	}
	send, sendLook := "↑ "+m("chat_composer_send"), ui.Primary
	if g != nil {
		send = "■ " + m("chat_composer_stop")
	} else if strings.TrimSpace(chat.Draft) == "" {
		sendLook = ui.Disabled
	}
	sendX := x + width - ui.ButtonWidth(send)
	icon, label, replyLook := "+", m("tui_key_another"), ui.Plain
	if a.unanswered(chat) {
		icon, label, replyLook = "↻", m("tui_key_reply"), ui.Primary
	}
	if g != nil {
		replyLook = ui.Disabled
	}
	left, reply := x+ui.ButtonWidth(draft)+1, icon+" "+label
	if left+ui.ButtonWidth(reply) >= sendX {
		reply = icon
	}
	if a.Button("chat/reply", ui.Rect{X: left, Y: bar, W: ui.ButtonWidth(reply), H: 1}, reply, replyLook) {
		c.next(a, chat, character)
	}
	left += ui.ButtonWidth(reply) + 1
	if a.Button("chat/send", ui.Rect{X: sendX, Y: bar, W: ui.ButtonWidth(send), H: 1}, send, sendLook) || submitted {
		if g != nil {
			g.cancel()
		} else {
			c.send(a, chat, character)
		}
	}
	c.count(a, chat, character)
	if size := int(a.preferences.Provider.ContextSize); size > 0 && c.promptSize > 0 {
		used := c.promptSize + c.draftSize
		text, color := m("chat_composer_token_usage", "used", formatTokens(used), "total", formatTokens(size)), t.Faint()
		if used > size {
			color = t.Warning
		}
		if at := sendX - ui.Width(text) - 2; at > left {
			a.Print(at, bar, text, ui.Style{Color: color})
		}
	}
	return height
}

// browseHistory goes through the user's own messages, as shells do.
func (c *composer) browseHistory(a *App, chat *data.Chat) {
	if !a.Focused(composerID) {
		return
	}
	back := c.history
	switch {
	case a.Hit("ctrl+p"):
		back++
	case a.Hit("ctrl+n"):
		back--
	default:
		return
	}
	var sent []string // latest first
	for _, message := range slices.Backward(a.conversation(chat).path) {
		if message.Role == data.RoleUser {
			sent = append(sent, message.Content)
		}
	}
	if back < 0 || back > len(sent) {
		return
	}
	if c.history == 0 {
		c.draft = chat.Draft
	}
	text := c.draft
	if back > 0 {
		text = sent[back-1]
	}
	c.history = back
	c.set(a, chat, text)
}

func (c *composer) send(a *App, chat *data.Chat, character *data.Character) {
	id, backup, text := chat.ID, chat.Draft, strings.TrimSpace(chat.Draft)
	if text == "" {
		return // Enter may have been meant for a reply that just ended
	}
	c.set(a, chat, "")
	c.history = 0
	a.ScrollToEnd("chat/messages/" + id)
	added := false
	a.generate(id, aiReply{begin: func(chat *data.Chat) string {
		message := unsavedPrefix + "message/" + id
		addMessage(chat, a.lastMessage(chat), message, data.RoleUser, text)
		return message
	}, run: func(ctx context.Context, emit func(ai.Event)) error {
		return a.AI.Send(ctx, id, prompt(character), text, func(e ai.Event) {
			added = true
			emit(e)
		})
	}, done: func(err error) {
		// It comes back if it isn't in the chat, unless the user has started
		// another message.
		if chat := a.chats[id]; err != nil && !added && chat != nil && chat.Draft == "" {
			c.set(a, chat, backup)
		}
	}})
}

// unanswered reports whether the last message is the user's.
func (a *App) unanswered(chat *data.Chat) bool {
	path := a.conversation(chat).path
	return len(path) > 0 && path[len(path)-1].Role == data.RoleUser
}

// next has the character write, after the user's message or another one of
// their own.
func (c *composer) next(a *App, chat *data.Chat, character *data.Character) {
	id := chat.ID
	a.ScrollToEnd("chat/messages/" + id)
	a.generate(id, aiReply{begin: a.lastMessage, run: func(ctx context.Context, emit func(ai.Event)) error {
		return a.AI.Continue(ctx, id, prompt(character), emit)
	}})
}

// generate writes the user's next message for them.
func (c *composer) generate(a *App, chat *data.Chat, character *data.Character) {
	if err := a.policy.Allow(network.AI); err != nil {
		a.chatErrors[chat.ID] = a.aiProblem(err)
		return
	}
	id := chat.ID
	ctx, cancel := context.WithCancel(a.ctx)
	a.generating[id] = &generation{cancel: cancel, draft: true}
	delete(a.chatErrors, id)
	settled := a.settled()
	fetched(a, func(context.Context) (string, error) {
		settled()
		return a.AI.Draft(ctx, id, prompt(character))
	}, func(text string, err error) {
		stopped := ctx.Err() != nil
		cancel()
		delete(a.generating, id)
		switch chat := a.chats[id]; {
		case err != nil && !stopped:
			a.chatErrors[id] = a.aiProblem(err)
		case err == nil && chat != nil:
			c.history = 0
			c.set(a, chat, text)
		}
	})
}

// count estimates the size of the next request.
func (c *composer) count(a *App, chat *data.Chat, character *data.Character) {
	if chat.Draft != c.draftText {
		c.draftText = chat.Draft
		text := chat.Draft
		fetched(a, func(context.Context) (int, error) { return tokens.Count(text), nil }, func(n int, _ error) {
			if text == c.draftText {
				c.draftSize = n
			}
		})
	}
	if a.generating[chat.ID] != nil {
		return
	}
	path := a.conversation(chat).path
	key := promptKey{chatID: chat.ID, character: character, messages: len(path)}
	if p := a.persona(string(chat.PersonaID)); p != nil {
		key.persona = p.Description
	}
	for _, message := range path {
		key.last, key.updated = message.ID, key.updated+float64(message.UpdatedAt)
	}
	if key == c.counted {
		return
	}
	c.counted = key
	// After changes that are still being saved.
	stored(a, func() (*data.Chat, error) { return a.Data.Chat(chat.ID) }, func(chat *data.Chat, err error) {
		if err != nil {
			return
		}
		fetched(a, func(context.Context) (int, error) { return a.AI.ChatTokens(chat, prompt(character)), nil }, func(n int, _ error) {
			if key == c.counted {
				c.promptSize = n
			}
		})
	})
}

// formatTokens shortens numbers above a thousand, as in 1.2k.
func formatTokens(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return strings.Replace(fmt.Sprintf("%.1fk", float64(n)/1000), ".0k", "k", 1)
}
