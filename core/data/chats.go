package data

import (
	"cmp"
	"encoding/json/jsontext"
	"errors"
	"maps"
	"slices"
	"uuid"

	"charshare/core/jsonx"
	"charshare/core/vault"
)

var (
	ErrChatNotFound    = errors.New("Chat not found.")
	ErrMessageNotFound = errors.New("Message not found.")
	errNotJSON         = errors.New("Not valid JSON.")
	errNotChat         = errors.New("Not a valid chat export.")
)

type Role string

const (
	RoleUser      Role = "user"
	RoleCharacter Role = "character"
)

type Message struct {
	ID string `json:"id"`
	// ParentID is the message this one replies to, empty for a first one.
	// Alternatives, from regenerating or editing, share a parent.
	ParentID  Ref            `json:"parent_id"`
	Role      Role           `json:"role"`
	Content   string         `json:"content"`
	CreatedAt Time           `json:"created_at"`
	UpdatedAt Time           `json:"updated_at"`
	Unknown   jsontext.Value `json:",embed"`
}

type TTSProvider struct {
	Provider string         `json:"provider"`
	Unknown  jsontext.Value `json:",embed"`
}

// Chat is a tree of messages, of which one path is shown.
type Chat struct {
	ID       string    `json:"id"`
	Messages []Message `json:"messages"`
	RootID   Ref       `json:"root_id"`
	// ActiveChild selects the shown reply of each message.
	ActiveChild map[string]string `json:"active_child"`
	CreatedAt   Time              `json:"created_at"`
	Backgrounds []string          `json:"backgrounds"`
	ChatFields
	Unknown jsontext.Value `json:",embed"`
}

// ChatFields can be changed freely with UpdateChat.
type ChatFields struct {
	CharacterID      string       `json:"character_id"`
	PersonaID        Ref          `json:"persona_id"`
	Name             string       `json:"name"`
	Draft            string       `json:"draft"` // unsent text
	ImageIndex       float64      `json:"image_index"`
	EditingMessageID Ref          `json:"editing_message_id"`
	EditingDraft     string       `json:"editing_draft"`
	ActiveBackground Ref          `json:"active_background"`
	TTSProvider      *TTSProvider `json:"tts_provider"` // nil turns read-aloud off
	TTSVoiceID       string       `json:"tts_voice_id"`
	TTSPitch         float64      `json:"tts_pitch"`
	TTSSpeed         float64      `json:"tts_speed"`
}

// defaultFields also fills in fields missing from older data.
func defaultFields() ChatFields {
	return ChatFields{TTSProvider: &TTSProvider{Provider: "local"}, TTSVoiceID: "f1", TTSPitch: 1, TTSSpeed: 1}
}

func decodeChat(raw jsontext.Value) (*Chat, error) {
	chat := &Chat{ChatFields: defaultFields()}
	if err := decode(raw, "chat", chat); err != nil {
		return nil, err
	}
	return chat, nil
}

// ChatList returns all chats without their messages, in the order they were
// added. Damaged ones stay saved, and are reported by ID. A chat with damaged
// messages is only noticed by Chat and Chats.
func (d *Data) ChatList() (chats []*ChatSummary, damaged []string, err error) {
	if err := d.adoptOldChats(); err != nil {
		return nil, nil, err
	}
	infos, err := d.list()
	if err != nil {
		return nil, nil, err
	}
	for _, info := range infos {
		if info.summary == nil {
			damaged = append(damaged, info.id)
		} else {
			chats = append(chats, info.summary.clone())
		}
	}
	return chats, damaged, nil
}

// Chats is like ChatList, but reads all messages of all chats. That's only
// meant for exporting them.
func (d *Data) Chats() (chats []*Chat, damaged []string, err error) {
	if err := d.adoptOldChats(); err != nil {
		return nil, nil, err
	}
	infos, err := d.list()
	if err != nil {
		return nil, nil, err
	}
	all, err := parallel(infos, func(info *chatInfo) (*Chat, error) {
		if info.summary == nil {
			return nil, nil
		}
		opened, head, err := d.openStored(info.id, false)
		switch {
		case err == nil:
			return opened.chat.clone(), nil
		case head != nil:
			return nil, nil // damaged as well
		}
		return nil, err
	})
	if err != nil {
		return nil, nil, err
	}
	for i, chat := range all {
		if chat == nil {
			damaged = append(damaged, infos[i].id)
		} else {
			chats = append(chats, chat)
		}
	}
	return chats, damaged, nil
}

// Chat returns a chat with its messages, which the caller may change.
func (d *Data) Chat(id string) (*Chat, error) {
	if err := d.adoptOldChats(); err != nil {
		return nil, err
	}
	opened, _, err := d.openStored(id, true)
	if err != nil {
		return nil, err
	}
	return opened.chat.clone(), nil
}

func (d *Data) changeChat(id string, change func(*Chat) error) (chat *Chat, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.adoptOldChatsLocked(); err != nil {
		return nil, err
	}
	err = retrying(func() error {
		before, head, err := d.openStored(id, true)
		if err != nil {
			return err
		}
		changed := before.chat.clone()
		if err := change(changed); err != nil {
			return err
		}
		if err := d.saveChat(id, before, head, changed); err != nil {
			return err
		}
		chat = changed
		return nil
	})
	return chat, err
}

func (d *Data) CreateChat(characterID, name, personaID string) (*Chat, error) {
	preferences, err := d.Preferences()
	if err != nil {
		return nil, err
	}
	chat := &Chat{ID: uuid.NewV4().String(), CreatedAt: d.timestamp(), ChatFields: defaultFields()}
	chat.CharacterID, chat.Name, chat.PersonaID = characterID, name, Ref(personaID)
	if background := jsonx.TrimSpace(preferences.DefaultBackground); background != "" {
		chat.Backgrounds = []string{background}
		chat.ActiveBackground = Ref(background)
	}
	return chat, d.addChat(chat)
}

func (d *Data) addChat(chat *Chat) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.saveChat(chat.ID, nil, nil, chat)
}

// UpdateChat applies a JSON object holding any of ChatFields.
func (d *Data) UpdateChat(id string, fields jsontext.Value) (*Chat, error) {
	return d.changeChat(id, func(chat *Chat) error { return jsonx.Unmarshal(fields, &chat.ChatFields) })
}

func (d *Data) DeleteChat(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.adoptOldChatsLocked(); err != nil {
		return err
	}
	return retrying(func() error { return d.deleteChat(id) })
}

func (d *Data) DeleteAllChats() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.deleteChats()
}

// ReplaceChats replaces all chats with a document of older versions, which has
// them by ID.
func (d *Data) ReplaceChats(document jsontext.Value) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	keys, err := d.chatKeys()
	if err != nil {
		return err
	}
	change := newChange()
	change.Delete = keys
	change.Put[OldChatsKey] = vault.Content{JSON: document}
	return d.apply(change)
}

func (d *Data) AddBackground(id, url string) (*Chat, error) {
	return d.changeChat(id, func(chat *Chat) error {
		if url := jsonx.TrimSpace(url); url != "" && !slices.Contains(chat.Backgrounds, url) {
			chat.Backgrounds = append(chat.Backgrounds, url)
		}
		return nil
	})
}

func (d *Data) RemoveBackground(id, url string) (*Chat, error) {
	return d.changeChat(id, func(chat *Chat) error {
		chat.Backgrounds = slices.DeleteFunc(chat.Backgrounds, func(b string) bool { return b == url })
		if string(chat.ActiveBackground) == url {
			chat.ActiveBackground = ""
		}
		return nil
	})
}

func (d *Data) ExportChat(id string) (string, error) {
	chat, err := d.Chat(id)
	if err != nil {
		return "", err
	}
	out, err := jsonx.MarshalIndent(chat)
	return string(out), err
}

// ImportChat adds an exported chat as a new one, so that the same export can
// be imported more than once.
func (d *Data) ImportChat(characterID, exported, personaID string) (*Chat, error) {
	if !jsontext.Value(exported).IsValid(jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true)) {
		return nil, errNotJSON
	}
	var required struct {
		Messages []jsontext.Value `json:"messages"`
		Name     *string          `json:"name"`
	}
	if jsonx.Unmarshal([]byte(exported), &required) != nil || required.Messages == nil || required.Name == nil {
		return nil, errNotChat
	}
	source, err := decodeChat(jsontext.Value(exported))
	if err != nil {
		return nil, errNotChat
	}
	chat := &Chat{
		ID: uuid.NewV4().String(), CreatedAt: d.timestamp(),
		Messages: source.Messages, RootID: source.RootID, ActiveChild: source.ActiveChild,
		ChatFields: ChatFields{
			CharacterID: characterID, PersonaID: Ref(personaID), Name: source.Name,
			TTSProvider: source.TTSProvider, TTSVoiceID: source.TTSVoiceID, TTSPitch: source.TTSPitch, TTSSpeed: source.TTSSpeed,
		},
	}
	return chat, d.addChat(chat)
}

// RestoreChat adds a chat from a backup under its original ID.
func (d *Data) RestoreChat(chat *Chat, replace bool) (Restored, error) {
	if chat.ID == "" {
		return "", errNoID
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.adoptOldChatsLocked(); err != nil {
		return "", err
	}
	var result Restored
	err := retrying(func() error {
		before, head, err := d.openStored(chat.ID, false)
		switch {
		case errors.Is(err, ErrChatNotFound):
			result = Added
			return d.saveChat(chat.ID, nil, nil, chat)
		case head == nil:
			return err
		case before != nil:
			saved, err := jsonx.Marshal(before.chat)
			if err != nil {
				return err
			}
			raw, err := jsonx.Marshal(chat)
			if err != nil {
				return err
			}
			if sameJSON(saved, raw) {
				result = Skipped
				return nil
			}
		}
		if !replace {
			result = Conflict
			return nil
		}
		result = Updated
		return d.saveChat(chat.ID, before, head, chat)
	})
	return result, err
}

func (c *Chat) message(id string) *Message {
	for i := range c.Messages {
		if c.Messages[i].ID == id {
			return &c.Messages[i]
		}
	}
	return nil
}

// ActivePath returns the shown conversation.
func (c *Chat) ActivePath() []Message {
	byID := make(map[string]int, len(c.Messages))
	for i := range c.Messages {
		byID[c.Messages[i].ID] = i
	}
	var path []Message
	for id := string(c.RootID); ; id = c.ActiveChild[id] {
		i, ok := byID[id]
		if !ok {
			return path
		}
		path = append(path, c.Messages[i])
		delete(byID, id) // damaged data could loop
	}
}

// Siblings returns all alternatives to a message, itself included, oldest
// first.
func (c *Chat) Siblings(id string) []Message {
	message := c.message(id)
	if message == nil {
		return nil
	}
	var siblings []Message
	for _, other := range c.Messages {
		if other.ParentID == message.ParentID {
			siblings = append(siblings, other)
		}
	}
	slices.SortStableFunc(siblings, func(a, b Message) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	return siblings
}

// LastActivity is when the chat was created or a message was last changed.
func (c *Chat) LastActivity() Time {
	last := c.CreatedAt
	for _, message := range c.Messages {
		last = max(last, message.UpdatedAt)
	}
	return last
}

func (c *Chat) setActive(parent, id string) {
	if parent == "" {
		c.RootID = Ref(id)
		return
	}
	if c.ActiveChild == nil {
		c.ActiveChild = map[string]string{}
	}
	c.ActiveChild[parent] = id
}

func (c *Chat) add(parent string, role Role, content string, now Time) Message {
	message := Message{ID: uuid.NewV4().String(), ParentID: Ref(parent), Role: role, Content: content, CreatedAt: now, UpdatedAt: now}
	c.Messages = append(c.Messages, message)
	c.setActive(parent, message.ID)
	return message
}

// SwitchBranch shows a message instead of its siblings.
func (d *Data) SwitchBranch(chatID, messageID string) (*Chat, error) {
	return d.changeChat(chatID, func(chat *Chat) error {
		if message := chat.message(messageID); message != nil {
			chat.setActive(string(message.ParentID), messageID)
		}
		return nil
	})
}

// AddMessage continues the shown conversation.
func (d *Data) AddMessage(chatID string, role Role, content string) (*Chat, Message, error) {
	var added Message
	chat, err := d.changeChat(chatID, func(chat *Chat) error {
		parent := ""
		if path := chat.ActivePath(); len(path) > 0 {
			parent = path[len(path)-1].ID
		}
		added = chat.add(parent, role, content, d.timestamp())
		return nil
	})
	return chat, added, err
}

// AddReply adds a message under a parent, or a first message if it's empty,
// and shows it instead of its siblings.
func (d *Data) AddReply(chatID, parent string, role Role, content string) (*Chat, Message, error) {
	var added Message
	chat, err := d.changeChat(chatID, func(chat *Chat) error {
		if parent != "" && chat.message(parent) == nil {
			return ErrMessageNotFound
		}
		added = chat.add(parent, role, content, d.timestamp())
		return nil
	})
	return chat, added, err
}

// SetMessage rewrites a message in place.
func (d *Data) SetMessage(chatID, messageID, content string) (*Chat, error) {
	return d.changeChat(chatID, func(chat *Chat) error {
		if message := chat.message(messageID); message != nil {
			message.Content, message.UpdatedAt = content, d.timestamp()
		}
		return nil
	})
}

// EditMessage adds the new text as an alternative, keeping the old message and
// its replies. It returns nil if the text is unchanged.
func (d *Data) EditMessage(chatID, messageID, content string) (*Chat, *Message, error) {
	var added *Message
	chat, err := d.changeChat(chatID, func(chat *Chat) error {
		message := chat.message(messageID)
		if message == nil || message.Content == content {
			return nil
		}
		m := chat.add(string(message.ParentID), message.Role, content, d.timestamp())
		added = &m
		return nil
	})
	return chat, added, err
}

// DeleteMessage removes a message. Its replies move up to its parent.
func (d *Data) DeleteMessage(chatID, messageID string) (*Chat, error) {
	return d.changeChat(chatID, func(chat *Chat) error {
		if message := chat.message(messageID); message != nil {
			chat.remove(*message)
		}
		return nil
	})
}

func (c *Chat) remove(target Message) {
	c.Messages = slices.DeleteFunc(c.Messages, func(m Message) bool { return m.ID == target.ID })
	for i := range c.Messages {
		if string(c.Messages[i].ParentID) == target.ID {
			c.Messages[i].ParentID = target.ParentID
		}
	}
	c.ActiveChild = maps.Clone(c.ActiveChild)
	child := c.ActiveChild[target.ID]
	delete(c.ActiveChild, target.ID)
	parent := string(target.ParentID)
	switch {
	case parent != "" && c.ActiveChild[parent] == target.ID && child != "":
		c.ActiveChild[parent] = child
	case parent != "" && c.ActiveChild[parent] == target.ID:
		delete(c.ActiveChild, parent)
		// The newest other version takes over.
		for _, other := range c.Messages {
			if string(other.ParentID) == parent {
				c.ActiveChild[parent] = other.ID
			}
		}
	case string(c.RootID) == target.ID:
		c.RootID = Ref(child)
		if child == "" {
			if i := slices.IndexFunc(c.Messages, func(m Message) bool { return m.ParentID == "" }); i >= 0 {
				c.RootID = Ref(c.Messages[i].ID)
			}
		}
	}
}
