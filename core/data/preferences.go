package data

import (
	"encoding/json/jsontext"
	"fmt"

	"charshare/core/jsonx"
	"charshare/core/nostr"
)

// Provider names an AI service.
type Provider string

const (
	OpenRouter       Provider = "openrouter"
	Ollama           Provider = "ollama"
	HuggingFace      Provider = "huggingface"
	OpenAICompatible Provider = "openai_compatible"
	// Browser runs models inside the web app. Requests to it look like those to
	// Ollama.
	Browser Provider = "browser"
)

var providers = []Provider{OpenRouter, Ollama, HuggingFace, OpenAICompatible, Browser}

type ProviderConfig struct {
	Provider Provider `json:"provider"`
	APIKey   string   `json:"apiKey"`  // unused by Ollama
	BaseURL  string   `json:"baseUrl"` // Ollama and OpenAI-compatible only
	Model    string   `json:"model"`
	// TOSAgreed allows sending data to the provider. Not needed for those that
	// the user runs.
	TOSAgreed bool `json:"tosAgreed"`
	Sampling
	DisableThinking  bool    `json:"disable_thinking"`
	KeepAliveMinutes float64 `json:"keep_alive_minutes"` // Ollama and Browser only

	Unknown jsontext.Value `json:",embed"`
}

// Sampling holds the settings that "reset to defaults" covers.
type Sampling struct {
	Temperature       float64 `json:"temperature"`
	MaxTokens         float64 `json:"max_tokens"`
	ContextSize       float64 `json:"context_size"`
	TopK              float64 `json:"top_k"`
	TopP              float64 `json:"top_p"`
	MinP              float64 `json:"min_p"`
	RepetitionPenalty float64 `json:"repetition_penalty"`
	FrequencyPenalty  float64 `json:"frequency_penalty"`
	RequestTimeout    float64 `json:"request_timeout_seconds"` // 0 waits forever
}

func defaultProvider(provider Provider) ProviderConfig {
	c := ProviderConfig{
		Provider: provider, DisableThinking: true,
		Sampling: Sampling{Temperature: 1, MaxTokens: 512, ContextSize: 8192, TopP: 1, RepetitionPenalty: 1, RequestTimeout: 120},
	}
	switch provider {
	case OpenRouter:
		c.Model = "openrouter/free"
	case HuggingFace:
		c.Model = "Sao10K/L3-8B-Stheno-v3.2"
	case Ollama:
		c.Model, c.BaseURL = "hf.co/bartowski/L3-8B-Stheno-v3.2-GGUF:Q4_K_M", "http://localhost:11434"
		c.TOSAgreed, c.KeepAliveMinutes = true, 10
		c.Temperature, c.ContextSize, c.TopK, c.TopP, c.MinP, c.RepetitionPenalty = 1.15, 4096, 50, 0.9, 0.075, 1.1
	case Browser:
		c.Model = "hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M"
		c.TOSAgreed, c.KeepAliveMinutes = true, 10
		c.ContextSize, c.TopP, c.MinP, c.RepetitionPenalty = 4096, 0.95, 0.05, 1.1
		c.RequestTimeout = 600 // as it may run without a GPU
	}
	return c
}

type Preferences struct {
	Relays             []string `json:"nostrRelays"`
	Theme              string   `json:"theme"`
	BlockedTags        []string `json:"blockedTags"`
	BlockedAuthors     []string `json:"blockedAuthors"`
	HiddenCharacterIDs []string `json:"hiddenCharacterIds"`
	HiddenCommentIDs   []string `json:"hiddenCommentIds"`
	// PersonaSelections is the last persona used with each character.
	PersonaSelections map[string]string          `json:"personaSelections"`
	Provider          ProviderConfig             `json:"provider"`
	ProviderConfigs   jsonx.Map[*ProviderConfig] `json:"providerConfigs"`
	// AIConfigured is set once the AI has worked or the user has set it up.
	AIConfigured      bool     `json:"aiConfigured"`
	DefaultBackground string   `json:"defaultBackground"` // for new chats
	ChatOpacity       float64  `json:"chatOpacity"`       // percent
	ShowNSFW          bool     `json:"showNsfw"`
	WhisperConsent    bool     `json:"whisperConsentGiven"`
	WhisperModelSize  string   `json:"whisperModelSize"`
	MicSilenceTimeout *float64 `json:"micSilenceTimeoutMs"` // nil never stops
	TTSConsent        bool     `json:"ttsConsentGiven"`
	VoicevoxBaseURL   string   `json:"voicevoxBaseUrl"`
	AutoReadAloud     bool     `json:"autoReadAloud"`
	DisableSlideshows bool     `json:"disableSlideshows"`

	Unknown jsontext.Value `json:",embed"`
}

func DefaultPreferences() *Preferences {
	p := &Preferences{
		Relays: nostr.DefaultRelays(), Theme: "dracula", ChatOpacity: 100, WhisperModelSize: "tiny",
		MicSilenceTimeout: new(1500.0), VoicevoxBaseURL: "http://localhost:50021", Provider: defaultProvider(Ollama),
	}
	for _, provider := range providers {
		p.ProviderConfigs.Set(string(provider), new(defaultProvider(provider)))
	}
	return p
}

type object = jsonx.Map[jsontext.Value]

// decodeFields sets the fields it can, leaving others at their default. A
// single damaged setting must not lock the user out of the app.
func decodeFields(fields object, out any) {
	for name, value := range fields.All() {
		var one object
		one.Set(name, value)
		if raw, err := jsonx.Marshal(one); err == nil {
			_ = jsonx.Unmarshal(raw, out)
		}
	}
}

func decodeProvider(raw jsontext.Value) (*ProviderConfig, bool) {
	var fields object
	var name struct {
		Provider Provider `json:"provider"`
	}
	if jsonx.Unmarshal(raw, &fields) != nil || jsonx.Unmarshal(raw, &name) != nil || name.Provider == "" {
		return nil, false
	}
	c := defaultProvider(name.Provider)
	decodeFields(fields, &c)
	return &c, true
}

// decodePreferences fills in everything missing, such as settings and
// providers newer than the data.
func decodePreferences(fields object) *Preferences {
	p := DefaultPreferences()
	provider, _ := fields.Get("provider")
	configs, _ := fields.Get("providerConfigs")
	fields.Delete("provider")
	fields.Delete("providerConfigs")
	decodeFields(fields, p)

	var stored object
	if jsonx.Unmarshal(configs, &stored) == nil {
		for name, raw := range stored.All() {
			if c, ok := decodeProvider(raw); ok {
				p.ProviderConfigs.Set(name, c)
			}
		}
	}
	if c, ok := decodeProvider(provider); ok {
		p.Provider = *c
	}
	p.ProviderConfigs.Set(string(p.Provider.Provider), new(p.Provider))
	return p
}

func (d *Data) Preferences() (*Preferences, error) {
	fields, err := d.load(preferencesKey)
	if err != nil {
		return nil, err
	}
	return decodePreferences(fields), nil
}

func (d *Data) changePreferences(change func(*Preferences) error) (*Preferences, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, err := d.Preferences()
	if err != nil {
		return nil, err
	}
	if err := change(p); err != nil {
		return nil, err
	}
	return p, d.vault.Set(preferencesKey, p)
}

// UpdatePreferences replaces the given top-level settings.
func (d *Data) UpdatePreferences(patch object) (*Preferences, error) {
	return d.changePreferences(func(p *Preferences) error {
		raw, err := jsonx.Marshal(p)
		if err != nil {
			return err
		}
		var fields object
		if err := jsonx.Unmarshal(raw, &fields); err != nil {
			return err
		}
		for name, value := range patch.All() {
			fields.Set(name, value)
		}
		*p = *decodePreferences(fields)
		return nil
	})
}

// ImportPreferences applies a backup, which may be from an older version.
func (d *Data) ImportPreferences(backup object) (*Preferences, error) {
	if raw, ok := backup.Get("provider"); ok {
		if _, ok := decodeProvider(raw); !ok {
			backup.Delete("provider")
		}
	}
	return d.UpdatePreferences(backup)
}

// UpdateProvider changes settings of the active provider.
func (d *Data) UpdateProvider(patch object) (*Preferences, error) {
	return d.changePreferences(func(p *Preferences) error {
		decodeFields(patch, &p.Provider)
		p.ProviderConfigs.Set(string(p.Provider.Provider), new(p.Provider))
		return nil
	})
}

// SwitchProvider activates a provider with the settings last used with it.
func (d *Data) SwitchProvider(provider Provider) (*Preferences, error) {
	return d.changePreferences(func(p *Preferences) error {
		config, ok := p.ProviderConfigs.Get(string(provider))
		if !ok {
			return fmt.Errorf("unknown AI provider %q", provider)
		}
		p.Provider = *config
		return nil
	})
}

// ResetSampling restores the active provider's advanced settings.
func (d *Data) ResetSampling() (*Preferences, error) {
	return d.changePreferences(func(p *Preferences) error {
		p.Provider.Sampling = defaultProvider(p.Provider.Provider).Sampling
		p.ProviderConfigs.Set(string(p.Provider.Provider), new(p.Provider))
		return nil
	})
}
