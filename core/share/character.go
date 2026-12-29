package share

import (
	"net/url"
	"regexp"

	"charshare/core/data"
)

// CharacterLink returns the address of a published character's page in the web
// app at base.
func CharacterLink(base, id string) string { return base + "/characters/" + url.PathEscape(id) }

var characterPath = regexp.MustCompile(`/characters/([^/?#\s]+)`)

// CharacterID returns the ID in a link to a character's page on any copy of
// the web app, or an ID by itself. It's "" for anything else.
func CharacterID(text string) string {
	if match := characterPath.FindStringSubmatch(text); match != nil {
		text = match[1]
	}
	id, err := url.PathUnescape(text)
	if _, name := data.SplitCharacterID(id); err != nil || name == "" {
		return ""
	}
	return id
}
