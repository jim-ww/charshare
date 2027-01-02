// Package ai talks to language models: it writes the prompts, streams the
// replies and saves them to chats.
package ai

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"charshare/core/data"
	"charshare/core/jsonx"
)

// Message is one message of a request.
type Message struct {
	Role    string `json:"role"` // system, user or assistant
	Content string `json:"content"`
}

type Request struct {
	Method string // POST if empty
	URL    string
	Header map[string]string
	Body   []byte
}

type Response struct {
	Status int
	Body   io.ReadCloser
}

// Fetch sends a request. The body must be readable while it arrives, and
// fail once ctx is canceled.
type Fetch func(ctx context.Context, r Request) (*Response, error)

const maxErrorBody = 4 << 10

// StatusError is an answer that says that a request failed.
type StatusError struct {
	Name   string // of the service
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s request failed: %d %s", e.Name, e.Status, e.Body)
}

type openAIRequest struct {
	Model             string     `json:"model"`
	Messages          []Message  `json:"messages"`
	Stream            bool       `json:"stream"`
	Temperature       float64    `json:"temperature"`
	MaxTokens         float64    `json:"max_tokens"`
	TopP              float64    `json:"top_p"`
	MinP              float64    `json:"min_p"`
	RepetitionPenalty *float64   `json:"repetition_penalty,omitempty"`
	FrequencyPenalty  float64    `json:"frequency_penalty"`
	Reasoning         *reasoning `json:"reasoning,omitempty"`
}

type reasoning struct {
	Effort string `json:"effort"`
}

type ollamaRequest struct {
	Model     string        `json:"model"`
	Messages  []Message     `json:"messages"`
	Stream    bool          `json:"stream"`
	KeepAlive string        `json:"keep_alive"`
	Think     *bool         `json:"think,omitempty"`
	Options   ollamaOptions `json:"options"`
}

type ollamaOptions struct {
	Temperature   float64 `json:"temperature"`
	TopK          float64 `json:"top_k"`
	TopP          float64 `json:"top_p"`
	MinP          float64 `json:"min_p"`
	RepeatPenalty float64 `json:"repeat_penalty"`
	NumPredict    float64 `json:"num_predict"`
	NumCtx        float64 `json:"num_ctx"`
}

// chunk is one part of a streamed reply, in either format.
type chunk struct {
	// OpenAI
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	// Ollama
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	DoneReason string `json:"done_reason"`
}

func baseURL(c data.ProviderConfig) string {
	return strings.TrimSuffix(jsonx.TrimSpace(c.BaseURL), "/")
}

// ollamaAPI returns where a provider takes requests like those to Ollama, if it
// does.
func ollamaAPI(c data.ProviderConfig) (name, base string, ok bool) {
	switch c.Provider {
	case data.Ollama:
		return "Ollama", baseURL(c), true
	case data.Browser:
		return "The AI in this browser", BrowserScheme, true
	}
	return "", "", false
}

func buildRequest(c data.ProviderConfig, messages []Message) (name string, r Request, err error) {
	r.Header = map[string]string{"Content-Type": "application/json"}
	if name, base, ok := ollamaAPI(c); ok {
		body := ollamaRequest{
			Model: c.Model, Messages: messages, Stream: true,
			KeepAlive: strconv.FormatFloat(c.KeepAliveMinutes, 'f', -1, 64) + "m",
			Options: ollamaOptions{
				Temperature: c.Temperature, TopK: c.TopK, TopP: c.TopP, MinP: c.MinP,
				RepeatPenalty: c.RepetitionPenalty, NumPredict: c.MaxTokens, NumCtx: c.ContextSize,
			},
		}
		if c.DisableThinking {
			body.Think = new(false)
		}
		r.URL = base + "/api/chat"
		r.Body, err = jsonx.Marshal(body)
		return name, r, err
	}

	body := openAIRequest{
		Model: c.Model, Messages: messages, Stream: true, Temperature: c.Temperature, MaxTokens: c.MaxTokens,
		TopP: c.TopP, MinP: c.MinP, FrequencyPenalty: c.FrequencyPenalty,
	}
	switch c.Provider {
	case data.OpenRouter:
		name, r.URL = "OpenRouter", "https://openrouter.ai/api/v1/chat/completions"
		body.RepetitionPenalty = &c.RepetitionPenalty
		if c.DisableThinking {
			body.Reasoning = &reasoning{Effort: "none"}
		}
	case data.HuggingFace:
		name, r.URL = "Hugging Face", "https://router.huggingface.co/v1/chat/completions"
	case data.OpenAICompatible:
		name, r.URL = "OpenAI-compatible", baseURL(c)+"/chat/completions"
	default:
		return "", r, fmt.Errorf("unknown AI provider %q", c.Provider)
	}
	r.Header["Accept"] = "text/event-stream"
	// Some self-hosted servers need no key.
	if c.APIKey != "" || c.Provider != data.OpenAICompatible {
		r.Header["Authorization"] = "Bearer " + c.APIKey
	}
	r.Body, err = jsonx.Marshal(body)
	return name, r, err
}

// request sends one request and returns the reply, also when it was cut short
// by an error. finish is why the model stopped.
func request(ctx context.Context, fetch Fetch, c data.ProviderConfig, messages []Message, onText func(string)) (text, finish string, err error) {
	name, r, err := buildRequest(c, messages)
	if err != nil {
		return "", "", err
	}
	if c.RequestTimeout > 0 {
		timeout := time.Duration(c.RequestTimeout * float64(time.Second))
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, timeout, fmt.Errorf("%s took longer than the request timeout of %v", name, timeout))
		defer cancel()
	}
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = context.Cause(ctx)
		}
	}()

	response, err := fetch(ctx, r)
	if err != nil {
		return "", "", fmt.Errorf("%s request failed: %w", name, err)
	}
	defer response.Body.Close()
	if response.Status < 200 || response.Status > 299 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
		return "", "", &StatusError{name, response.Status, string(bytes.TrimSpace(body))}
	}

	var raw strings.Builder
	lines := bufio.NewReader(response.Body)
	answered := false
	for {
		line, readErr := lines.ReadBytes('\n')
		answered = answered || isReply(line)
		part, err := parseLine(line)
		if err != nil {
			return stripThinking(raw.String()), finish, fmt.Errorf("%s request failed: %w", name, err)
		}
		delta := part.Message.Content
		if part.DoneReason != "" {
			finish = part.DoneReason
		}
		if len(part.Choices) > 0 {
			delta += part.Choices[0].Delta.Content
			if reason := part.Choices[0].FinishReason; reason != "" {
				finish = reason
			}
		}
		if delta != "" {
			raw.WriteString(delta)
			onText(stripThinking(raw.String()))
		}
		if errors.Is(readErr, io.EOF) && !answered {
			return "", "", notAnAI(r.URL)
		}
		if errors.Is(readErr, io.EOF) {
			return stripThinking(raw.String()), finish, nil
		}
		if readErr != nil {
			return stripThinking(raw.String()), finish, fmt.Errorf("%s stopped responding: %w", name, readErr)
		}
	}
}

// isReply reports whether a line looks like a part of a reply, which other
// servers than those for AI don't send.
func isReply(line []byte) bool {
	return bytes.Contains(line, []byte(`"choices"`)) || bytes.Contains(line, []byte(`"message"`)) || bytes.Contains(line, []byte("[DONE]"))
}

func notAnAI(address string) error {
	return &CheckError{WrongAddress, fmt.Errorf("no AI server answers at %s", address)}
}

// parseLine reads a line of either an event stream or a list of JSON objects.
// Lines that are neither, such as keep-alive comments, are skipped.
func parseLine(line []byte) (chunk, error) {
	line = bytes.TrimSpace(line)
	line = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
	if len(line) == 0 || line[0] != '{' {
		return chunk{}, nil
	}
	// The status is already 200 when an error happens during the reply.
	// Ollama sends a string, the others an object.
	var simple struct {
		Error string `json:"error"`
	}
	if jsonx.Unmarshal(line, &simple) == nil && simple.Error != "" {
		return chunk{}, errors.New(simple.Error)
	}
	var detailed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if jsonx.Unmarshal(line, &detailed) == nil && detailed.Error.Message != "" {
		return chunk{}, errors.New(detailed.Error.Message)
	}
	var c chunk
	if jsonx.Unmarshal(line, &c) != nil {
		return chunk{}, nil
	}
	return c, nil
}

// stripThinking removes reasoning that some models write into the reply itself.
// It runs on the whole reply for every part that arrives.
func stripThinking(text string) string {
	kept := ""
	for {
		start, inside := findTag(text, "<think")
		if start < 0 {
			break
		}
		_, end := findTag(text[inside:], "</think")
		if end < 0 {
			break
		}
		kept += text[:start]
		text = text[inside+end:]
	}
	kept += text
	if start, _ := findTag(kept, "<think"); start >= 0 {
		return kept[:start] // still thinking
	}
	return kept
}

// findTag returns where the first tag that begins with name, in any case,
// starts and ends, or -1.
func findTag(text, name string) (start, end int) {
	for from := 0; ; from++ {
		i := strings.IndexByte(text[from:], '<')
		if i < 0 {
			return -1, -1
		}
		if from += i; len(text)-from < len(name) {
			return -1, -1
		}
		if strings.EqualFold(text[from:from+len(name)], name) {
			size := strings.IndexByte(text[from:], '>')
			if size < 0 {
				return -1, -1
			}
			return from, from + size + 1
		}
	}
}
