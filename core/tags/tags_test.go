package tags

import (
	"slices"
	"testing"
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

func TestSplit(t *testing.T) {
	got := Split("botanist, Mystery ,cozy,, slice of life\nCozy, ")
	if want := []string{"botanist", "mystery", "cozy", "slice-of-life"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
