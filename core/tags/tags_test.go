package tags

import (
	"os"
	"slices"
	"testing"

	"charshare/core/jsonx"
)

func TestPredefined(t *testing.T) {
	seen := map[string]bool{}
	for _, tag := range Predefined() {
		if tag.Name == "" || tag.Type == "" || tag.Name != Normalize(tag.Name) || seen[tag.Name] {
			t.Errorf("invalid or repeated tag %+v", tag)
		}
		seen[tag.Name] = true
	}
}

func TestPick(t *testing.T) {
	got := Pick("Monster Girl, tsundere\n Slice  of Life ,, made-up, tsundere,")
	if want := []string{"monster-girl", "tsundere", "slice-of-life"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The web app splits tags itself, and has to pass this as well (see
// frontend/src/lib/data/tags.ts).
func TestSplit(t *testing.T) {
	file, err := os.ReadFile("testdata/split.json")
	if err != nil {
		t.Fatal(err)
	}
	var tests []struct {
		Text string   `json:"text"`
		Tags []string `json:"tags"`
	}
	if err := jsonx.Unmarshal(file, &tests); err != nil {
		t.Fatal(err)
	}
	for _, test := range tests {
		if got := Split(test.Text); !slices.Equal(got, test.Tags) {
			t.Errorf("%q: got %q, want %q", test.Text, got, test.Tags)
		}
	}
}
