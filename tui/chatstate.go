package tui

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"errors"
	"maps"
	"slices"
	"time"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/jsonx"
)

func (a *App) showChats(chats []*data.Chat) {
	a.chats, a.chatOrder = map[string]*data.Chat{}, nil
	clear(a.conversations)
	for _, chat := range chats {
		a.showChat(chat)
	}
}

// showChat keeps what is newer here than in the data.
func (a *App) showChat(chat *data.Chat) {
	if _, known := a.chats[chat.ID]; !known {
		a.chatOrder = append(a.chatOrder, chat.ID)
	}
	if fields := a.unsaved[chat.ID]; fields != nil {
		apply(&chat.ChatFields, fields)
	}
	for i := range chat.Messages {
		if text, ok := a.streaming[chat.Messages[i].ID]; ok {
			chat.Messages[i].Content = text
		}
	}
	a.chats[chat.ID] = chat
	a.changed(chat)
}

func (a *App) unshowChat(id string) {
	delete(a.chats, id)
	delete(a.conversations, id)
	a.chatOrder = slices.DeleteFunc(a.chatOrder, func(other string) bool { return other == id })
}

// changeChat shows the result of a change.
func (a *App) changeChat(change func() (*data.Chat, error)) {
	stored(a, change, func(chat *data.Chat, err error) {
		if err != nil {
			a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
		} else if chat != nil && a.chats[chat.ID] != nil {
			a.showChat(chat)
		}
	})
}

// updateChat changes fields right away.
func (a *App) updateChat(id string, fields map[string]any) {
	chat := a.chats[id]
	if chat == nil {
		return
	}
	apply(&chat.ChatFields, fields)
	for name := range fields {
		delete(a.unsaved[id], name)
	}
	a.changeChat(func() (*data.Chat, error) { return a.Data.UpdateChat(id, encodeFields(fields)) })
}

func encodeFields(fields map[string]any) jsontext.Value {
	raw, err := jsonx.Marshal(patch(fields))
	if err != nil {
		panic(err)
	}
	return raw
}

// updateChatSoon is for fields that change with every keystroke. The chat
// already has the new value.
func (a *App) updateChatSoon(id, name string, value any) {
	if a.unsaved[id] == nil {
		a.unsaved[id] = map[string]any{}
	}
	a.unsaved[id][name] = value
	if a.unsavedTimer != nil {
		a.unsavedTimer.Stop()
	}
	a.unsavedTimer = time.AfterFunc(saveDelay, func() { a.Do(a.saveUnsaved) })
}

func (a *App) saveUnsaved() {
	for id, fields := range a.unsaved {
		sent := maps.Clone(fields)
		stored(a, func() (*data.Chat, error) { return a.Data.UpdateChat(id, encodeFields(sent)) }, func(chat *data.Chat, err error) {
			for name, value := range sent { // unless there is something newer
				if a.unsaved[id][name] == value {
					delete(a.unsaved[id], name)
				}
			}
			if len(a.unsaved[id]) == 0 {
				delete(a.unsaved, id)
			}
			if err != nil && !errors.Is(err, data.ErrChatNotFound) {
				a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
			}
		})
	}
}

func (a *App) deleteChat(id string) {
	delete(a.unsaved, id)
	if g := a.generating[id]; g != nil {
		g.cancel()
	}
	a.save(func() error { return a.Data.DeleteChat(id) }, nil)
	a.unshowChat(id)
}

func (a *App) deleteAllChats() {
	clear(a.unsaved)
	for _, g := range a.generating {
		g.cancel()
	}
	a.save(a.Data.DeleteAllChats, func() {
		a.showChats(nil)
		if page := a.route().page; page == "chats" {
			a.replace(route{page: "chats"})
		}
		a.notify(m("data_tab_delete_all_chats_done"), noticeSuccess, noticeTime)
	})
}

// createChat starts a chat, with messages to put into it, and goes there.
func (a *App) createChat(c *data.Character, personaID string, history []data.Message) {
	stored(a, func() (*data.Chat, error) {
		chat, err := a.Data.CreateChat(c.ID, c.Name, personaID)
		for _, message := range history {
			if err != nil {
				break
			}
			chat, _, err = a.Data.AddMessage(chat.ID, message.Role, message.Content)
		}
		return chat, err
	}, a.visitChat)
}

func (a *App) visitChat(chat *data.Chat, err error) {
	if err != nil {
		a.notifyError(err)
		return
	}
	a.showChat(chat)
	a.visit(route{page: "chats", id: chat.ID})
}

// startChat makes a new chat with a character. Copies of others' characters
// are kept for it.
func (a *App) startChat(c *data.Character, history []data.Message) {
	a.keepForChat(c)
	a.createChat(c, a.personaFor(c.ID), history)
}

func (a *App) keepForChat(c *data.Character) {
	if c.Author != a.pubkey() && !a.isOwn(c.ID) {
		a.saveCharacter(c, true)
	}
}

func (a *App) personaFor(characterID string) string {
	if p := a.selectedPersona(characterID); p != nil {
		return p.ID
	}
	return ""
}

// importChat lets the user pick a file with a chat to add.
func (a *App) importChat(characterID string) {
	a.openFile(m("char_detail_import_chat"), "", []string{".json"}, func(_ string, content []byte) {
		if c := a.character(characterID); c != nil {
			a.keepForChat(c)
		}
		persona := a.personaFor(characterID)
		stored(a, func() (*data.Chat, error) { return a.Data.ImportChat(characterID, string(content), persona) }, a.visitChat)
	})
}

// reply runs something that adds a message of the AI, and shows the text as
// it arrives.
func (a *App) reply(chatID string, run func(ctx context.Context, emit func(ai.Event)) error, done func(error)) {
	if a.generating[chatID] != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &generation{cancel: cancel}
	a.generating[chatID] = g
	delete(a.chatErrors, chatID)
	refresh := func() {
		stored(a, func() (*data.Chat, error) { return a.Data.Chat(chatID) }, func(chat *data.Chat, err error) {
			if err == nil && a.chats[chatID] != nil {
				a.showChat(chat)
			}
		})
	}
	message, original := "", ""
	settled := a.settled() // the settings may have just changed
	a.replies.Add(1)
	go func() {
		defer a.replies.Done()
		settled()
		err := run(ctx, func(e ai.Event) {
			a.Do(func() {
				a.streaming[e.MessageID] = e.Content
				if message == "" {
					message, original = e.MessageID, e.Content
					refresh()
				} else if chat := a.chats[chatID]; chat != nil {
					a.showText(chat, e.MessageID, e.Content)
				}
			})
		})
		a.Do(func() {
			cancel()
			delete(a.generating, chatID)
			// Failing after text has arrived means that it couldn't be saved.
			// It stays visible, so that the user can copy it.
			if err == nil || message == "" || a.streaming[message] == original {
				delete(a.streaming, message)
				refresh()
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				a.chatErrors[chatID] = a.aiProblem(err)
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

// chatsWith returns the chats with a character, most recent first.
func (a *App) chatsWith(characterID string) (out []*data.Chat) {
	for _, id := range a.chatOrder {
		if chat := a.chats[id]; chat.CharacterID == characterID {
			out = append(out, chat)
		}
	}
	slices.SortStableFunc(out, func(x, y *data.Chat) int { return cmp.Compare(a.conversation(y).latest, a.conversation(x).latest) })
	return out
}
