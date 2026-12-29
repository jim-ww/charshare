// Package tags lists the tags offered for characters.
package tags

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"

	"charshare/core/jsonx"
)

type Tag struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"` // only if the name isn't clear
}

//go:embed tags.json
var list []byte

// Predefined returns the suggested tags, roughly by popularity.
func Predefined() []Tag {
	var tags []Tag
	if err := jsonx.Unmarshal(list, &tags); err != nil {
		panic(err)
	}
	return tags
}

var spaces = regexp.MustCompile(`\s+`)

// Normalize writes a tag the way all tags are written: lowercase, with hyphens
// for spaces.
func Normalize(name string) string {
	return spaces.ReplaceAllString(strings.ToLower(jsonx.TrimSpace(name)), "-")
}

// Split returns the normalized tags in text separated by commas or lines,
// each once.
func Split(text string) []string {
	names := []string{}
	for name := range strings.FieldsFuncSeq(text, func(r rune) bool { return r == ',' || r == '\n' }) {
		if name = Normalize(name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// Pick returns the predefined tags found in text separated by commas or lines.
func Pick(text string) []string {
	predefined := Predefined()
	return slices.DeleteFunc(Split(text), func(name string) bool {
		return !slices.ContainsFunc(predefined, func(t Tag) bool { return t.Name == name })
	})
}
