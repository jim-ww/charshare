package social

import (
	"cmp"
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"sync"

	"charshare/core/data"
	"charshare/core/nip19"
	"charshare/core/nostr"
)

const (
	pageSize  = 30 // characters to show at once
	batchSize = 40 // events to ask a relay for at once
	// maxOldestFirst limits how many batches per relay are loaded to find the
	// oldest characters, as relays only return the newest first.
	maxOldestFirst = 50
)

// blocked returns which characters the user doesn't want to see.
func (c *Client) blocked() (func(*data.Character) bool, error) {
	preferences, err := c.Data.Preferences()
	if err != nil {
		return nil, err
	}
	user, err := c.Data.Identity()
	if err != nil {
		return nil, err
	}
	return func(character *data.Character) bool {
		return character.Deleted || Blocked(character, preferences, user.Keyring.PublicKey)
	}, nil
}

// Blocked is whether the user has blocked a character's author or one of its
// tags. That never affects their own characters.
func Blocked(c *data.Character, preferences *data.Preferences, user string) bool {
	return AuthorBlocked(c.Author, preferences, user) || c.Author != user &&
		slices.ContainsFunc(c.Tags, func(tag string) bool { return slices.Contains(preferences.BlockedTags, tag) })
}

// AuthorBlocked is whether the user has blocked someone else.
func AuthorBlocked(author string, preferences *data.Preferences, user string) bool {
	return author != user && slices.Contains(preferences.BlockedAuthors, author)
}

// feed is a list of all published characters, loaded page by page. Relays
// sort by when a character was last changed, so what they return is sorted
// again by when it was first published.
type feed struct {
	mu          sync.Mutex
	oldestFirst bool
	relays      []*feedRelay
	seen        map[string]nostr.Event     // newest version by address
	waiting     map[string]*data.Character // by address, not shown yet
}

// feedRelay is how far a relay's events have been loaded. Relays have
// different ones, so each needs its own position to not skip any.
type feedRelay struct {
	url   string
	until int64 // 0 at first
	done  bool
}

// Page is a part of the feed.
type Page struct {
	Characters []*data.Character `json:"characters"`
	More       bool              `json:"more"`
}

// Browse starts the feed over and returns its first page. Meanwhile it
// reports characters as they arrive, in no order.
func (c *Client) Browse(ctx context.Context, oldestFirst bool, emit func(*data.Character)) (Page, error) {
	relays, err := c.configuredRelays()
	if err != nil {
		return Page{}, err
	}
	f := &feed{oldestFirst: oldestFirst, seen: map[string]nostr.Event{}, waiting: map[string]*data.Character{}}
	for _, url := range c.Pool.Reachable(relays) {
		f.relays = append(f.relays, &feedRelay{url: url})
	}
	page, err := c.nextPage(ctx, f, emit)
	if err == nil {
		c.mu.Lock()
		c.feed = f
		c.mu.Unlock()
	}
	return page, err
}

// BrowseMore returns the next page of the feed that Browse last started.
func (c *Client) BrowseMore(ctx context.Context) (Page, error) {
	c.mu.Lock()
	f := c.feed
	c.mu.Unlock()
	if f == nil {
		return c.Browse(ctx, false, func(*data.Character) {})
	}
	return c.nextPage(ctx, f, func(*data.Character) {})
}

func (c *Client) nextPage(ctx context.Context, f *feed, emit func(*data.Character)) (Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	blocked, err := c.blocked()
	if err != nil {
		return Page{}, err
	}
	for rounds := 0; f.more() && (len(f.waiting) < pageSize || f.oldestFirst && rounds < maxOldestFirst); rounds++ {
		if err := c.loadBatch(ctx, f, blocked, emit); err != nil {
			return Page{}, err
		}
	}
	if f.oldestFirst {
		f.relays = nil // the rest would be in the wrong place
	}
	addresses := make([]string, 0, len(f.waiting))
	for address := range f.waiting {
		addresses = append(addresses, address)
	}
	slices.SortFunc(addresses, func(a, b string) int {
		order := cmp.Compare(f.waiting[b].CreatedAt, f.waiting[a].CreatedAt)
		if f.oldestFirst {
			order = -order
		}
		return cmp.Or(order, cmp.Compare(a, b))
	})
	page := Page{Characters: []*data.Character{}}
	for _, address := range addresses[:min(pageSize, len(addresses))] {
		page.Characters = append(page.Characters, f.waiting[address])
		delete(f.waiting, address)
	}
	page.More = len(f.waiting) > 0 || f.more()
	return page, nil
}

func (f *feed) more() bool {
	return slices.ContainsFunc(f.relays, func(r *feedRelay) bool { return !r.done })
}

// loadBatch gets the next events of every relay. It fails if no relay
// answers.
func (c *Client) loadBatch(ctx context.Context, f *feed, blocked func(*data.Character) bool, emit func(*data.Character)) error {
	var (
		mu       sync.Mutex // protects the feed's maps
		wg       sync.WaitGroup
		failure  error
		answered bool
	)
	for _, r := range f.relays {
		if r.done {
			continue
		}
		wg.Go(func() {
			received, isNew, oldest := 0, false, r.until
			filter := nostr.Filter{Kinds: []uint16{characterKind}, Until: r.until, Limit: batchSize}
			_, err := c.Pool.Query(ctx, []string{r.url}, filter, func(e nostr.Event) {
				received++
				if oldest == 0 || e.CreatedAt < oldest {
					oldest, isNew = e.CreatedAt, true
				}
				mu.Lock()
				defer mu.Unlock()
				address := e.Address()
				old, known := f.seen[address]
				if known && !e.Newer(old) {
					return
				}
				f.seen[address] = e
				if _, waits := f.waiting[address]; known && !waits {
					return // shown already
				}
				delete(f.waiting, address)
				if character := parseCharacter(e); character != nil && !blocked(character) {
					f.waiting[address] = character
					emit(character)
				}
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				r.done, failure = true, err
				return
			}
			answered = true
			switch {
			case isNew:
				// Ask for the same second again, as there may be more in it.
				r.until = oldest
			case received >= batchSize && r.until > 1:
				r.until-- // too many in one second to get them all
			default:
				// Relays may return less than asked for, so only getting
				// nothing new means the end.
				r.done = true
			}
		})
	}
	wg.Wait()
	if !answered {
		return failure
	}
	return nil
}

// queryAll passes events matching any of the filters to event, one at a time.
// They can come more than once.
func (c *Client) queryAll(ctx context.Context, relays []string, filters []nostr.Filter, event func(nostr.Event)) error {
	var mu sync.Mutex
	results := make(chan error, len(filters))
	for _, filter := range filters {
		go func() {
			_, err := c.Pool.Query(ctx, relays, filter, func(e nostr.Event) {
				mu.Lock()
				defer mu.Unlock()
				event(e)
			})
			results <- err
		}()
	}
	var failure error
	for range filters {
		if err := <-results; err != nil {
			failure = err
		}
	}
	return failure
}

// search returns the current version of all characters matching a filter,
// without the ones the user has blocked.
func (c *Client) search(ctx context.Context, relays []string, filters ...nostr.Filter) ([]*data.Character, error) {
	blocked, err := c.blocked()
	if err != nil {
		return nil, err
	}
	for i := range filters {
		filters[i].Kinds = []uint16{characterKind}
	}
	newest := map[string]nostr.Event{}
	if err := c.queryAll(ctx, relays, filters, keepNewest(newest)); err != nil {
		return nil, err
	}
	found := []*data.Character{}
	for _, e := range newest {
		if character := parseCharacter(e); character != nil && !blocked(character) {
			found = append(found, character)
		}
	}
	slices.SortFunc(found, func(a, b *data.Character) int {
		return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return found, nil
}

// Search finds characters by words and tags, all of which must match, and none
// of the tags with "-" before them, which don't find anything alone. Two
// special queries stand alone: "@" with a username or public key finds an
// author's characters, and "fork:" with a character's ID finds its forks.
func (c *Client) Search(ctx context.Context, query string, tags []string) ([]*data.Character, error) {
	query = strings.TrimSpace(query)
	if author, ok := strings.CutPrefix(query, "@"); ok {
		return c.searchAuthor(ctx, author)
	}
	relays, err := c.configuredRelays()
	if err != nil {
		return nil, err
	}
	if id, ok := strings.CutPrefix(query, "fork:"); ok {
		address := characterAddress(id)
		if address == "" {
			return []*data.Character{}, nil
		}
		return c.search(ctx, relays, nostr.Filter{Tags: map[string][]string{"a": {address}}})
	}
	words := strings.Fields(strings.ToLower(query))
	var names []string
	var wantedTags []string
	for _, word := range append(slices.Clone(words), tags...) {
		if _, ok := LeftOut(word); ok {
			continue // relays can't
		}
		wantedTags = append(wantedTags, word, strings.ToLower(word))
		names = append(names, nameWords(word)...)
	}
	if len(wantedTags) == 0 {
		return []*data.Character{}, nil
	}
	for _, tag := range tags {
		words = append(words, strings.Fields(strings.ToLower(tag))...)
	}
	filters := []nostr.Filter{{Tags: map[string][]string{"t": unique(wantedTags)}}}
	if len(names) > 0 {
		filters = append(filters, nostr.Filter{Tags: map[string][]string{"n": unique(names)}})
	}
	found, err := c.search(ctx, relays, filters...)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(found, func(character *data.Character) bool { return !Matches(character, words) }), nil
}

func unique(list []string) []string {
	slices.Sort(list)
	return slices.Compact(list)
}

// Matches is whether every word is a tag of the character or part of its
// name, except for tags to leave out. The web UI filters local characters the
// same way, in search.svelte.ts.
func Matches(c *data.Character, words []string) bool {
	name := strings.ToLower(c.Name)
	return !slices.ContainsFunc(words, func(word string) bool {
		without, leaveOut := LeftOut(word)
		if leaveOut {
			word = without
		}
		tagged := slices.ContainsFunc(c.Tags, func(tag string) bool { return strings.ToLower(tag) == word })
		return tagged == leaveOut && (leaveOut || !strings.Contains(name, word))
	})
}

// LeftOut returns the tag that a word such as "-horror" leaves out of a
// search.
func LeftOut(word string) (tag string, ok bool) {
	tag, ok = strings.CutPrefix(word, "-")
	return tag, ok && tag != ""
}

// FindAuthor returns the public key for a username or public key, or "". It
// prefers public keys, as anyone could claim one as a username.
func (c *Client) FindAuthor(ctx context.Context, author string) (string, error) {
	author = strings.TrimSpace(author)
	if key, err := nip19.DecodePublicKey(author); err == nil {
		return hex.EncodeToString(key[:]), nil
	}
	if key := strings.ToLower(author); nostr.IsPublicKey(key) {
		return key, nil
	}
	return c.FindUsername(ctx, author)
}

func (c *Client) searchAuthor(ctx context.Context, author string) ([]*data.Character, error) {
	pubkey, err := c.FindAuthor(ctx, author)
	if err != nil {
		return nil, err
	}
	if pubkey == "" {
		return []*data.Character{}, nil
	}
	relays, err := c.authorRelays(ctx, pubkey)
	if err != nil {
		return nil, err
	}
	return c.search(ctx, relays, nostr.Filter{Authors: []string{pubkey}})
}
