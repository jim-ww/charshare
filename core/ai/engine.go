package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"strings"

	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/network"
)

// BrowserScheme starts the addresses of requests that the web app answers
// itself, see frontend/src/lib/core/models.ts.
const BrowserScheme = "browser:"

// Progress is how much of a download is done, in bytes.
type Progress struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

// EngineState is how far an Engine is from answering requests.
type EngineState string

const (
	EngineReady       EngineState = "ready"
	EngineStopped     EngineState = "stopped"     // installed, but not running
	EngineMissing     EngineState = "missing"     // Install can get it
	EngineUnsupported EngineState = "unsupported" // the user has to install it
)

type EngineStatus struct {
	Provider data.Provider `json:"provider"`
	State    EngineState   `json:"state"`
	Size     int64         `json:"size"` // of what Install downloads
	// Slow is whether models run without a GPU, as far as that is known.
	Slow bool `json:"slow"`
	// Erasable is whether there is something for Erase to delete.
	Erasable bool `json:"erasable"`
}

// Engine runs models on this device.
type Engine interface {
	Status(ctx context.Context) (EngineStatus, error)
	Install(ctx context.Context, emit func(Progress)) error
	// Start does nothing if it's running already.
	Start(ctx context.Context) error
	// Stop ends what Start has started.
	Stop()
	// Erase also deletes what Install and its models take up.
	Erase() error
}

// Model is one that is offered to people who don't know any.
type Model struct {
	Name string `json:"name"`
	Size int64  `json:"size"` // of the download
}

var (
	stheno8B = Model{"hf.co/bartowski/L3-8B-Stheno-v3.2-GGUF:Q4_K_M", 4_920_734_240}
	llama3B  = Model{"hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M", 2_019_377_696}
	llama1B  = Model{"hf.co/bartowski/Llama-3.2-1B-Instruct-GGUF:Q4_K_M", 807_694_464}
)

// Recommended returns a model that writes well, and smaller ones after it.
// slow is whether there's no GPU, see EngineStatus.
func Recommended(provider data.Provider, slow bool) []Model {
	switch {
	case provider != data.Browser:
		return []Model{stheno8B, llama3B}
	case slow: // where browsers can't load models of more than 4 GB
		return []Model{llama3B, llama1B}
	}
	return []Model{stheno8B, llama3B, llama1B}
}

// Starting returns a Fetch that starts Ollama when it's needed.
func Starting(engine Engine, fetch Fetch) Fetch {
	if engine == nil {
		return fetch
	}
	return func(ctx context.Context, r Request) (*Response, error) {
		response, err := fetch(ctx, r)
		if err == nil || ctx.Err() != nil || network.IsBlocked(err) || !isDefaultOllama(r.URL) || engine.Start(ctx) != nil {
			return response, err
		}
		return fetch(ctx, r)
	}
}

func isDefaultOllama(address string) bool {
	return strings.HasPrefix(address, "http://localhost:11434/") || strings.HasPrefix(address, "http://127.0.0.1:11434/")
}

// NeedsSetup reports whether the user has yet to choose an AI. One that it finds
// on this device counts as chosen from then on.
func (a *AI) NeedsSetup(ctx context.Context) (bool, error) {
	p, err := a.Data.Preferences()
	if err != nil {
		return false, err
	}
	c := p.Provider
	if c.Provider == data.Browser && !a.runs(ctx, data.Browser) { // from a backup of the web app
		return true, nil
	}
	if p.AIConfigured {
		return false, nil
	}
	switch c.Provider {
	case data.OpenRouter, data.HuggingFace:
		return c.APIKey == "" || !c.TOSAgreed, nil
	case data.OpenAICompatible:
		return c.BaseURL == "" || !c.TOSAgreed, nil
	case data.Ollama:
		if usual, _ := data.DefaultPreferences().ProviderConfigs.Get(string(data.Ollama)); c.BaseURL != usual.BaseURL || c.Model != usual.Model {
			return false, nil
		}
		// Browsers may ask the user before a page can look for it.
		if !a.runs(ctx, data.Ollama) {
			return true, nil
		}
	}
	if a.Check(ctx, c) != nil {
		return true, nil
	}
	return false, a.Worked()
}

// runs reports whether the models of a provider can run on this device.
func (a *AI) runs(ctx context.Context, provider data.Provider) bool {
	if a.Engine == nil {
		return false
	}
	status, err := a.Engine.Status(ctx)
	return err == nil && status.Provider == provider
}

// Worked remembers that the user has an AI, unless that is known already.
func (a *AI) Worked() error {
	p, err := a.Data.Preferences()
	if err != nil || p.AIConfigured {
		return err
	}
	var patch jsonx.Map[jsontext.Value]
	patch.Set("aiConfigured", jsontext.Value("true"))
	_, err = a.Data.UpdatePreferences(patch)
	return err
}

// ask sends a request to Ollama, or what answers like it.
func (a *AI) ask(ctx context.Context, c data.ProviderConfig, method, path string, body any) (io.ReadCloser, error) {
	name, base, ok := ollamaAPI(c)
	if !ok {
		return nil, fmt.Errorf("%s has no models to download", c.Provider)
	}
	r := Request{Method: method, URL: base + path}
	if body != nil {
		var err error
		if r.Body, err = jsonx.Marshal(body); err != nil {
			return nil, err
		}
		r.Header = map[string]string{"Content-Type": "application/json"}
	}
	response, err := a.Fetch(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("%s request failed: %w", name, err)
	}
	if response.Status < 200 || response.Status > 299 {
		defer response.Body.Close()
		answer, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
		return nil, &StatusError{name, response.Status, string(bytes.TrimSpace(answer))}
	}
	return response.Body, nil
}

// Models lists the ones that are on a server.
func (a *AI) Models(ctx context.Context, c data.ProviderConfig) ([]string, error) {
	body, err := a.ask(ctx, c, "GET", "/api/tags", nil)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	var list struct {
		Models *[]struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if jsonx.Unmarshal(raw, &list) != nil || list.Models == nil {
		_, base, _ := ollamaAPI(c)
		return nil, notAnAI(base)
	}
	names := []string{}
	for _, model := range *list.Models {
		names = append(names, model.Name)
	}
	return names, nil
}

// Download gets the chosen model. Downloads that were interrupted continue.
func (a *AI) Download(ctx context.Context, c data.ProviderConfig, emit func(Progress)) error {
	// Ollama itself doesn't know about the user's network settings.
	if a.Network != nil {
		if err := a.Network.Allow(network.Read); err != nil {
			return err
		}
	}
	body, err := a.ask(ctx, c, "POST", "/api/pull", map[string]any{"model": c.Model, "stream": true})
	if err != nil {
		return err
	}
	defer body.Close()
	files := map[string]Progress{}
	lines := bufio.NewReader(body)
	for {
		line, readErr := lines.ReadBytes('\n')
		var step struct {
			Status    string `json:"status"`
			Digest    string `json:"digest"`
			Total     int64  `json:"total"`
			Completed int64  `json:"completed"`
			Error     string `json:"error"`
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			if err := jsonx.Unmarshal(line, &step); err != nil {
				return fmt.Errorf("unexpected answer to a download: %w", err)
			}
		}
		switch {
		case step.Error != "":
			return errors.New(step.Error)
		case step.Status == "success":
			return nil
		case step.Total > 0:
			files[step.Digest] = Progress{step.Completed, step.Total}
			var sum Progress
			for _, file := range files {
				sum.Done, sum.Total = sum.Done+file.Done, sum.Total+file.Total
			}
			emit(sum)
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return fmt.Errorf("the download stopped: %w", readErr)
		}
	}
}

// DeleteModel frees the space that the chosen model takes up.
func (a *AI) DeleteModel(ctx context.Context, c data.ProviderConfig) error {
	body, err := a.ask(ctx, c, "DELETE", "/api/delete", map[string]string{"model": c.Model})
	if err != nil {
		return err
	}
	return body.Close()
}
