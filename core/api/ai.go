package api

import (
	"context"

	"charshare/core/ai"
	"charshare/core/jsonx"
	"charshare/core/tokens"
)

type replyInput struct {
	ChatID    string       `json:"chatId"`
	MessageID string       `json:"messageId"`
	Character ai.Character `json:"character"`
	Content   string       `json:"content"`
}

type fieldInput struct {
	Field        string  `json:"field"`
	Card         ai.Card `json:"card"`
	Instructions string  `json:"instructions"`
}

// withAI is like withStore, for operations that wait for a language model.
func withAI[In, Out any](c *Core, f func(context.Context, In) (Out, error)) operation {
	return wrapCall(func(ctx context.Context, in In, _ func([]byte)) (Out, error) {
		if err := c.open(); err != nil {
			var none Out
			return none, err
		}
		return f(ctx, in)
	})
}

// streamReply is for operations that report ai.Event.
func (c *Core) streamReply(f func(context.Context, replyInput, func(ai.Event)) error) operation {
	return wrapCall(func(ctx context.Context, in replyInput, emit func([]byte)) (nothing, error) {
		if err := c.open(); err != nil {
			return nothing{}, err
		}
		return nothing{}, f(ctx, in, func(event ai.Event) {
			if out, err := jsonx.Marshal(event); err == nil {
				emit(out)
			}
		})
	})
}

func (c *Core) aiOperations() map[string]operation {
	return map[string]operation{
		"ai.send": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.ai.Send(ctx, in.ChatID, in.Character, in.Content, emit)
		}),
		"ai.continue": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.ai.Continue(ctx, in.ChatID, in.Character, emit)
		}),
		"ai.regenerate": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.ai.Regenerate(ctx, in.ChatID, in.MessageID, in.Character, emit)
		}),
		"ai.resend": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.ai.Resend(ctx, in.ChatID, in.MessageID, in.Content, in.Character, emit)
		}),
		"ai.extend": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.ai.Extend(ctx, in.ChatID, in.MessageID, in.Character, emit)
		}),
		"ai.draft": withAI(c, func(ctx context.Context, in replyInput) (string, error) {
			return c.ai.Draft(ctx, in.ChatID, in.Character)
		}),
		"ai.field": withAI(c, func(ctx context.Context, in fieldInput) (string, error) {
			return c.ai.Field(ctx, in.Field, in.Card, in.Instructions)
		}),
		"ai.chatTokens": withStore(c, func(in replyInput) (int, error) {
			chat, err := c.data.Chat(in.ChatID)
			if err != nil {
				return 0, err
			}
			return c.ai.ChatTokens(chat, in.Character), nil
		}),
		"tokens.count": wrap(func(texts []string) ([]int, error) {
			counts := make([]int, len(texts))
			for i, text := range texts {
				counts[i] = tokens.Count(text)
			}
			return counts, nil
		}),
	}
}
