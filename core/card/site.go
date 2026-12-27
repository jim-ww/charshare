package card

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// SiteChat is what a chat site sends to an AI server for a reply.
type SiteChat struct {
	Card    Draft         `json:"card"`
	History []SiteMessage `json:"history"`
}

type SiteMessage struct {
	Role    string `json:"role"` // user or character
	Content string `json:"content"`
}

var (
	ErrNoSiteChat = errors.New("This request has no chat in it.")

	personaTag   = regexp.MustCompile(`(?i)'s Persona>`)
	scenarioTag  = regexp.MustCompile(`(?is)<Scenario>(.*?)</Scenario>`)
	dialogsTag   = regexp.MustCompile(`(?is)<example_dialogs>(.*?)</example_dialogs>`)
	emptyLines   = regexp.MustCompile(`\n{2,}`)
	speakerStart = regexp.MustCompile(`^([A-Za-z][\w' -]{0,30}):\s`)
)

// ParseSiteChat reads a chat completion request. The system message has the
// character in tags, laid out as JanitorAI does it. The first reply is the
// greeting.
func ParseSiteChat(body []byte) (SiteChat, error) {
	var request struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &request); err != nil || request.Messages == nil {
		return SiteChat{}, ErrNoSiteChat
	}
	var system, greeting string
	history := []SiteMessage{}
	for _, m := range request.Messages {
		content := strings.TrimSpace(siteText(m.Content))
		// Some sites write roles differently from one message to the next.
		switch role := strings.ToLower(m.Role); role {
		case "system":
			if system == "" {
				system = content
			}
		case "user":
			history = append(history, SiteMessage{"user", content})
		default:
			if greeting == "" && role == "assistant" {
				greeting = content
			}
			history = append(history, SiteMessage{"character", content})
		}
	}

	// The user's name is in place of {{user}} everywhere.
	placeholder := func(text string) string { return text }
	if name := siteUser(history); name != "" {
		whole := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
		placeholder = func(text string) string { return whole.ReplaceAllLiteralString(text, "{{user}}") }
		for i, m := range history {
			if rest, ok := strings.CutPrefix(m.Content, name+":"); ok && m.Role == "user" {
				history[i].Content = strings.TrimSpace(rest)
			}
		}
	}
	for i := range history {
		history[i].Content = placeholder(history[i].Content)
	}

	draft := Draft{Tags: []string{}, AlternateGreetings: []string{}, ExampleDialogues: []string{}, CommentsEnabled: true}
	name, personality := sitePersona(system)
	draft.Name, draft.Personality = name, placeholder(personality)
	draft.Scenario = placeholder(siteTag(scenarioTag, system))
	draft.FirstMessage = placeholder(greeting)
	for _, dialogue := range emptyLines.Split(siteTag(dialogsTag, system), -1) {
		if dialogue = strings.TrimSpace(dialogue); dialogue != "" {
			draft.ExampleDialogues = append(draft.ExampleDialogues, placeholder(dialogue))
		}
	}
	return SiteChat{draft, history}, nil
}

// siteText returns the text of a message, which may come in parts.
func siteText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	json.Unmarshal(content, &parts)
	var all []string
	for _, part := range parts {
		all = append(all, part.Text)
	}
	return strings.Join(all, "\n")
}

func siteTag(tag *regexp.Regexp, text string) string {
	if match := tag.FindStringSubmatch(text); match != nil {
		return strings.TrimSpace(match[1])
	}
	return ""
}

// sitePersona finds the tag that is named after the character, such as
// <Aria's Persona>.
func sitePersona(text string) (name, personality string) {
	for _, end := range personaTag.FindAllStringIndex(text, -1) {
		line := text[strings.LastIndexByte(text[:end[0]], '\n')+1 : end[0]]
		for start := strings.IndexByte(line, '<'); start >= 0; {
			name = line[start+1:]
			rest := text[end[1]:]
			closing := regexp.MustCompile(`(?i)</` + regexp.QuoteMeta(name) + `'s Persona>`)
			if at := closing.FindStringIndex(rest); name != "" && at != nil {
				return strings.TrimSpace(name), strings.TrimSpace(rest[:at[0]])
			}
			next := strings.IndexByte(line[start+1:], '<')
			if next < 0 {
				break
			}
			start += next + 1
		}
	}
	return "", ""
}

// siteUser finds the user's name, which starts their messages.
func siteUser(history []SiteMessage) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role != "user" {
			continue
		}
		if match := speakerStart.FindStringSubmatch(history[i].Content + " "); match != nil {
			return strings.TrimSpace(match[1])
		}
	}
	return ""
}
