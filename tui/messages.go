package tui

import (
	"slices"
	"strings"
	"time"

	"charshare/core/data"
)

// These change a chat like core/data does, to show it until it's saved.

// unsavedPrefix is for IDs of messages that have none yet.
const unsavedPrefix = "unsaved/"

func isUnsaved(messageID string) bool { return strings.HasPrefix(messageID, unsavedPrefix) }

func now() data.Time { return data.Time(time.Now().UnixMilli()) }

func findMessage(chat *data.Chat, id string) *data.Message {
	for i := range slices.Backward(chat.Messages) {
		if chat.Messages[i].ID == id {
			return &chat.Messages[i]
		}
	}
	return nil
}

// lastMessage returns the ID of the last one that is shown, or "".
func (a *App) lastMessage(chat *data.Chat) string {
	if path := a.conversation(chat).path; len(path) > 0 {
		return path[len(path)-1].ID
	}
	return ""
}

func activate(chat *data.Chat, parent, id string) {
	switch {
	case parent == "":
		chat.RootID = data.Ref(id)
	case id == "":
		delete(chat.ActiveChild, parent)
	default:
		if chat.ActiveChild == nil {
			chat.ActiveChild = map[string]string{}
		}
		chat.ActiveChild[parent] = id
	}
}

func addMessage(chat *data.Chat, parent, id string, role data.Role, content string) {
	at := now()
	chat.Messages = append(chat.Messages, data.Message{ID: id, ParentID: data.Ref(parent), Role: role, Content: content, CreatedAt: at, UpdatedAt: at})
	activate(chat, parent, id)
}

// renameMessage is for one without replies.
func renameMessage(chat *data.Chat, from, to string) {
	message := findMessage(chat, from)
	if message == nil || from == to {
		return
	}
	message.ID = to
	if parent := string(message.ParentID); parent == "" && string(chat.RootID) == from || chat.ActiveChild[parent] == from {
		activate(chat, parent, to)
	}
}

func switchBranch(chat *data.Chat, id string) {
	if message := findMessage(chat, id); message != nil {
		activate(chat, string(message.ParentID), id)
	}
}

func setMessage(chat *data.Chat, id, content string) {
	if message := findMessage(chat, id); message != nil {
		message.Content, message.UpdatedAt = content, now()
	}
}

func deleteMessage(chat *data.Chat, id string) {
	message := findMessage(chat, id)
	if message == nil {
		return
	}
	parent, next := string(message.ParentID), chat.ActiveChild[id]
	shown := string(chat.RootID) == id || parent != "" && chat.ActiveChild[parent] == id
	delete(chat.ActiveChild, id)
	chat.Messages = slices.DeleteFunc(chat.Messages, func(m data.Message) bool { return m.ID == id })
	other := ""
	for i := range chat.Messages {
		m := &chat.Messages[i]
		if string(m.ParentID) == id {
			m.ParentID = data.Ref(parent)
		}
		if string(m.ParentID) == parent && (parent != "" || other == "") {
			other = m.ID
		}
	}
	if next == "" {
		next = other
	}
	if shown {
		activate(chat, parent, next)
	}
}
