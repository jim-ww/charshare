package tui

import (
	"cmp"
	"slices"

	"charshare/core/data"
)

// conversation is what is shown of a chat. It's worked out once for each
// version of the chat, as that takes a while for long ones.
type conversation struct {
	chat     *data.Chat
	path     []data.Message
	versions map[data.Ref][]string // IDs by parent, oldest first, where there is more than one
	latest   data.Time             // activity
	layouts  []messageLayout       // of path
}

// messageLayout is how high a message is, and all that this depends on.
type messageLayout struct {
	id, content     string
	name, userName  string
	day             string // today, as times have no date then
	width           int
	version, others int
	selected        bool
	streaming       bool
	height          int
}

func (a *App) conversation(chat *data.Chat) *conversation {
	known := a.conversations[chat.ID]
	if known != nil && known.chat == chat {
		return known
	}
	c := &conversation{chat: chat, path: chat.ActivePath(), versions: map[data.Ref][]string{}, latest: chat.LastActivity()}
	counts := make(map[data.Ref]int, len(chat.Messages))
	for i := range chat.Messages {
		counts[chat.Messages[i].ParentID]++
	}
	if len(counts) < len(chat.Messages) {
		messages := slices.Clone(chat.Messages)
		slices.SortStableFunc(messages, func(x, y data.Message) int { return cmp.Compare(x.CreatedAt, y.CreatedAt) })
		for _, message := range messages {
			if counts[message.ParentID] > 1 {
				c.versions[message.ParentID] = append(c.versions[message.ParentID], message.ID)
			}
		}
	}
	if known != nil {
		c.layouts = known.layouts
	}
	c.layouts = slices.Grow(c.layouts, max(len(c.path)-len(c.layouts), 0))[:len(c.path)]
	a.conversations[chat.ID] = c
	return c
}

// changed has to be called after changes to the messages of a chat.
func (a *App) changed(chat *data.Chat) {
	if known := a.conversations[chat.ID]; known != nil {
		known.chat = nil
	}
}

// showText changes only the text of a message, which is likely the last one.
func (a *App) showText(chat *data.Chat, messageID, text string) {
	change := func(messages []data.Message) {
		for i := range slices.Backward(messages) {
			if messages[i].ID == messageID {
				messages[i].Content = text
				return
			}
		}
	}
	change(chat.Messages)
	change(a.conversation(chat).path)
}
