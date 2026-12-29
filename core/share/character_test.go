package share

import (
	"strings"
	"testing"
)

func TestCharacterLink(t *testing.T) {
	key := strings.Repeat("ab", 32)
	for _, id := range []string{key + ":0b0e7a4e-1111-4222-8333-444455556666", key + ":a name/with?odd#parts"} {
		if got := CharacterID(CharacterLink("https://example.com/app", id)); got != id {
			t.Errorf("got %q, want %q", got, id)
		}
	}
	id := key + ":x"
	for text, want := range map[string]string{
		"http://localhost:5173/characters/" + id + "?a=b#c": id, "https://example.com/app/characters/" + key + "%3Ax/": id, id: id,
		"https://example.com/characters": "", "https://example.com/characters/new": "", "fork:" + id: "", "@" + key: "", key: "", "": "", "elf": "",
	} {
		if got := CharacterID(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}
