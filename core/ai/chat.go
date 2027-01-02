package ai

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"

	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/tokens"
)

// DefaultSystemPrompt is used for characters without one.
//
//go:embed system_prompt.txt
var DefaultSystemPrompt string

const (
	outOfCharacterRule = "Any text inside parentheses ( ) in a message from {{user}} is an out-of-character " +
		"instruction to you, not dialogue or narration. Follow it exactly, then continue the scene " +
		"without the parenthesized text itself appearing in your reply, unless the instruction says otherwise. " +
		"Parentheses in your own ({{char}}'s) replies carry no special meaning and are just prose."

	draftInstructions = "Write the next message from {{user}}'s perspective in this fictional chat " +
		"with {{char}}, considering the conversation so far. Only control {{user}}: write their " +
		"dialogue, actions, and thoughts, and nothing else. This is a separate, absolute rule: never " +
		"write {{char}}'s dialogue, actions, reactions, or narration, even briefly or in passing — not " +
		"even a short reaction line. Stop the moment {{user}}'s turn is done; do not continue into " +
		"what {{char}} says or does next, and do not write both sides of the exchange."
)

// Character holds the fields of a character that the model gets to see.
// Names are left as {{char}} and {{user}}.
type Character struct {
	SystemPrompt     string   `json:"system_prompt"`
	Personality      string   `json:"personality"`
	Scenario         string   `json:"scenario"`
	ExampleDialogues []string `json:"example_dialogues"`
}

// Event reports progress of a reply. The first one, without content, means
// that the chat now has the message.
type Event struct {
	MessageID string `json:"messageId"`
	Content   string `json:"content"` // the whole message so far
}

type AI struct {
	Data    *data.Data
	Fetch   Fetch
	Engine  Engine          // nil if there is none
	Network *network.Policy // nil allows everything
}

// section wraps text in a tag, or returns nothing if it's empty.
func section(tag, text string) string {
	if text == "" {
		return ""
	}
	return "<" + tag + ">\n" + text + "\n</" + tag + ">"
}

func joinSections(sections ...string) string {
	return strings.Join(slices.DeleteFunc(sections, func(s string) bool { return s == "" }), "\n\n")
}

func (a *AI) persona(chat *data.Chat) string {
	persona, err := a.Data.Persona(string(chat.PersonaID))
	if err != nil {
		return "" // deleted or never chosen
	}
	return section("UserPersona", persona.Description)
}

func (a *AI) systemPrompt(chat *data.Chat, c Character) string {
	prompt := c.SystemPrompt
	if prompt == "" {
		prompt = DefaultSystemPrompt
	}
	return joinSections(
		section("SystemPrompt", prompt),
		section("Personality", c.Personality),
		section("Scenario", c.Scenario),
		section("ExampleDialogues", strings.Join(c.ExampleDialogues, "\n---\n")),
		a.persona(chat),
		outOfCharacterRule,
	)
}

// draftPrompt leaves out the character's own instructions, which usually
// forbid writing for the user.
func (a *AI) draftPrompt(chat *data.Chat, c Character) string {
	return joinSections(section("Instructions", draftInstructions), section("Scenario", c.Scenario), a.persona(chat), outOfCharacterRule)
}

func conversation(system string, history []data.Message) []Message {
	messages := []Message{{"system", system}}
	for _, m := range history {
		role := "assistant"
		if m.Role == data.RoleUser {
			role = "user"
		}
		messages = append(messages, Message{role, m.Content})
	}
	return messages
}

// ChatTokens estimates the size of the next request in a chat.
func (a *AI) ChatTokens(chat *data.Chat, c Character) int {
	total := 0
	for _, m := range conversation(a.systemPrompt(chat, c), chat.ActivePath()) {
		total += tokens.Count(m.Content)
	}
	return total
}

// Send adds the user's message and streams a reply to it.
func (a *AI) Send(ctx context.Context, chatID string, c Character, text string, emit func(Event)) error {
	return a.reply(ctx, c, emit, func(d *data.Data) (*data.Chat, string, error) {
		chat, message, err := d.AddMessage(chatID, data.RoleUser, text)
		return chat, message.ID, err
	})
}

// Continue adds another reply without a new message from the user.
func (a *AI) Continue(ctx context.Context, chatID string, c Character, emit func(Event)) error {
	return a.reply(ctx, c, emit, func(d *data.Data) (*data.Chat, string, error) {
		chat, err := d.Chat(chatID)
		if err != nil {
			return nil, "", err
		}
		last := ""
		if path := chat.ActivePath(); len(path) > 0 {
			last = path[len(path)-1].ID
		}
		return chat, last, nil
	})
}

// Regenerate adds an alternative to a reply, keeping the old one.
func (a *AI) Regenerate(ctx context.Context, chatID, messageID string, c Character, emit func(Event)) error {
	return a.reply(ctx, c, emit, func(d *data.Data) (*data.Chat, string, error) {
		chat, err := d.Chat(chatID)
		if err != nil {
			return nil, "", err
		}
		history, err := pathTo(chat, messageID)
		if err != nil {
			return nil, "", err
		}
		return chat, string(history[len(history)-1].ParentID), nil
	})
}

// Resend replaces a message of the user, keeping the old one as an
// alternative, and streams a reply to it. Unchanged text only gets a new reply.
func (a *AI) Resend(ctx context.Context, chatID, messageID, text string, c Character, emit func(Event)) error {
	return a.reply(ctx, c, emit, func(d *data.Data) (*data.Chat, string, error) {
		chat, edited, err := d.EditMessage(chatID, messageID, text)
		if edited != nil {
			messageID = edited.ID
		}
		return chat, messageID, err
	})
}

// Extend continues a reply that stopped too early.
func (a *AI) Extend(ctx context.Context, chatID, messageID string, c Character, emit func(Event)) error {
	chat, err := a.Data.Chat(chatID)
	if err != nil {
		return err
	}
	history, err := pathTo(chat, messageID)
	if err != nil {
		return err
	}
	history = slices.Clone(history)
	last := &history[len(history)-1]
	message, text := *last, unfinish(last.Content)
	last.Content = text.kept
	messages := append(conversation(a.systemPrompt(chat, c), history), Message{"user", continueInstruction})
	return a.stream(ctx, chatID, message, messages, text.with, emit)
}

// Draft writes the user's next message without adding it to the chat.
func (a *AI) Draft(ctx context.Context, chatID string, c Character) (string, error) {
	chat, err := a.Data.Chat(chatID)
	if err != nil {
		return "", err
	}
	return a.completeQuietly(ctx, conversation(a.draftPrompt(chat, c), chat.ActivePath()))
}

func (a *AI) completeQuietly(ctx context.Context, messages []Message) (string, error) {
	preferences, err := a.Data.Preferences()
	if err != nil {
		return "", err
	}
	text, err := complete(ctx, a.Fetch, preferences.Provider, messages, func(string) {})
	if err != nil {
		return "", err
	}
	return text, nil
}

// pathTo returns the shown conversation up to and including a message.
func pathTo(chat *data.Chat, messageID string) ([]data.Message, error) {
	path := chat.ActivePath()
	i := slices.IndexFunc(path, func(m data.Message) bool { return m.ID == messageID })
	if i < 0 {
		return nil, data.ErrMessageNotFound
	}
	return path[:i+1], nil
}

// reply streams a new message in answer to the one that prepare returns, or a
// first one if it's empty. What prepare changes is saved together with it.
func (a *AI) reply(ctx context.Context, c Character, emit func(Event), prepare func(*data.Data) (*data.Chat, string, error)) error {
	var (
		chat    *data.Chat
		history []data.Message
		message data.Message
	)
	if err := a.Data.Batch(func(d *data.Data) (err error) {
		var parent string
		if chat, parent, err = prepare(d); err != nil {
			return err
		}
		if parent != "" {
			if history, err = pathTo(chat, parent); err != nil {
				return err
			}
		}
		_, message, err = d.AddReply(chat.ID, parent, data.RoleCharacter, "")
		return err
	}); err != nil {
		return err
	}
	return a.stream(ctx, chat.ID, message, conversation(a.systemPrompt(chat, c), history), func(text string) string { return text }, emit)
}

// stream puts the model's reply into a message, as with returns it. What has
// arrived is kept if it's canceled or fails.
func (a *AI) stream(ctx context.Context, chatID string, message data.Message, messages []Message, with func(string) string, emit func(Event)) error {
	emit(Event{MessageID: message.ID, Content: message.Content})
	preferences, err := a.Data.Preferences()
	added := ""
	if err == nil {
		added, err = complete(ctx, a.Fetch, preferences.Provider, messages, func(text string) {
			emit(Event{MessageID: message.ID, Content: with(text)})
		})
	}
	if added == "" {
		if err != nil && message.Content == "" {
			_, deleteErr := a.Data.DeleteMessage(chatID, message.ID)
			return errors.Join(err, deleteErr)
		}
		return err
	}
	if err == nil {
		_ = a.Worked() // or else the user is offered to set one up again
	}
	_, err = a.Data.SetMessage(chatID, message.ID, with(added))
	if errors.Is(err, data.ErrChatNotFound) {
		return nil // deleted in the meantime
	}
	return err
}
