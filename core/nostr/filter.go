package nostr

import (
	"slices"

	"charshare/core/jsonx"
)

// Filter selects events (NIP-01). Nil lists are absent, while empty lists
// match nothing.
type Filter struct {
	IDs     []string
	Authors []string
	Kinds   []uint16
	Tags    map[string][]string // by single-letter name, without the #
	Since   int64               // 0 if absent
	Until   int64               // 0 if absent
	Limit   int                 // 0 if absent
}

func (f Filter) MarshalJSON() ([]byte, error) {
	fields := map[string]any{}
	if f.IDs != nil {
		fields["ids"] = f.IDs
	}
	if f.Authors != nil {
		fields["authors"] = f.Authors
	}
	if f.Kinds != nil {
		fields["kinds"] = f.Kinds
	}
	for name, values := range f.Tags {
		if values != nil {
			fields["#"+name] = values
		}
	}
	if f.Since != 0 {
		fields["since"] = f.Since
	}
	if f.Until != 0 {
		fields["until"] = f.Until
	}
	if f.Limit != 0 {
		fields["limit"] = f.Limit
	}
	return jsonx.Marshal(fields)
}

// Impossible reports whether an empty list keeps the filter from ever
// matching. Such filters should not be sent.
func (f Filter) Impossible() bool {
	empty := f.IDs != nil && len(f.IDs) == 0 || f.Authors != nil && len(f.Authors) == 0 || f.Kinds != nil && len(f.Kinds) == 0
	for _, values := range f.Tags {
		empty = empty || values != nil && len(values) == 0
	}
	return empty
}

// Matches checks an event, since relays can't be trusted to. Limit is ignored.
func (f Filter) Matches(e Event) bool {
	if f.IDs != nil && !slices.Contains(f.IDs, e.ID) ||
		f.Authors != nil && !slices.Contains(f.Authors, e.PubKey) ||
		f.Kinds != nil && !slices.Contains(f.Kinds, e.Kind) ||
		f.Since != 0 && e.CreatedAt < f.Since ||
		f.Until != 0 && e.CreatedAt > f.Until {
		return false
	}
	for name, values := range f.Tags {
		if values != nil && !slices.ContainsFunc(e.Tags, func(tag Tag) bool {
			return len(tag) >= 2 && tag[0] == name && slices.Contains(values, tag[1])
		}) {
			return false
		}
	}
	return true
}
