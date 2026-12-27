package ai

import (
	"context"
	"fmt"
	"strings"

	"charshare/core/jsonx"
	"charshare/core/tags"
)

// Card is what's known about a character that is being written.
type Card struct {
	Name               string   `json:"name"`
	Tags               []string `json:"tags"`
	Description        string   `json:"description"`
	Personality        string   `json:"personality"`
	Scenario           string   `json:"scenario"`
	FirstMessage       string   `json:"first_message"`
	AlternateGreetings []string `json:"alternate_greetings"`
	ExampleDialogues   []string `json:"example_dialogues"`
}

type guideline struct{ label, about, format string }

var guidelines = map[string]guideline{
	"tags": {
		label:  "Tags",
		about:  "Short genre/kink/setting/archetype labels used to categorize and search for this character.",
		format: "Only pick tags from the predefined list given below — never invent a new one, even if nothing fits perfectly. Pick between 3 and 10 tags — accurate to this specific character, not padded with generic or irrelevant ones just to hit a count. Return them comma-separated, exactly as spelled in the list, nothing else.",
	},
	"description": {
		label:  "Description",
		about:  "Who this character is — appearance, background, and notable traits.",
		format: "Plain prose, third person, a short paragraph (roughly 2-5 sentences). No headers, no bullet lists.",
	},
	"personality": {
		label:  "Personality",
		about:  "How they act, speak, and think. Also include physical appearance here, even though that overlaps with the description field — description is never actually sent to the model during chat, so appearance details need to live here to actually reach the model in a conversation.",
		format: "Plain prose, third person, a short paragraph. No headers, no bullet lists.",
	},
	"scenario": {
		label:  "Scenario",
		about:  "The setting or situation the chat starts in.",
		format: "Plain prose, 1-3 sentences, addressed to {{user}} in second person (\"you\").",
	},
	"first_message": {
		label:  "First message",
		about:  "The opening message {{char}} sends to start the conversation, in {{char}}'s own voice.",
		format: "Written as {{char}} speaking directly, first person. Actions/narration may be wrapped in *asterisks*. No surrounding quotation marks. Return only the message itself.",
	},
	"alternate_greetings": {
		label:  "Alternate greeting",
		about:  "A different possible opening message for {{char}} — an alternative tone or starting point to the existing first message/other alternate greetings, not a near-duplicate of them.",
		format: "Same format as the first message: first person, *asterisks* for actions, no surrounding quotes. Return only the message itself.",
	},
	"example_dialogues": {
		label:  "Example dialogue",
		about:  "A short sample exchange demonstrating how {{char}} talks and reacts — a style reference for the model, never shown to the end user directly.",
		format: "Must use exactly this line format, nothing else:\n{{user}}: <a short in-character user line>\n{{char}}: <{{char}}'s in-character reply>\nOptionally add more turns the same way. Return only those lines.",
	},
}

const dialogueSeparator = "\n---\n"

func bullets(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return "- " + strings.Join(items, "\n- ")
}

// known lists the other fields, so that the new text fits them.
func (c Card) known(except string) string {
	var lines []string
	add := func(field, label, separator, value string) {
		if field != except && value != "" {
			lines = append(lines, label+":"+separator+value)
		}
	}
	add("name", "Name", " ", c.Name)
	add("tags", "Tags", " ", strings.Join(c.Tags, ", "))
	add("description", "Description", " ", c.Description)
	add("personality", "Personality", " ", c.Personality)
	add("scenario", "Scenario", " ", c.Scenario)
	add("first_message", "First message", " ", c.FirstMessage)
	add("alternate_greetings", "Alternate greetings", "\n", bullets(c.AlternateGreetings))
	add("example_dialogues", "Example dialogues", "\n", strings.Join(c.ExampleDialogues, dialogueSeparator))
	return strings.Join(lines, "\n")
}

// current describes what the field holds already. Tags, greetings and dialogues
// are added to, other fields replaced.
func (c Card) current(field string) string {
	intro, value := "", ""
	switch field {
	case "tags":
		intro, value = "Tags already chosen (these will stay; only ADD tags not already in this list, don't repeat them): ", strings.Join(c.Tags, ", ")
	case "alternate_greetings":
		intro, value = "Alternate greetings that already exist (write a NEW one distinct from all of these, don't repeat them):\n", bullets(c.AlternateGreetings)
	case "example_dialogues":
		intro, value = "Example dialogues that already exist (write a NEW one distinct from all of these, don't repeat them):\n", strings.Join(c.ExampleDialogues, dialogueSeparator)
	default:
		intro = "This field's current content (you're regenerating it — revise/extend it or replace it as the instructions call for, but stay consistent with anything it establishes unless told otherwise): "
		value = map[string]string{
			"description": c.Description, "personality": c.Personality, "scenario": c.Scenario, "first_message": c.FirstMessage,
		}[field]
	}
	if value == "" {
		return ""
	}
	return intro + value
}

func fieldPrompt(field string, card Card, instructions string) ([]Message, error) {
	g, ok := guidelines[field]
	if !ok {
		return nil, fmt.Errorf("can't generate field %q", field)
	}
	parts := []string{
		fmt.Sprintf("You are helping write a character card for an AI roleplay app. Generate the %q field.", g.label),
		"What this field is: " + g.about,
		"Format requirements: " + g.format,
	}
	if field == "tags" {
		var names []string
		for _, tag := range tags.Predefined() {
			names = append(names, tag.Name)
		}
		parts = append(parts, "The only tags you may pick from: "+strings.Join(names, ", "))
	}
	if known := card.known(field); known != "" {
		parts = append(parts, "Everything already known about this character (for context/consistency):\n"+known)
	}
	parts = append(parts, card.current(field))
	if instructions = jsonx.TrimSpace(instructions); instructions != "" {
		parts = append(parts, "Additional instructions from the user: "+instructions)
	}
	parts = append(parts, "Return ONLY the generated field content — no preamble, no explanation, no surrounding quotes or labels.")
	return []Message{{"system", joinSections(parts...)}, {"user", "Write the " + g.label + "."}}, nil
}

// Field writes one field of a character. For tags it returns existing ones,
// separated by commas.
func (a *AI) Field(ctx context.Context, field string, card Card, instructions string) (string, error) {
	messages, err := fieldPrompt(field, card, instructions)
	if err != nil {
		return "", err
	}
	text, err := a.completeQuietly(ctx, messages)
	if err != nil {
		return "", err
	}
	if field == "tags" {
		return strings.Join(tags.Pick(text), ","), nil
	}
	return jsonx.TrimSpace(text), nil
}
