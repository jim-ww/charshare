package tokens

import (
	"strings"
	"testing"
)

// The counts are from OpenAI's own encoder.
func TestCount(t *testing.T) {
	for text, want := range map[string]int{
		"":      0,
		"Hello": 1,
		"The quick brown fox jumps over the lazy dog.": 10,
		"She's sure they'LL say it's 1234567!":         14,
		"  indented\n\n\n  text  \r\n":                 7,
		"*glances up* {{user}}: \"Hi…\"":               12,
		"こんにちは世界、今日はいい天気ですね":                           15,
		"Привет, как у тебя дела?":                     12,
		"👨‍👩‍👧 👋🏽 🇯🇵":                                  24,
		"some <|endoftext|> text":                      8,
		"مرحبا بالعالم ²½Ⅷ":                            15,
		"a b　c":                                        5,
	} {
		for range 2 { // the second time it may be remembered
			if got := Count(text); got != want {
				t.Errorf("Count(%.40q) = %d, want %d", text, got, want)
			}
		}
	}
}

func TestCountLongRuns(t *testing.T) {
	// Merging one pair at a time from the start would take minutes.
	if n := Count(strings.Repeat("ab", 200_000)); n == 0 {
		t.Error("no tokens")
	}
}

func TestTrimStart(t *testing.T) {
	text := "The quick brown fox jumps over the lazy dog."
	for n, want := range map[int]string{-1: text, 0: text, 4: " jumps over the lazy dog.", 1000: ""} {
		if got := TrimStart(text, n); got != want {
			t.Errorf("TrimStart(%d) = %q, want %q", n, got, want)
		}
	}
	for n := range 12 {
		if got := TrimStart("👨‍👩‍👧 こんにちは世界", n); !strings.HasSuffix("👨‍👩‍👧 こんにちは世界", got) || strings.ContainsRune(got, '�') {
			t.Errorf("TrimStart(%d) = %q", n, got)
		}
	}
}

func FuzzCount(f *testing.F) {
	f.Add("Hello, it's 12345 \r\n\r\n  *waves* 👋")
	f.Add("\xff\xfe ")
	f.Fuzz(func(t *testing.T, text string) {
		n := Count(text)
		if n > len(text) || n == 0 && text != "" || TrimStart(text, n) != "" {
			t.Errorf("Count(%q) = %d", text, n)
		}
	})
}
