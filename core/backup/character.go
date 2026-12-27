package backup

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"

	"charshare/core/card"
	"charshare/core/data"
	"charshare/core/jsonx"
)

// ParseCharacter reads a single character that was exported by this app, or a
// TavernAI card as JSON or PNG. It's meant to become a new character.
func ParseCharacter(file []byte) (data.CharacterFields, error) {
	if bytes.HasPrefix(file, []byte("\x89PNG")) {
		return fromCard(card.ParsePNG(file))
	}
	var fields map[string]jsontext.Value
	if err := jsonx.Unmarshal(file, &fields); err != nil {
		if text := bytes.TrimSpace(file); !bytes.HasPrefix(text, []byte("{")) && !bytes.HasPrefix(text, []byte("[")) {
			return data.CharacterFields{}, errors.New("This file is neither JSON nor a PNG character card.")
		}
		return data.CharacterFields{}, errors.New("Not valid JSON.")
	}
	for _, name := range []string{"spec", "data", "first_mes", "mes_example", "char_name", "char_persona"} {
		if _, ok := fields[name]; ok {
			return fromCard(card.ParseJSON(file))
		}
	}
	out := data.CharacterFields{CommentsEnabled: true}
	if err := jsonx.Unmarshal(file, &out); err != nil || fields["name"] == nil {
		return data.CharacterFields{}, errors.New("Not a valid character export.")
	}
	c := data.Character{CharacterFields: out}
	c.Normalize()
	return c.CharacterFields, nil
}

func fromCard(c card.Draft, err error) (data.CharacterFields, error) {
	if err != nil {
		return data.CharacterFields{}, err
	}
	return FromCard(c), nil
}

// FromCard returns the character in a card, which has no images.
func FromCard(c card.Draft) data.CharacterFields {
	out := data.Character{CharacterFields: data.CharacterFields{
		Name: c.Name, Description: c.Description, Personality: c.Personality, Scenario: c.Scenario,
		Tags: c.Tags, NSFW: c.NSFW, Language: c.Language, SystemPrompt: c.SystemPrompt, FirstMessage: c.FirstMessage,
		AlternateGreetings: c.AlternateGreetings, ExampleDialogues: c.ExampleDialogues,
		CommentsEnabled: c.CommentsEnabled, SlideshowEnabled: c.SlideshowEnabled,
	}}
	out.Normalize()
	return out.CharacterFields
}
