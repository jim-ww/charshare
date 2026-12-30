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
	places   []versionPlace        // of path, if there are any versions
	latest   data.Time             // activity
	layouts  []messageLayout       // of path
}

// versionPlace is the place of a message among its versions, and how many there
// are. Both are 0 if it's the only one.
type versionPlace struct{ version, others int }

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
	c := &conversation{chat: chat, versions: map[data.Ref][]string{}, latest: chat.LastActivity()}
	at := make(map[string]int, len(chat.Messages))
	for i := range chat.Messages {
		at[chat.Messages[i].ID] = i
	}
	// Like Chat.ActivePath, without copying all messages first.
	c.path = make([]data.Message, 0, len(at))
	shown := make([]bool, len(chat.Messages))
	for id := string(chat.RootID); ; id = chat.ActiveChild[id] {
		i, ok := at[id]
		if !ok || shown[i] { // damaged data could loop
			break
		}
		c.path, shown[i] = append(c.path, chat.Messages[i]), true
	}
	if len(c.path) < len(chat.Messages) {
		counts := make(map[data.Ref]int, len(chat.Messages))
		for i := range chat.Messages {
			counts[chat.Messages[i].ParentID]++
		}
		var others []*data.Message
		for i := range chat.Messages {
			if message := &chat.Messages[i]; counts[message.ParentID] > 1 {
				others = append(others, message)
			}
		}
		slices.SortStableFunc(others, func(x, y *data.Message) int { return cmp.Compare(x.CreatedAt, y.CreatedAt) })
		for _, message := range others {
			c.versions[message.ParentID] = append(c.versions[message.ParentID], message.ID)
		}
		c.places = make([]versionPlace, len(c.path))
		for i, message := range c.path {
			if versions := c.versions[message.ParentID]; len(versions) > 1 {
				c.places[i] = versionPlace{slices.Index(versions, message.ID), len(versions)}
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
	c := a.conversation(chat)
	a.groups = nil
	a.list[chat.ID] = &data.ChatSummary{
		ID: chat.ID, CreatedAt: chat.CreatedAt, Backgrounds: chat.Backgrounds, ChatFields: chat.ChatFields,
		Messages: len(chat.Messages), Shown: len(c.path), LastActivity: c.latest,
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
