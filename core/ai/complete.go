package ai

import (
	"context"
	"math"
	"slices"

	"charshare/core/data"
	"charshare/core/tokens"
)

const (
	maxContinuations    = 3
	continueInstruction = "Continue exactly where you left off. Do not repeat anything already written."
	// The model may count more tokens than our estimate, and adds a few per
	// message.
	safetyMargin = 0.1
)

// fitToContext drops the oldest text until the request fits, but never the
// system prompt or the newest message. A context size of 0 means unlimited.
func fitToContext(messages []Message, contextSize, reserved float64) []Message {
	if contextSize <= 0 {
		return messages
	}
	budget := int(max(0, contextSize-max(0, reserved)-math.Ceil(contextSize*safetyMargin)))
	counts := make([]int, len(messages))
	total := 0
	for i, m := range messages {
		counts[i] = tokens.Count(m.Content)
		total += counts[i]
	}
	first := 0
	if len(messages) > 0 && messages[0].Role == "system" {
		first = 1
	}
	next := first
	for total > budget && next < len(messages)-1 && total-budget >= counts[next] {
		total -= counts[next]
		next++
	}
	fitted := slices.Concat(messages[:first], messages[next:])
	if total > budget && next < len(messages)-1 {
		fitted[first].Content = tokens.TrimStart(fitted[first].Content, total-budget)
	}
	return fitted
}

// complete returns the model's reply, also when it was cut short by an error.
// Replies that hit the length limit are continued, as some services stop early
// when busy. onText gets the whole text so far.
func complete(ctx context.Context, fetch Fetch, c data.ProviderConfig, messages []Message, onText func(string)) (string, error) {
	full := ""
	for round := 0; ; round++ {
		text, finish, err := request(ctx, fetch, c, fitToContext(messages, c.ContextSize, c.MaxTokens), func(text string) { onText(full + text) })
		full += text
		if err != nil || finish != "length" || round == maxContinuations {
			return full, err
		}
		messages = append(slices.Clip(messages), Message{"assistant", text}, Message{"user", continueInstruction})
	}
}
