// Package card converts characters to and from TavernAI cards, as JSON or
// embedded in a PNG. It reads V1 and V2 and writes V2.
package card

import (
	"encoding/base64"
	"errors"
	"regexp"
	"strings"

	"charshare/core/jsonx"
	"charshare/core/png"
)

const (
	pngKeyword = "chara"
	specV2     = "chara_card_v2"
)

var startMarker = regexp.MustCompile(`(?i)<START>`)

// Draft is a character as imported, before it has an ID or author.
type Draft struct {
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	Personality        string   `json:"personality"`
	Scenario           string   `json:"scenario"`
	Tags               []string `json:"tags"`
	NSFW               bool     `json:"nsfw"`
	Language           string   `json:"language"`
	SystemPrompt       string   `json:"system_prompt"`
	FirstMessage       string   `json:"first_message"`
	AlternateGreetings []string `json:"alternate_greetings"`
	ExampleDialogues   []string `json:"example_dialogues"`
	CommentsEnabled    bool     `json:"comments_enabled"`
	SlideshowEnabled   bool     `json:"slideshow_enabled"`
}

type cardV2 struct {
	Spec        string     `json:"spec"`
	SpecVersion string     `json:"spec_version"`
	Data        cardV2Data `json:"data"`
}

type cardV2Data struct {
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	Personality        string   `json:"personality"`
	Scenario           string   `json:"scenario"`
	FirstMessage       string   `json:"first_mes"`
	ExampleMessages    string   `json:"mes_example"`
	SystemPrompt       string   `json:"system_prompt"`
	AlternateGreetings []string `json:"alternate_greetings"`
	Tags               []string `json:"tags"`
	CreatorNotes       string   `json:"creator_notes"`
}

// ParseJSON reads a card. Fields of the wrong type count as missing, since
// cards come from many different tools.
func ParseJSON(data []byte) (Draft, error) {
	var parsed any
	if jsonx.Unmarshal(data, &parsed) != nil {
		return Draft{}, errors.New("Not valid JSON.")
	}
	fields, _ := parsed.(map[string]any)
	draft := Draft{CommentsEnabled: true}
	if fields["spec"] == specV2 {
		fields, _ = fields["data"].(map[string]any)
		draft.SystemPrompt = text(fields, "system_prompt")
		draft.Tags = texts(fields, "tags")
		draft.AlternateGreetings = texts(fields, "alternate_greetings")
	}
	draft.Name = text(fields, "name")
	if draft.Name == "" {
		return Draft{}, errors.New("Not a valid character card — missing a name.")
	}
	draft.Description = text(fields, "description")
	draft.Personality = text(fields, "personality")
	draft.Scenario = text(fields, "scenario")
	draft.FirstMessage = text(fields, "first_mes")
	draft.ExampleDialogues = splitExamples(text(fields, "mes_example"))
	return draft, nil
}

// ParsePNG reads the card embedded in a PNG.
func ParsePNG(image []byte) (Draft, error) {
	encoded, _ := png.ReadText(image, pngKeyword)
	if encoded == "" {
		return Draft{}, errors.New("No embedded character card found in this PNG.")
	}
	encoded = strings.TrimRight(strings.Join(strings.Fields(encoded), ""), "=")
	data, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return Draft{}, errors.New("Embedded character card is not valid base64.")
	}
	return ParseJSON([]byte(strings.TrimPrefix(string(data), "\ufeff")))
}

// MarshalJSONV2 writes a V2 card.
func MarshalJSONV2(c Draft) ([]byte, error) {
	examples := make([]string, len(c.ExampleDialogues))
	for i, d := range c.ExampleDialogues {
		examples[i] = "<START>\n" + d
	}
	return jsonx.MarshalIndent(cardV2{specV2, "2.0", cardV2Data{
		Name:               c.Name,
		Description:        c.Description,
		Personality:        c.Personality,
		Scenario:           c.Scenario,
		FirstMessage:       c.FirstMessage,
		ExampleMessages:    strings.Join(examples, "\n"),
		SystemPrompt:       c.SystemPrompt,
		AlternateGreetings: c.AlternateGreetings,
		Tags:               c.Tags,
	}})
}

// EmbedPNG stores a V2 card in a PNG, replacing any card already there.
func EmbedPNG(image []byte, c Draft) ([]byte, error) {
	data, err := MarshalJSONV2(c)
	if err != nil {
		return nil, err
	}
	return png.WriteText(image, pngKeyword, base64.StdEncoding.EncodeToString(data))
}

func splitExamples(s string) []string {
	var out []string
	for _, part := range startMarker.Split(s, -1) {
		if part = jsonx.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func text(fields map[string]any, name string) string {
	s, _ := fields[name].(string)
	return s
}

func texts(fields map[string]any, name string) []string {
	items, _ := fields[name].([]any)
	var out []string
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
