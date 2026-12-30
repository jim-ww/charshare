package tui

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/tui/ui"
)

// bubbleContext is what a message is shown as a part of.
type bubbleContext struct {
	chat      *data.Chat
	character *data.Character
	userName  string // may be empty
	readonly  bool   // a shared chat
	selected  bool   // what keys are about
}

type bubbleKey struct {
	content string
	user    bool
	width   int
	theme   *ui.Theme
}

// bubble is the content of a message, ready to be drawn.
type bubble struct {
	parts []bubblePart
	width int // of the longest line
}

type bubblePart struct {
	lines []ui.Line
	image string
	alt   string
}

const messageImageHeight = 12

var (
	markdownImage = regexp.MustCompile(`\[([^\]]*)\]\((https?://[^\s)]+)\)`)
	parentheses   = regexp.MustCompile(`\([^)]+\)`)
	userMacro     = regexp.MustCompile(`(?i)\{\{user\}\}`)
)

// withoutStars also returns where the texts are that were between them.
func withoutStars(text string) (plain string, actions [][]int) {
	var out strings.Builder
	for {
		start := strings.IndexByte(text, '*')
		if start < 0 {
			break
		}
		length := strings.IndexByte(text[start+1:], '*')
		if length < 0 {
			break
		}
		if length == 0 { // the second one may start an action
			out.WriteString(text[:start+1])
			text = text[start+1:]
			continue
		}
		out.WriteString(text[:start])
		actions = append(actions, []int{out.Len(), out.Len() + length})
		out.WriteString(text[start+1 : start+1+length])
		text = text[start+length+2:]
	}
	if out.Len() == 0 {
		return text, actions
	}
	out.WriteString(text)
	return out.String(), actions
}

// format dims *actions*, and marks instructions of the user in parentheses.
func format(text string, user bool, t *ui.Theme) []ui.Span {
	out, actions := withoutStars(text)
	var asides [][]int
	if user {
		asides = parentheses.FindAllStringIndex(out, -1)
	}
	edges := []int{0, len(out)}
	for _, part := range slices.Concat(actions, asides) {
		edges = append(edges, part...)
	}
	slices.Sort(edges)
	edges = slices.Compact(edges)
	within := func(parts [][]int, at int) bool {
		return slices.ContainsFunc(parts, func(part []int) bool { return at >= part[0] && at < part[1] })
	}
	var spans []ui.Span
	for i := range len(edges) - 1 {
		style := ui.Style{Color: t.BaseContent}
		if within(asides, edges[i]) {
			style.Color = t.Secondary
		}
		if within(actions, edges[i]) {
			style.Italic, style.Color = true, style.Color.Mix(t.Base300, 0.35)
		}
		spans = append(spans, ui.Span{Text: out[edges[i]:edges[i+1]], Style: style})
	}
	return spans
}

func (a *App) bubble(key bubbleKey) *bubble {
	if known := a.bubbles[key]; known != nil {
		return known
	}
	if len(a.bubbles) > 3000 {
		clear(a.bubbles)
	}
	b := &bubble{}
	add := func(text string) {
		if text = strings.Trim(text, "\n"); text == "" {
			return
		}
		part := bubblePart{lines: ui.Wrap(format(text, key.user, key.theme), key.width)}
		for _, line := range part.lines {
			b.width = max(b.width, lineWidth(line))
		}
		b.parts = append(b.parts, part)
	}
	last := 0
	for _, at := range images(key.content) {
		add(key.content[last:at[0]])
		b.parts = append(b.parts, bubblePart{alt: key.content[at[2]:at[3]], image: key.content[at[4]:at[5]]})
		b.width = min(40, key.width)
		last = at[1]
	}
	add(key.content[last:])
	a.bubbles[key] = b
	return b
}

// images returns where images are in a text. Most have none, which is quicker
// to find out.
func images(text string) [][]int {
	if !strings.Contains(text, "](http") {
		return nil
	}
	return markdownImage.FindAllStringSubmatchIndex(text, -1)
}

// bubbleHeight is how high the bubble for a text would be.
func bubbleHeight(content string, width int) (height int) {
	add := func(text string) {
		if text = strings.Trim(text, "\n"); text != "" {
			plain, _ := withoutStars(text)
			height += ui.Rows(plain, width)
		}
	}
	last := 0
	for _, at := range images(content) {
		add(content[last:at[0]])
		height += messageImageHeight
		last = at[1]
	}
	add(content[last:])
	return max(height, 1)
}

func (b *bubble) height() (height int) {
	for _, part := range b.parts {
		height += len(part.lines)
		if part.image != "" {
			height += messageImageHeight
		}
	}
	return max(height, 1)
}

func (a *App) drawBubble(r ui.Rect, b *bubble) {
	y := r.Y
	for _, part := range b.parts {
		for _, line := range part.lines {
			a.PrintLine(r.X, y, line)
			y++
		}
		if part.image == "" {
			continue
		}
		view := ui.Rect{X: r.X, Y: y, W: r.W, H: messageImageHeight}
		y += messageImageHeight
		if !a.Visible(view, 5) {
			continue
		}
		switch p := a.pictures.get(part.image); {
		case p.err != nil:
			a.Print(view.X, view.Y, ui.Truncate("⚠ "+ui.OneLine(part.alt)+" "+part.image, view.W), ui.Style{Color: a.Theme.Faint()})
		case p.Picture == nil:
			a.Spinner(view.X, view.Y)
		default:
			size := p.Size()
			view.W = min(view.W, max(int(float64(messageImageHeight)*a.CellRatio()*float64(size.X)/float64(size.Y)), 1))
			a.Image(view, p.Picture, false, a.Theme.Base300)
		}
	}
}

const longestTime = "Jan 22, 15:04"

// messageTime leaves out the date if it's today.
func messageTime(at data.Time) string {
	t := time.UnixMilli(int64(at))
	if t.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
		return t.Format("15:04")
	}
	return t.Format("Jan 2, 15:04")
}

// avatarSpace is what the avatar takes next to a message.
const avatarSpace = avatarWidth + 2

func bubbleWidth(messageWidth int) int { return max((messageWidth-avatarSpace)*9/10-4, 8) }

// messageText is what a message shows.
func messageText(message *data.Message, userName string, streaming bool) string {
	content := message.Content
	if strings.Contains(content, "{{") {
		content = userMacro.ReplaceAllLiteralString(content, userName)
	}
	if content == "" && message.Role != data.RoleUser {
		if streaming {
			return "*" + m("chat_bubble_replying") + "…*"
		}
		return "*" + m("chat_bubble_generation_interrupted") + "*"
	}
	return content
}

// headerKey is what the width of the line above a message depends on.
type headerKey struct {
	user, streaming bool
	version, others int
	time            int // its length
}

// messageHeight is how high drawMessage makes a message that is neither
// selected nor edited, with a bubble of that height. The widths of headers are kept in known.
func (a *App) messageHeight(message *data.Message, in bubbleContext, width, bubble int, key headerKey, known map[headerKey]int) int {
	space := width - avatarSpace
	header := func(at string) int {
		key.time = len(at)
		header, ok := known[key]
		if !ok {
			name := in.character.Name
			if key.user {
				name = in.userName
			}
			header = headerWidth(name, at, space, a.messageButtons(message, in, key.user, key.streaming))
			known[key] = header
		}
		return header
	}
	height := 1
	if header(longestTime) > space && header(messageTime(message.CreatedAt)) > space {
		height = 2
	}
	return max(height+bubble, avatarHeight) + 1
}

func (a *App) drawMessage(c *ui.Column, message *data.Message, in bubbleContext) {
	t, chat, top := a.Theme, in.chat, c.Y
	user := message.Role == data.RoleUser
	name, image := in.character.Name, firstImage(in.character.Media)
	if in.userName == "" {
		in.userName = m("chat_bubble_default_user_name")
	}
	if user {
		name, image = in.userName, ""
		if !in.readonly && a.account != nil && a.account.Profile != nil {
			image = a.account.Profile.ImageURL
		}
	}
	open := func() {
		switch {
		case !user:
			a.visit(route{page: "character", id: in.character.ID})
		case !in.readonly:
			a.chooseChatPersona(chat.ID)
		}
	}

	area := ui.Rect{X: c.X + avatarSpace, Y: c.Y, W: c.W - avatarSpace}
	avatarX := c.X
	if user {
		area.X, avatarX = c.X, c.X+c.W-avatarWidth
	}
	if a.Visible(ui.Rect{Y: c.Y, H: avatarHeight}, 5) {
		a.avatar(avatarX, c.Y, name, image)
	}
	if a.Clicked(ui.Rect{X: avatarX, Y: c.Y, W: avatarWidth, H: avatarHeight}) {
		open()
	}

	editing := !in.readonly && string(chat.EditingMessageID) == message.ID
	streaming := a.isStreaming(chat.ID, message.ID)
	var buttons []messageButton
	if !in.readonly && !editing {
		buttons = a.messageButtons(message, in, user, streaming)
		if in.selected {
			buttons = withWords(buttons, area.W)
		}
	}
	end := func() {}
	if !in.readonly {
		end = a.MouseOnly()
	}
	c.Y += a.drawMessageHeader(area, message, name, user, open, buttons)
	end()
	maxWidth := bubbleWidth(c.W)
	switch {
	case editing:
		a.drawMessageEditor(c, area, message, in, user, maxWidth)
	default:
		b := a.bubble(bubbleKey{messageText(message, in.userName, streaming), user, maxWidth, t})
		box := ui.Rect{X: area.X, Y: c.Y, W: b.width + 4, H: b.height()}
		if user {
			box.X = area.X + area.W - box.W
		}
		if a.Visible(box, 0) {
			a.Tint(box, t.Base300, a.preferences.ChatOpacity/100)
			a.drawBubble(ui.Rect{X: box.X + 2, Y: box.Y, W: b.width, H: box.H}, b)
			if streaming {
				a.Spinner(box.X+box.W-1, box.Y+box.H-1)
			}
		}
		c.Y += box.H
	}
	c.Y++
	if c.Y < area.Y+avatarHeight+1 {
		c.Y = area.Y + avatarHeight + 1
	}
	if in.selected {
		color := t.Primary
		if !a.Idle() { // so that letters aren't about it
			color = t.Border()
		}
		for y := top; y < c.Y-1; y++ {
			a.Print(c.X-1, y, "▎", ui.Style{Color: color})
		}
	}
}

func (a *App) isStreaming(chatID, messageID string) bool {
	if g := a.generating[chatID]; g == nil || g.draft {
		return false
	}
	_, streaming := a.streaming[messageID]
	return streaming
}

// messageButton is one of the small buttons next to the name.
type messageButton struct {
	id, label, tip string // without an ID it's only text
	word           string // next to the label of the selected message
	disabled       bool
	do             func()
}

// withWords adds them if that fits into a line.
func withWords(buttons []messageButton, space int) []messageButton {
	out := slices.Clone(buttons)
	for i := range out {
		if out[i].word != "" {
			out[i].label += " " + out[i].word
		}
		space -= out[i].width()
	}
	if space < 0 {
		return buttons
	}
	return out
}

func (b messageButton) width() int {
	if b.id == "" {
		return ui.Width(b.label)
	}
	return ui.ButtonWidth(b.label)
}

func (a *App) messageButtons(message *data.Message, in bubbleContext, user, streaming bool) (out []messageButton) {
	chat, chatID, messageID := in.chat, in.chat.ID, message.ID
	if branches := a.conversation(chat).versions[message.ParentID]; len(branches) > 1 {
		at := slices.Index(branches, messageID)
		show := func(by int) func() {
			return func() {
				target := branches[at+by]
				a.changeChat(chatID, func(chat *data.Chat) { switchBranch(chat, target) }, func() (*data.Chat, error) { return a.Data.SwitchBranch(chatID, target) })
			}
		}
		out = append(out,
			messageButton{id: "previous", label: "‹", disabled: at == 0, do: show(-1)},
			messageButton{label: fmt.Sprintf("%d/%d", at+1, len(branches))},
			messageButton{id: "next", label: "›", disabled: at == len(branches)-1, do: show(1)})
	}
	if streaming {
		return append(out, messageButton{id: "stop", label: "■ " + m("chat_composer_stop"), tip: m("chat_bubble_stop_generating"), do: func() { a.stopGenerating(chatID) }})
	}
	if isUnsaved(messageID) {
		return out
	}
	if !user {
		free, character := a.generating[chatID] == nil, prompt(in.character)
		out = append(out,
			messageButton{id: "again", label: "↻", word: m("tui_key_regenerate"), tip: m("chat_bubble_regenerate_response"), disabled: !free, do: func() {
				a.generate(chatID, aiReply{begin: func(chat *data.Chat) string { return string(message.ParentID) },
					run: func(ctx context.Context, emit func(ai.Event)) error {
						return a.AI.Regenerate(ctx, chatID, messageID, character, emit)
					}})
			}},
			messageButton{id: "continue", label: "»", word: m("tui_key_continue"), tip: m("chat_bubble_continue_message"), disabled: !free || message.Content == "", do: func() {
				a.generate(chatID, aiReply{id: messageID, run: func(ctx context.Context, emit func(ai.Event)) error {
					return a.AI.Extend(ctx, chatID, messageID, character, emit)
				}})
			}})
	}
	return append(out,
		messageButton{id: "edit", label: "✎", word: m("tui_key_edit"), tip: m("chat_bubble_edit_message"), do: func() { a.startEditing(chat, message) }},
		messageButton{id: "delete", label: "✕", word: m("tui_key_delete"), tip: m("chat_bubble_delete_message"), do: func() {
			a.ask(m("chat_bubble_delete_message"), ui.Truncate(ui.OneLine(message.Content), 200), m("chat_sidebar_delete"), true, func() {
				a.changeChat(chatID, func(chat *data.Chat) { deleteMessage(chat, messageID) }, func() (*data.Chat, error) { return a.Data.DeleteMessage(chatID, messageID) })
			})
		}})
}

func headerName(name, at string, space int) string {
	return ui.Truncate(ui.OneLine(name), max(space-ui.Width(at)-12, 4))
}

func headerWidth(name, at string, space int, buttons []messageButton) int {
	width := ui.ButtonWidth(headerName(name, at, space)) + ui.Width(at) + 1
	for _, b := range buttons {
		width += b.width()
	}
	return width
}

// drawMessageHeader has the name, time and buttons on one line, or on two if
// they don't fit. It returns its height.
func (a *App) drawMessageHeader(area ui.Rect, message *data.Message, name string, user bool, open func(), buttons []messageButton) int {
	t, at, id := a.Theme, messageTime(message.CreatedAt), "chat/message/"+message.ID
	total := headerWidth(name, at, area.W, buttons)
	name = headerName(name, at, area.W)
	width := ui.ButtonWidth(name) + ui.Width(at) + 1
	tools := total - width
	x, y, height := area.X, area.Y, 1
	if user {
		x = area.X + area.W - width
	}
	if a.Button(id+"/name", ui.Rect{X: x, Y: y, W: ui.ButtonWidth(name), H: 1}, name, ui.Ghost) {
		open()
	}
	a.Print(x+ui.ButtonWidth(name), y, at, ui.Style{Color: t.Faint(), Italic: true})
	switch fits := width+tools <= area.W; {
	case fits && user:
		x -= tools
	case fits:
		x += width
	default:
		y, height = y+1, 2
		if user {
			x = area.X + max(area.W-tools, 0)
		}
	}
	for _, b := range buttons {
		if b.id == "" {
			x += a.Print(x, y, b.label, ui.Style{Color: t.Faint()})
			continue
		}
		look := ui.Ghost
		if b.disabled {
			look = ui.Disabled
		}
		if a.Button(id+"/"+b.id, ui.Rect{X: x, Y: y, W: b.width(), H: 1}, b.label, look) {
			b.do()
		}
		if b.tip != "" {
			a.Explain(id+"/"+b.id, b.tip)
		}
		x += b.width()
	}
	return height
}

// Editing. Which message it is and its new text are saved with the chat, so
// that the user can go on later.

func (a *App) startEditing(chat *data.Chat, message *data.Message) {
	id, content := message.ID, message.Content
	start := func() {
		a.updateChat(chat.ID, map[string]any{"editing_message_id": id, "editing_draft": content})
		a.Forget(editID)
		a.Focus(editID)
	}
	for _, other := range a.conversation(chat).path {
		if other.ID != string(chat.EditingMessageID) || other.Content == chat.EditingDraft {
			continue
		}
		a.confirm(confirmation{
			title: m("chat_edit_switch_title"), message: m("chat_edit_switch_message"),
			confirm: m("chat_edit_switch_save"), extra: m("chat_edit_switch_discard"),
			then: func(answer answer) {
				if answer == canceled {
					return
				}
				if draft := chat.EditingDraft; answer == confirmed {
					a.rewrite(chat.ID, other.ID, draft)
				}
				start()
			},
		})
		return
	}
	start()
}

func (a *App) rewrite(chatID, messageID, text string) {
	a.changeChat(chatID, func(chat *data.Chat) { setMessage(chat, messageID, text) }, func() (*data.Chat, error) { return a.Data.SetMessage(chatID, messageID, text) })
}

func (a *App) stopEditing(chatID string) {
	a.updateChat(chatID, map[string]any{"editing_message_id": data.Ref(""), "editing_draft": ""})
	a.Focus(composerID)
}

func (a *App) drawMessageEditor(c *ui.Column, area ui.Rect, message *data.Message, in bubbleContext, user bool, maxWidth int) {
	chatID, messageID := in.chat.ID, message.ID
	longest := 0
	for line := range strings.SplitSeq(in.chat.EditingDraft, "\n") {
		longest = max(longest, ui.Width(line))
	}
	width := min(max(longest+5, 40), maxWidth+4)
	height := min(a.FieldHeight(in.chat.EditingDraft, width), max(a.Screen().H*6/10, 3))
	r := ui.Rect{X: area.X, Y: c.Y, W: width, H: height}
	if user {
		r.X = area.X + area.W - width
	}
	if changed, _ := a.Edit(editID, r, &in.chat.EditingDraft, ui.Field{Multiline: true}); changed {
		a.updateChatSoon(chatID, "editing_draft", in.chat.EditingDraft)
	}
	c.Y += height
	draft := in.chat.EditingDraft
	save := func() {
		a.rewrite(chatID, messageID, draft)
		a.stopEditing(chatID)
	}
	buttons := &ui.Column{UI: a.UI, X: r.X, Y: c.Y, W: r.W}
	flow := buttons.Flow()
	if user {
		if flow.Button("chat/edit/send", m("char_detail_send_again"), ui.Primary) && a.generating[chatID] == nil {
			character := prompt(in.character)
			a.stopEditing(chatID)
			a.generate(chatID, aiReply{begin: func(chat *data.Chat) string {
				if message.Content == draft {
					return messageID
				}
				id := unsavedPrefix + "message/" + chatID
				addMessage(chat, string(message.ParentID), id, data.RoleUser, draft)
				return id
			}, run: func(ctx context.Context, emit func(ai.Event)) error {
				return a.AI.Resend(ctx, chatID, messageID, draft, character, emit)
			}})
		}
		if flow.Button("chat/edit/save", m("chat_bubble_save_only"), ui.Plain) {
			save()
		}
	} else if flow.Button("chat/edit/save", m("chat_bubble_save"), ui.Primary) {
		save()
	}
	if flow.Button("chat/edit/cancel", m("chat_bubble_cancel"), ui.Plain) {
		a.stopEditing(chatID)
	}
	flow.End()
	if user {
		buttons.Faint(m("tui_chat_edit_hint"))
	}
	c.Y = buttons.Y
}
