package tui

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/social"
	"charshare/tui/ui"
)

var itoa = strconv.Itoa

// browser is the page with all characters. It stays as it is while other
// pages are shown.
type browser struct {
	app   *App
	query string // also in the navigation bar
	tags  []string
	shown route // that query and tags are from

	found       []*data.Character // by the last search
	foundQuery  string            // of it, or "" if there wasn't one
	foundAlone  bool              // it was for an author or forks
	searching   bool
	latest      int // search
	network     []*data.Character
	loaded      bool // network, at least once
	loading     bool
	loadingMore bool
	more        bool
	failure     string
	stop        context.CancelFunc // of loading
	feed        int                // how often it was started over

	picker      tagPicker
	filter      string
	subscribed  bool
	showHidden  bool
	hideForks   bool
	oldestFirst bool

	slideCard  string // that the keyboard is on
	slideStart time.Time
}

func (b *browser) leave() {}

func (b *browser) show(r route) {
	b.app.loadFollowed()
	if b.loaded && b.shown == r {
		return
	}
	if b.shown != r {
		b.app.ScrollToStart("characters")
	}
	b.shown, b.query, b.tags = r, r.query, nil
	if r.tags != "" {
		b.tags = strings.Split(r.tags, ",")
	}
	if b.search(); !b.loaded {
		b.load()
	}
}

// alone is whether a query can't be combined with others.
func alone(query string) bool {
	return strings.HasPrefix(query, "@") || strings.HasPrefix(query, "fork:")
}

func (b *browser) search() {
	a := b.app
	b.latest++
	search, query, tags := b.latest, strings.TrimSpace(b.query), slices.Clone(b.tags)
	b.failure = ""
	if alone(query) {
		tags = nil
	}
	wanted := strings.TrimSpace(strings.Join(append(slices.Clone(tags), query), " "))
	if wanted == "" {
		b.found, b.foundQuery, b.searching = nil, "", false
		b.load()
		return
	}
	b.searching = true
	fetched(a, func(ctx context.Context) ([]*data.Character, error) { return a.Social.Search(ctx, query, tags) }, func(found []*data.Character, err error) {
		if search != b.latest {
			return
		}
		b.searching, b.found, b.foundQuery, b.foundAlone = false, found, wanted, alone(query)
		if err != nil {
			b.failure = err.Error()
		}
	})
}

func (b *browser) sort(characters []*data.Character) {
	slices.SortStableFunc(characters, func(x, y *data.Character) int {
		if b.oldestFirst {
			return cmp.Compare(x.CreatedAt, y.CreatedAt)
		}
		return cmp.Compare(y.CreatedAt, x.CreatedAt)
	})
}

// load starts the list of all published characters over, and shows them as
// they arrive.
func (b *browser) load() {
	a := b.app
	if b.stop != nil {
		b.stop()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	b.feed++
	b.stop, b.loaded, b.loading, b.failure = cancel, true, true, ""
	arrived, oldestFirst := map[string]*data.Character{}, b.oldestFirst
	go func() {
		page, err := a.Social.Browse(ctx, oldestFirst, func(c *data.Character) {
			a.Do(func() {
				if ctx.Err() != nil {
					return
				}
				arrived[c.ID] = c
				b.network = b.network[:0:0]
				for _, c := range arrived {
					b.network = append(b.network, c)
				}
				slices.SortFunc(b.network, func(x, y *data.Character) int { return strings.Compare(x.ID, y.ID) })
				b.sort(b.network)
			})
		})
		a.Do(func() {
			if ctx.Err() != nil {
				return
			}
			if b.loading = false; err != nil {
				b.failure = err.Error()
				return
			}
			b.network, b.more = page.Characters, page.More
		})
	}()
}

func (b *browser) loadMore() {
	a, feed := b.app, b.feed
	b.loadingMore = true
	fetched(a, a.Social.BrowseMore, func(page social.Page, err error) {
		if b.loadingMore = false; err != nil {
			a.notifyError(err)
		} else if feed == b.feed {
			b.network, b.more = append(b.network, page.Characters...), page.More
		}
	})
}

func (b *browser) toggleTag(tag string) {
	b.tags = toggle(b.tags, tag)
	r := route{page: "characters", query: b.query, tags: strings.Join(b.tags, ",")}
	b.shown = r
	b.app.history[b.app.at] = r
	b.search()
}

func (b *browser) results() []*data.Character {
	a, query := b.app, strings.TrimSpace(b.query)
	isAlone := alone(query)
	var list []*data.Character
	known := map[string]bool{}
	add := func(c *data.Character) {
		if c != nil && !known[c.ID] {
			known[c.ID] = true
			list = append(list, c)
		}
	}
	if !isAlone {
		words := append(slices.Clone(b.tags), strings.Fields(strings.ToLower(query))...)
		match := func(c *data.Character) {
			if c != nil && social.Matches(c, words) {
				add(c)
			}
		}
		for _, saved := range a.saved {
			if own := a.ownCharacter(saved.Character.ID); own == nil || own.Character == nil {
				match(saved.Character)
			}
		}
		for _, own := range a.own {
			match(own.Character)
		}
		for _, c := range b.network {
			match(c)
		}
	}
	if b.foundQuery != "" && b.foundAlone == isAlone {
		for _, c := range b.found {
			add(c)
		}
	}
	if !isAlone {
		b.sort(list)
	}
	me := a.pubkey()
	return slices.DeleteFunc(list, func(c *data.Character) bool {
		saved := func() bool { return a.savedCharacter(c.ID) != nil }
		switch b.filter {
		case "mine":
			if c.Author != me {
				return true
			}
		case "published":
			if c.Author != me || a.isLocalOnly(c.ID) {
				return true
			}
		case "saved":
			if !saved() {
				return true
			}
		case "network":
			if c.Author == me || saved() {
				return true
			}
		}
		return !b.showHidden && slices.Contains(a.preferences.HiddenCharacterIDs, c.ID) ||
			!a.preferences.ShowNSFW && c.NSFW ||
			b.hideForks && c.ForkedFrom != "" ||
			b.subscribed && !a.followed[c.Author]
	})
}

func (b *browser) draw(r ui.Rect) {
	a := b.app
	a.Scroll("characters", r, false, func(c *ui.Column) {
		c.X, c.W = c.X+1, c.W-2
		full := *c
		width := min(c.W, 110)
		c.X, c.W = c.X+(c.W-width)/2, width
		b.picker.draw(c, "characters/tags", b.tags, b.toggleTag)
		c.Gap(1)
		b.drawFilters(c)
		c.Gap(1)
		c.X, c.W = full.X, full.W

		results := b.results()
		everywhere := b.filter == "" || b.filter == "network"
		switch {
		case len(results) > 0:
			b.drawCards(c, results)
			if b.foundQuery == "" && b.more {
				label := m("char_list_load_more")
				look := ui.Plain
				if b.loadingMore {
					label, look = m("char_list_loading"), ui.Disabled
				}
				w := ui.ButtonWidth(label)
				if a.Button("characters/more", ui.Rect{X: c.X + (c.W-w)/2, Y: c.Y, W: w, H: 1}, label, look) {
					b.loadMore()
				}
				c.Gap(1)
			}
		case everywhere && (b.loading || b.searching):
			a.Spinner(c.X, c.Y)
			a.Print(c.X+2, c.Y, m("char_list_loading"), ui.Style{Color: a.Theme.Faint()})
			c.Gap(1)
		case everywhere && a.policy.Allow(network.Read) != nil:
			c.Faint(m("tui_characters_offline"))
			c.Gap(1)
			if c.Flow().Button("characters/network", m("tui_network_settings"), ui.Plain) {
				a.openSettings("network")
			}
		case everywhere && len(a.preferences.Relays) == 0:
			c.Faint(m("char_list_offline"))
		case b.filter != "mine" && b.failure != "":
			c.Faint(m("error_generic", "message", b.failure))
		case b.filter == "mine" && strings.TrimSpace(b.query) == "":
			c.Faint(m("char_list_empty_mine"))
		default:
			c.Faint(m("char_list_empty_all"))
		}
		c.Gap(1)
	})
}

func (b *browser) drawFilters(c *ui.Column) {
	a := b.app
	flow := c.Flow()
	flow.Space = 0
	option := func(id, label, tip string, selected bool) bool {
		mark, look := "○ ", ui.Ghost
		if selected {
			mark, look = "● ", ui.Selected
		}
		pressed := flow.Button("characters/"+id, mark+label, look)
		a.Explain("characters/"+id, tip)
		return pressed
	}
	if option("global", m("char_list_scope_global"), m("char_list_scope_global_tooltip"), !b.subscribed) {
		b.subscribed = false
	}
	if option("subscribed", m("char_list_scope_subscribed"), m("char_list_scope_subscribed_tooltip"), b.subscribed) {
		b.subscribed = true
	}
	flow.End()
	for _, f := range []struct{ filter, text string }{
		{"", "filter_all"}, {"mine", "mine_only"}, {"published", "filter_published"}, {"saved", "saved_only"}, {"network", "filter_network"},
	} {
		if option("filter/"+f.filter, m("char_list_"+f.text), m("char_list_"+f.text+"_tooltip"), b.filter == f.filter) {
			b.filter = f.filter
		}
	}
	flow.End()
	check := func(id, label string, on bool) bool {
		mark, look := "[ ] ", ui.Ghost
		if on {
			mark, look = "[✓] ", ui.Selected
		}
		return flow.Button("characters/"+id, mark+label, look)
	}
	if check("hidden", m("char_list_show_hidden"), b.showHidden) {
		b.showHidden = !b.showHidden
	}
	if check("nsfw", m("char_list_show_nsfw"), a.preferences.ShowNSFW) {
		a.set("showNsfw", !a.preferences.ShowNSFW)
	}
	if check("forks", m("char_list_hide_forks"), b.hideForks) {
		b.hideForks = !b.hideForks
	}
	if b.foundQuery == "" {
		options, selected := []string{m("char_list_sort_newest"), m("char_list_sort_oldest")}, 0
		if b.oldestFirst {
			selected = 1
		}
		a.Select("characters/sort", flow.Next(ui.SelectWidth(options), 1), options, selected, func(i int) {
			if oldest := i == 1; oldest != b.oldestFirst {
				b.oldestFirst = oldest
				b.load()
			}
		})
	}
	flow.End()
}

const (
	cardWidth   = 26
	slideTime   = 1800 * time.Millisecond
	cardDetails = 6 // rows with text
)

func (b *browser) drawCards(c *ui.Column, characters []*data.Character) {
	a := b.app
	columns := min(max((c.W+2)/(cardWidth+2), 1), 8)
	width := min((c.W+2)/columns-2, 36)
	left := c.X + (c.W-columns*(width+2)+2)/2
	image := int(float64(width-2) / a.CellRatio())
	height := image + cardDetails + 1
	for i, character := range characters {
		b.drawCard(ui.Rect{X: left + i%columns*(width+2), Y: c.Y, W: width, H: height}, image, character)
		if i%columns == columns-1 || i == len(characters)-1 {
			c.Gap(height + 1)
		}
	}
}

func (b *browser) drawCard(r ui.Rect, imageHeight int, c *data.Character) {
	a, t, id := b.app, b.app.Theme, "characters/card/"+c.ID
	mine := c.Author == a.pubkey()
	hidden := slices.Contains(a.preferences.HiddenCharacterIDs, c.ID)
	// These are above the card's own area, so that they get clicks first.
	if !mine && !a.isOwn(c.ID) {
		label, tip := "☆", m("char_card_save")
		if a.savedCharacter(c.ID) != nil {
			label, tip = "★", m("char_card_unsave")
		}
		defer a.cardButton(id+"/save", ui.Rect{X: r.X, Y: r.Y, W: 3, H: 1}, label, tip, func() { a.toggleSaved(c) })()
	}
	x := r.X + r.W - 3
	if !mine {
		tip := m("char_card_block_author")
		label := "⊘"
		if slices.Contains(a.preferences.BlockedAuthors, c.Author) {
			label, tip = "↺", m("char_card_unblock_author")
		}
		defer a.cardButton(id+"/block", ui.Rect{X: x, Y: r.Y, W: 3, H: 1}, label, tip, func() { a.toggleBlocked(c.Author) })()
		x -= 3
	}
	label, tip := "◉", m("char_card_hide")
	if hidden {
		label, tip = "◌", m("char_card_unhide")
	}
	defer a.cardButton(id+"/hide", ui.Rect{X: x, Y: r.Y, W: 3, H: 1}, label, tip, func() { a.toggleHidden(c.ID) })()

	body := ui.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: r.H - 1}
	focused, pressed := a.Pressable(id, body)
	if pressed {
		if a.character(c.ID) == nil {
			a.cache[c.ID] = c
		}
		a.visit(route{page: "character", id: c.ID})
	}
	if !a.Visible(r, r.H) {
		return
	}
	background := t.Base200
	if focused {
		background = t.Base300
	}
	a.Fill(r, background)
	if focused {
		for y := range r.H {
			a.Print(r.X, r.Y+y, "▎", ui.Style{Color: t.Primary})
		}
	}

	picture := ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: imageHeight}
	cover := b.cover(c, focused)
	switch {
	case cover == nil:
		a.Fill(picture, t.Base300)
		a.Print(picture.X+picture.W/2, picture.Y+picture.H/2, initial(c.Name), ui.Style{Color: t.Faint(), Bold: true})
	case cover.Type == "video":
		a.Fill(picture, t.Base300)
		a.Print(picture.X+picture.W/2, picture.Y+picture.H/2, "▶", ui.Style{Color: t.Faint()})
	default:
		p := a.pictures.get(cover.URL)
		a.Image(picture, p.Picture, true, t.Base300)
		if p.err != nil {
			a.Print(picture.X+picture.W/2, picture.Y+picture.H/2, "⚠", ui.Style{Color: t.Faint()})
		}
	}

	normal, faint := ui.Style{Color: t.BaseContent}, ui.Style{Color: t.Faint()}
	if !mine && c.Deleted || hidden {
		normal = faint
	}
	center := func(y int, text string, s ui.Style) {
		text = ui.Truncate(ui.OneLine(text), r.W-2)
		a.Print(r.X+(r.W-ui.Width(text))/2, y, text, s)
	}
	y := picture.Y + picture.H
	name := normal
	name.Bold, name.Strike = true, !mine && c.Deleted
	center(y, c.Name, name)
	center(y+1, strings.Join(a.badges(c), " · "), ui.Style{Color: t.Accent.Mix(t.BaseContent, 0.4)})
	lines := ui.Wrap([]ui.Span{{Text: ui.OneLine(c.Description), Style: normal}}, r.W-2)
	for i, line := range lines[:min(len(lines), 2)] {
		text := ""
		for _, span := range line {
			text += span.Text
		}
		if i == 1 && len(lines) > 2 {
			text += "…"
		}
		center(y+2+i, text, normal)
	}
	center(y+4, strings.Join(c.Tags, ", "), faint)
}

// cardButton returns a function to draw it, for after what is below.
func (a *App) cardButton(id string, r ui.Rect, label, tip string, do func()) func() {
	return func() {
		if a.Button(id, r, label, ui.Ghost) {
			do()
		}
		a.Explain(id, tip)
	}
}

func (a *App) badges(c *data.Character) []string {
	out := []string{m("char_card_from_network")}
	if c.Author == a.pubkey() {
		out[0] = m("char_card_published")
		if a.isLocalOnly(c.ID) || c.Deleted {
			out[0] = m("char_card_local_only")
		}
	}
	if c.NSFW {
		out = append(out, m("char_card_nsfw_badge"))
	}
	if c.ForkedFrom != "" {
		out = append(out, m("char_card_fork_badge"))
	}
	if n := a.tokensOf(c).Total; n > 0 {
		out = append(out, m("char_card_tokens_badge", "count", formatTokens(n)))
	}
	return out
}

// cover returns the image of a card. While the keyboard is on it, it may
// change with time.
func (b *browser) cover(c *data.Character, focused bool) *data.Media {
	var media []data.Media
	for _, m := range c.Media {
		if strings.TrimSpace(m.URL) != "" {
			media = append(media, m)
		}
	}
	if len(media) == 0 {
		return nil
	}
	if !focused || !c.SlideshowEnabled || len(media) < 2 || b.app.preferences.DisableSlideshows {
		return &media[0]
	}
	if b.slideCard != c.ID {
		b.slideCard, b.slideStart = c.ID, time.Now()
	}
	b.app.Animate()
	return &media[int(time.Since(b.slideStart)/slideTime)%len(media)]
}
