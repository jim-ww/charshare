package api

import (
	"context"
	"errors"
	"time"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/tokens"
)

const progressInterval = 200 * time.Millisecond

var errNoEngine = errors.New("AI models can't run on this device")

type replyInput struct {
	ChatID    string       `json:"chatId"`
	MessageID string       `json:"messageId"`
	Character ai.Character `json:"character"`
	Content   string       `json:"content"`
}

// aiProblem is why the AI server can't be used.
type aiProblem struct {
	Problem ai.Problem `json:"problem"`
	Message string     `json:"message"` // technical
}

type modelList struct {
	Installed   []string   `json:"installed"`
	Recommended []ai.Model `json:"recommended"`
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

// withProgress is like withAI, for downloads. It doesn't report more often than
// people can read.
func withProgress[In any](c *Core, f func(context.Context, In, func(ai.Progress)) error) operation {
	return wrapCall(func(ctx context.Context, in In, emit func([]byte)) (nothing, error) {
		if err := c.open(); err != nil {
			return nothing{}, err
		}
		var last time.Time
		return nothing{}, f(ctx, in, func(p ai.Progress) {
			if p.Done < p.Total && time.Since(last) < progressInterval {
				return
			}
			last = time.Now()
			if out, err := jsonx.Marshal(p); err == nil {
				emit(out)
			}
		})
	})
}

func (c *Core) aiOperations() map[string]operation {
	return map[string]operation{
		"ai.send": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.AI.Send(ctx, in.ChatID, in.Character, in.Content, emit)
		}),
		"ai.continue": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.AI.Continue(ctx, in.ChatID, in.Character, emit)
		}),
		"ai.regenerate": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.AI.Regenerate(ctx, in.ChatID, in.MessageID, in.Character, emit)
		}),
		"ai.resend": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.AI.Resend(ctx, in.ChatID, in.MessageID, in.Content, in.Character, emit)
		}),
		"ai.extend": c.streamReply(func(ctx context.Context, in replyInput, emit func(ai.Event)) error {
			return c.AI.Extend(ctx, in.ChatID, in.MessageID, in.Character, emit)
		}),
		"ai.draft": withAI(c, func(ctx context.Context, in replyInput) (string, error) {
			return c.AI.Draft(ctx, in.ChatID, in.Character)
		}),
		"ai.field": withAI(c, func(ctx context.Context, in fieldInput) (string, error) {
			return c.AI.Field(ctx, in.Field, in.Card, in.Instructions)
		}),
		// Tries out AI settings, the saved ones for null. Returns null if they
		// work.
		"ai.check": withAI(c, func(ctx context.Context, in *data.ProviderConfig) (*aiProblem, error) {
			saved := in == nil
			if saved {
				preferences, err := c.Data.Preferences()
				if err != nil {
					return nil, err
				}
				in = &preferences.Provider
			}
			if err := c.AI.Check(ctx, *in); err != nil {
				return &aiProblem{ai.ProblemOf(err), err.Error()}, nil
			}
			if saved {
				return nil, c.AI.Worked()
			}
			return nil, nil
		}),
		"ai.needsSetup": withAI(c, func(ctx context.Context, _ nothing) (bool, error) { return c.AI.NeedsSetup(ctx) }),
		// null if models can't run on this device.
		"ai.engine": wrapCall(func(ctx context.Context, _ nothing, _ func([]byte)) (*ai.EngineStatus, error) {
			if c.platform.Engine == nil {
				return nil, nil
			}
			status, err := c.platform.Engine.Status(ctx)
			return &status, err
		}),
		"ai.installEngine": withProgress(c, func(ctx context.Context, _ nothing, emit func(ai.Progress)) error {
			if c.platform.Engine == nil {
				return errNoEngine
			}
			return c.platform.Engine.Install(ctx, emit)
		}),
		"ai.startEngine": withAI(c, func(ctx context.Context, _ nothing) (nothing, error) {
			if c.platform.Engine == nil {
				return nothing{}, errNoEngine
			}
			return nothing{}, c.platform.Engine.Start(ctx)
		}),
		"ai.eraseEngine": wrap(func(nothing) (nothing, error) {
			if c.platform.Engine == nil {
				return nothing{}, nil
			}
			return nothing{}, c.platform.Engine.Erase()
		}),
		// These take a provider, its address and a model, as they are used
		// before the settings are saved.
		"ai.models": withAI(c, func(ctx context.Context, in data.ProviderConfig) (modelList, error) {
			installed, err := c.AI.Models(ctx, in)
			if err != nil {
				return modelList{}, err
			}
			slow := false
			if in.Provider == data.Browser && c.platform.Engine != nil {
				status, err := c.platform.Engine.Status(ctx)
				if err != nil {
					return modelList{}, err
				}
				slow = status.Slow
			}
			return modelList{installed, ai.Recommended(in.Provider, slow)}, nil
		}),
		"ai.downloadModel": withProgress(c, func(ctx context.Context, in data.ProviderConfig, emit func(ai.Progress)) error {
			return c.AI.Download(ctx, in, emit)
		}),
		"ai.deleteModel": withAI(c, func(ctx context.Context, in data.ProviderConfig) (nothing, error) {
			return nothing{}, c.AI.DeleteModel(ctx, in)
		}),
		"ai.chatTokens": withStore(c, func(in replyInput) (int, error) {
			chat, err := c.Data.Chat(in.ChatID)
			if err != nil {
				return 0, err
			}
			return c.AI.ChatTokens(chat, in.Character), nil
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
