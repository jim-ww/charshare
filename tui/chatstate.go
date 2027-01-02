package tui

import (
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

// showChats replaces the list. Chats that are kept are read again.
func (a *App) showChats(chats []*data.ChatSummary) {
	a.list, a.chatOrder, a.groups = map[string]*data.ChatSummary{}, nil, nil
	for _, chat := range chats {
		a.list[chat.ID], a.chatOrder = chat, append(a.chatOrder, chat.ID)
		apply(&chat.ChatFields, a.unsaved[chat.ID])
	}
	for id := range a.chats {
		if a.list[id] == nil {
			a.unshowChat(id)
		} else {
			a.refreshChat(id)
		}
	}
}

// showChat keeps what is newer here than in the data.
func (a *App) showChat(chat *data.Chat) {
	if a.list[chat.ID] == nil {
		a.chatOrder = append(a.chatOrder, chat.ID)
	}
	apply(&chat.ChatFields, a.unsaved[chat.ID])
	for i := range chat.Messages {
		if text, ok := a.streaming[chat.Messages[i].ID]; ok {
			chat.Messages[i].Content = text
		}
	}
	a.chats[chat.ID] = chat
	a.changed(chat)
}

func (a *App) unshowChat(id string) {
	a.groups = nil
	delete(a.list, id)
	a.forgetChat(id)
	a.chatOrder = slices.DeleteFunc(a.chatOrder, func(other string) bool { return other == id })
}

func (a *App) forgetChat(id string) {
	delete(a.chats, id)
	delete(a.conversations, id)
}

// openTime is how long the last frame stays while a chat is read, which is
// better than a short flash of nothing. Keys wait longer, as they are meant for
// the chat.
const openTime, openKeyTime = 100 * time.Millisecond, 3 * time.Second

// openChat reads the messages of the chat that is shown now, and forgets those
// of others.
func (a *App) openChat(id string) {
	for other := range a.chats {
		if other != id && a.generating[other] == nil && a.savingChats[other] == 0 {
			a.forgetChat(other)
		}
	}
	delete(a.chatFailures, id)
	if a.list[id] == nil || a.chats[id] != nil {
		return
	}
	release := a.Hold(openTime, openKeyTime)
	stored(a, func() (*data.Chat, error) { return a.Data.Chat(id) }, func(chat *data.Chat, err error) {
		defer release()
		switch r := a.route(); {
		case a.list[id] == nil || a.chats[id] != nil: // deleted, or read by a change
		case err != nil:
			a.chatFailures[id] = err
		case r.page == "chats" && r.id == id:
			a.showChat(chat)
			a.Focus(composerID) // which the page didn't have until now
			a.editGoesOn(chat)
		}
	})
}

// changeChat saves a change in the background. If it's shown right away, that
// doesn't have to wait for a slow disk.
func (a *App) changeChat(id string, show func(*data.Chat), save func() (*data.Chat, error)) {
	if chat := a.chats[id]; chat != nil && show != nil {
		show(chat)
		a.changed(chat)
	}
	a.readChat(id, save, func(err error) {
		if err != nil {
			a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
			a.refreshChat(id)
		}
	})
}

// readChat shows what a chat is like in the data, unless something newer is
// still being saved.
func (a *App) readChat(id string, read func() (*data.Chat, error), done func(error)) {
	type result struct {
		*data.Chat
		summary *data.ChatSummary
	}
	a.savingChats[id]++
	stored(a, func() (result, error) {
		chat, err := read()
		if err != nil || chat == nil {
			return result{}, err
		}
		return result{chat, chat.Summary()}, nil
	}, func(r result, err error) {
		a.chatSaved(id)
		switch {
		case err != nil || r.Chat == nil || a.list[id] == nil || a.savingChats[id] > 0:
		case a.chats[id] != nil:
			a.showChat(r.Chat)
		default:
			apply(&r.summary.ChatFields, a.unsaved[id])
			a.list[id], a.groups = r.summary, nil
		}
		done(err)
	})
}

func (a *App) chatSaved(id string) {
	if a.savingChats[id]--; a.savingChats[id] <= 0 {
		delete(a.savingChats, id)
	}
}

func (a *App) refreshChat(id string) {
	a.readChat(id, func() (*data.Chat, error) { return a.Data.Chat(id) }, func(error) {})
}

// updateChat changes fields right away.
func (a *App) updateChat(id string, fields map[string]any) {
	summary := a.list[id]
	if summary == nil {
		return
	}
	for name := range fields {
		delete(a.unsaved[id], name)
	}
	apply(&summary.ChatFields, fields)
	a.groups = nil
	a.changeChat(id, func(chat *data.Chat) { apply(&chat.ChatFields, fields) }, func() (*data.Chat, error) { return a.Data.UpdateChat(id, encodeFields(fields)) })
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
	if summary := a.list[id]; summary != nil {
		apply(&summary.ChatFields, map[string]any{name: value})
	}
	if a.unsavedTimer != nil {
		a.unsavedTimer.Stop()
	}
	a.unsavedTimer = time.AfterFunc(saveDelay, func() { a.Do(a.saveUnsaved) })
}

func (a *App) saveUnsaved() {
	for id, fields := range a.unsaved {
		sent := maps.Clone(fields)
		stored(a, func() (*data.Chat, error) { return a.Data.UpdateChat(id, encodeFields(sent)) }, func(_ *data.Chat, err error) {
			if err != nil && !errors.Is(err, data.ErrChatNotFound) {
				// It's tried again with the next change, or when quitting.
				a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
				return
			}
			for name, value := range sent { // unless there is something newer
				if a.unsaved[id][name] == value {
					delete(a.unsaved[id], name)
				}
			}
			if len(a.unsaved[id]) == 0 {
				delete(a.unsaved, id)
			}
		})
	}
}

func (a *App) deleteChat(id string) {
	delete(a.unsaved, id)
	if g := a.generating[id]; g != nil {
		g.cancel()
	}
	summary := a.list[id]
	a.unshowChat(id)
	stored(a, func() (struct{}, error) { return struct{}{}, a.Data.DeleteChat(id) }, func(_ struct{}, err error) {
		if err != nil {
			a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
			if summary != nil && a.list[id] == nil {
				a.list[id], a.groups = summary, nil
				a.chatOrder = append(a.chatOrder, id)
			}
		}
	})
}

func (a *App) deleteAllChats() {
	clear(a.unsaved)
	for _, g := range a.generating {
		g.cancel()
	}
	chats := make([]*data.ChatSummary, 0, len(a.chatOrder))
	for _, id := range a.chatOrder {
		chats = append(chats, a.list[id])
	}
	a.showChats(nil)
	if page := a.route().page; page == "chats" {
		a.replace(route{page: "chats"})
	}
	stored(a, func() (struct{}, error) { return struct{}{}, a.Data.DeleteAllChats() }, func(_ struct{}, err error) {
		if err != nil {
			a.notify(m("storage_save_failed", "message", err.Error()), noticeError, 0)
			a.showChats(chats)
			return
		}
		a.notify(m("data_tab_delete_all_chats_done"), noticeSuccess, noticeTime)
	})
}

// createChat starts a chat, with messages to put into it, and goes there.
func (a *App) createChat(c *data.Character, personaID string, history []data.Message) {
	if len(history) == 0 && c.FirstMessage != "" {
		history = []data.Message{{Role: data.RoleCharacter, Content: greeting(c)}}
	}
	stored(a, func() (chat *data.Chat, err error) {
		err = a.Data.Batch(func(d *data.Data) (err error) {
			chat, err = d.CreateChat(c.ID, c.Name, personaID)
			for _, message := range history {
				if err != nil {
					break
				}
				chat, _, err = d.AddMessage(chat.ID, message.Role, message.Content)
			}
			return err
		})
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

// aiReply is a message that the AI writes or goes on with.
type aiReply struct {
	id string // if it already exists
	// begin shows what comes before a new one, and returns its parent.
	begin func(*data.Chat) (parent string)
	run   func(ctx context.Context, emit func(ai.Event)) error
	done  func(error) // may be nil
}

// reply runs something that adds a message of the AI, and shows the text as
// it arrives.
func (a *App) reply(chatID string, r aiReply) {
	if a.generating[chatID] != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &generation{cancel: cancel}
	a.generating[chatID] = g
	delete(a.chatErrors, chatID)
	id, content := r.id, ""
	if chat := a.chats[chatID]; chat != nil {
		if id == "" {
			id = unsavedPrefix + "reply/" + chatID
			addMessage(chat, r.begin(chat), id, data.RoleCharacter, "")
			a.changed(chat)
		} else if known := findMessage(chat, id); known != nil {
			content = known.Content
		}
	}
	a.streaming[id] = content
	a.savingChats[chatID]++ // until the first event
	message, original := "", ""
	settled := a.settled() // the settings may have just changed
	a.unfinished.Add(1)
	go func() {
		defer a.unfinished.Done()
		settled()
		err := r.run(ctx, func(e ai.Event) {
			a.Do(func() {
				chat := a.chats[chatID]
				if message == "" {
					message, original = e.MessageID, e.Content
					if chat != nil {
						renameMessage(chat, id, message)
						a.changed(chat)
					}
					delete(a.streaming, id)
					a.chatSaved(chatID)
					a.refreshChat(chatID)
				}
				a.streaming[message] = e.Content
				if chat != nil {
					a.showText(chat, message, e.Content)
				}
			})
		})
		seen := a.unseen.add(err)
		a.Do(func() {
			seen()
			cancel()
			delete(a.generating, chatID)
			if message == "" {
				delete(a.streaming, id)
				a.chatSaved(chatID)
			}
			// Failing after text has arrived means that it couldn't be saved.
			// It stays visible, so that the user can copy it.
			if err == nil || message == "" || a.streaming[message] == original {
				delete(a.streaming, message)
				a.refreshChat(chatID)
			}
			if err == nil {
				a.aiWorked()
			} else if !errors.Is(err, context.Canceled) {
				a.chatErrors[chatID] = a.aiProblem(err)
			}
			if r.done != nil {
				r.done(err)
			}
		})
	}()
}

// chatsWith returns the chats with a character, most recent first. They must
// not be changed.
func (a *App) chatsWith(characterID string) []*data.ChatSummary {
	for _, group := range a.chatGroups() {
		if group.characterID == characterID {
			return group.chats
		}
	}
	return nil
}
