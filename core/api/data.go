package api

import (
	"encoding/json/jsontext"

	"charshare/core/data"
	"charshare/core/jsonx"
)

type object = jsonx.Map[jsontext.Value]

type chatList struct {
	Chats   []*data.Chat `json:"chats"`
	Damaged []string     `json:"damaged"`
}

type chatSummaries struct {
	Chats   []*data.ChatSummary `json:"chats"`
	Damaged []string            `json:"damaged"`
}

type createChatInput struct {
	CharacterID string `json:"characterId"`
	Name        string `json:"name"`
	PersonaID   string `json:"personaId"`
}

type importChatInput struct {
	CharacterID string `json:"characterId"`
	PersonaID   string `json:"personaId"`
	JSON        string `json:"json"`
}

type updateChatInput struct {
	ID     string         `json:"id"`
	Fields jsontext.Value `json:"fields"`
}

type backgroundInput struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

type messageInput struct {
	ChatID    string    `json:"chatId"`
	MessageID string    `json:"messageId"`
	ParentID  *string   `json:"parentId"` // absent continues the conversation
	Role      data.Role `json:"role"`
	Content   string    `json:"content"`
}

type messageOutput struct {
	Chat    *data.Chat    `json:"chat"`
	Message *data.Message `json:"message"`
}

type personaInput struct {
	ID string `json:"id"`
	data.PersonaDraft
}

func (c *Core) dataOperations() map[string]operation {
	return map[string]operation{
		"chats.list": withStore(c, func(nothing) (chatList, error) {
			chats, damaged, err := c.Data.Chats()
			return chatList{chats, damaged}, err
		}),
		// Like chats.list, but without messages.
		"chats.summaries": withStore(c, func(nothing) (chatSummaries, error) {
			chats, damaged, err := c.Data.ChatList()
			return chatSummaries{chats, damaged}, err
		}),
		"chats.get": withStore(c, func(id string) (*data.Chat, error) { return c.Data.Chat(id) }),
		"chats.create": withStore(c, func(in createChatInput) (*data.Chat, error) {
			return c.Data.CreateChat(in.CharacterID, in.Name, in.PersonaID)
		}),
		"chats.update": withStore(c, func(in updateChatInput) (*data.Chat, error) {
			return c.Data.UpdateChat(in.ID, in.Fields)
		}),
		"chats.delete":    withStore(c, func(id string) (nothing, error) { return nothing{}, c.Data.DeleteChat(id) }),
		"chats.deleteAll": withStore(c, func(nothing) (nothing, error) { return nothing{}, c.Data.DeleteAllChats() }),
		"chats.addBackground": withStore(c, func(in backgroundInput) (*data.Chat, error) {
			return c.Data.AddBackground(in.ID, in.URL)
		}),
		"chats.removeBackground": withStore(c, func(in backgroundInput) (*data.Chat, error) {
			return c.Data.RemoveBackground(in.ID, in.URL)
		}),
		"chats.export": withStore(c, func(id string) (string, error) { return c.Data.ExportChat(id) }),
		"chats.import": withStore(c, func(in importChatInput) (*data.Chat, error) {
			return c.Data.ImportChat(in.CharacterID, in.JSON, in.PersonaID)
		}),
		"chats.addMessage": withStore(c, func(in messageInput) (messageOutput, error) {
			if in.ParentID == nil {
				chat, message, err := c.Data.AddMessage(in.ChatID, in.Role, in.Content)
				return messageOutput{chat, &message}, err
			}
			chat, message, err := c.Data.AddReply(in.ChatID, *in.ParentID, in.Role, in.Content)
			return messageOutput{chat, &message}, err
		}),
		"chats.setMessage": withStore(c, func(in messageInput) (*data.Chat, error) {
			return c.Data.SetMessage(in.ChatID, in.MessageID, in.Content)
		}),
		"chats.editMessage": withStore(c, func(in messageInput) (messageOutput, error) {
			chat, message, err := c.Data.EditMessage(in.ChatID, in.MessageID, in.Content)
			return messageOutput{chat, message}, err
		}),
		"chats.deleteMessage": withStore(c, func(in messageInput) (*data.Chat, error) {
			return c.Data.DeleteMessage(in.ChatID, in.MessageID)
		}),
		"chats.switchBranch": withStore(c, func(in messageInput) (*data.Chat, error) {
			return c.Data.SwitchBranch(in.ChatID, in.MessageID)
		}),

		"personas.list": withStore(c, func(nothing) ([]*data.Persona, error) { return c.Data.Personas() }),
		"personas.create": withStore(c, func(in data.PersonaDraft) (*data.Persona, error) {
			return c.Data.CreatePersona(in.Name, in.Description)
		}),
		"personas.update": withStore(c, func(in personaInput) (*data.Persona, error) {
			return c.Data.UpdatePersona(in.ID, in.Name, in.Description)
		}),
		"personas.delete": withStore(c, func(id string) (nothing, error) { return nothing{}, c.Data.DeletePersona(id) }),
		"personas.export": withStore(c, func(id string) (string, error) { return c.Data.ExportPersona(id) }),
		"personas.parse":  wrap(data.ParsePersona),

		"preferences.get":    withStore(c, func(nothing) (*data.Preferences, error) { return c.Data.Preferences() }),
		"preferences.update": withStore(c, func(patch object) (*data.Preferences, error) { return c.Data.UpdatePreferences(patch) }),
		"preferences.updateProvider": withStore(c, func(patch object) (*data.Preferences, error) {
			return c.Data.UpdateProvider(patch)
		}),
		"preferences.switchProvider": withStore(c, func(provider data.Provider) (*data.Preferences, error) {
			return c.Data.SwitchProvider(provider)
		}),
		"preferences.resetSampling": withStore(c, func(nothing) (*data.Preferences, error) { return c.Data.ResetSampling() }),
	}
}
