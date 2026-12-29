package ai

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// unfinished is a reply to continue. As it may end within a word, and models
// neither know that nor write the space before the next word, they get it
// without the last one and write that again.
type unfinished struct {
	whole string
	kept  string // what the model gets
	space string // after that
}

// spaced is whether a letter is of a script with spaces between words.
func spaced(r rune) bool {
	return unicode.IsLetter(r) && !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

func unfinish(text string) unfinished {
	u := unfinished{whole: text, kept: text}
	if last, _ := utf8.DecodeLastRuneInString(text); spaced(last) {
		at := strings.LastIndexFunc(text, func(r rune) bool { return !spaced(r) && r != '\'' && r != '’' && r != '-' })
		if at < 0 {
			return u
		}
		if before, _ := utf8.DecodeRuneInString(text[at:]); !unicode.IsSpace(before) {
			return u
		}
		_, size := utf8.DecodeRuneInString(text[at:])
		u.kept = text[:at+size]
	}
	kept := strings.TrimRightFunc(u.kept, unicode.IsSpace)
	if kept == "" {
		return unfinished{whole: text, kept: text}
	}
	u.kept, u.space = kept, u.kept[len(kept):]
	return u
}

// with returns the reply with what the model has added.
func (u unfinished) with(added string) string {
	first, _ := utf8.DecodeRuneInString(added)
	switch last, _ := utf8.DecodeLastRuneInString(u.kept); {
	case strings.TrimSpace(added) == "":
		return u.whole
	case unicode.IsSpace(first), strings.ContainsRune(",.;:!?…)]}”»", first), first == '"' && strings.Count(u.kept, `"`)%2 == 1:
		return u.kept + added
	case u.space == "" && (spaced(first) || strings.ContainsRune("\"“*", first)) &&
		(strings.ContainsRune(".!?…”", last) || strings.ContainsRune("\"*", last) && strings.Count(u.kept, string(last))%2 == 0):
		return u.kept + " " + added // the next sentence
	}
	return u.kept + u.space + added
}
