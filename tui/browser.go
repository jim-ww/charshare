package tui

import (
	"cmp"
	"context"
	"maps"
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
	foundAuthor string            // that it was for, if any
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
	without     []string           // authors and tags that were blocked for network or found

	selected    string // ID of the character that keys are about
	at          int    // where that is in the results
	selectedFor string // what was searched for then
	picking     bool   // tags
	picker      tagPicker
	filter      string
	subscribed  bool
	showHidden  bool
	hideForks   bool
	oldestFirst bool

	unnamed map[string]bool // authors whose names were asked for
	naming  []string        // authors to ask for after drawing

	list       []*data.Character // the last results, and what they are from
	listed     listed
	listedFrom []*data.Character
	listedOwn  []*data.OwnCharacter
	unused     []*data.Character // space for the next listedFrom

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

// wanted is everything to search for, or "".
func (b *browser) wanted() string {
	query := strings.TrimSpace(b.query)
	if alone(query) {
		return query
	}
	words := append(slices.Clone(b.tags), strings.Fields(query)...)
	if !slices.ContainsFunc(words, func(word string) bool { _, out := social.LeftOut(word); return !out }) {
		return "" // it's the list of all without some
	}
	return strings.Join(words, " ")
}

// nextTag looks for a tag, leaves it out, or stops doing that.
func nextTag(tags []string, tag string) []string {
	at := slices.Index(tags, tag)
	switch {
	case at >= 0:
		tags = slices.Clone(tags)
		tags[at] = "-" + tag
		return tags
	case slices.Contains(tags, "-"+tag):
		return toggle(tags, "-"+tag)
	}
	return toggle(tags, tag)
}

func (b *browser) search() {
	a := b.app
	b.latest++
	b.at = 0
	search, query, tags := b.latest, strings.TrimSpace(b.query), slices.Clone(b.tags)
	b.failure = ""
	if alone(query) {
		tags = nil
	}
	wanted := b.wanted()
	if wanted == "" {
		b.found, b.foundQuery, b.foundAuthor, b.searching = nil, "", "", false
		b.load()
		return
	}
	b.searching = true
	b.without = append(b.without, b.app.blocked()...)
	author := ""
	fetched(a, func(ctx context.Context) (found []*data.Character, err error) {
		if name, ok := strings.CutPrefix(query, "@"); ok {
			if author, err = a.Social.FindAuthor(ctx, name); author == "" {
				return nil, err
			}
			return a.Social.Search(ctx, "@"+author, nil)
		}
		return a.Social.Search(ctx, query, tags)
	}, func(found []*data.Character, err error) {
		if search != b.latest {
			return
		}
		b.searching, b.found, b.foundQuery, b.foundAuthor = false, found, wanted, author
		if err != nil {
			b.failure = err.Error()
		}
	})
}

// forget drops a character that is gone, as relays gave it before.
func (b *browser) forget(id string) {
	is := func(c *data.Character) bool { return c.ID == id }
	b.network, b.found = slices.DeleteFunc(b.network, is), slices.DeleteFunc(b.found, is)
}

// reveal goes to the list with a character selected, whatever was filtered.
func (b *browser) reveal(id string) {
	b.app.visit(route{page: "characters"})
	b.selected, b.selectedFor = id, b.wanted()
	shown := func() bool {
		return slices.ContainsFunc(b.results(), func(c *data.Character) bool { return c.ID == id })
	}
	if !shown() {
		b.filter, b.subscribed, b.hideForks = "", false, false
	}
	if shown() {
		b.app.Focus("characters/card/" + id)
	}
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
	b.without = a.blocked()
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

// unblocked loads everything again if the user has unblocked something that is
// missing in it.
func (b *browser) unblocked() {
	if b.app.preferenceEdits > 0 { // searching goes by what is saved
		return
	}
	blocked := b.app.blocked()
	if slices.ContainsFunc(b.without, func(entry string) bool { return !slices.Contains(blocked, entry) }) {
		b.load()
		if b.wanted() != "" {
			b.search()
		}
	}
}

func (b *browser) setTags(tags []string) {
	b.tags = tags
	r := route{page: "characters", query: b.query, tags: strings.Join(b.tags, ",")}
	b.shown = r
	b.app.history[b.app.at] = r
	b.search()
}

// listed is what results depends on. Characters are replaced when they change.
type listed struct {
	query, tags, filter, foundQuery, me string
	oldestFirst, showHidden, hideForks  bool
	preferences                         *data.Preferences
}

// results returns what is shown. It must not be changed.
func (b *browser) results() []*data.Character {
	a := b.app
	of := listed{b.query, strings.Join(b.tags, ","), b.filter, b.foundQuery, a.pubkey(), b.oldestFirst, b.showHidden, b.hideForks, a.preferences}
	from := b.unused[:0]
	for _, saved := range a.saved {
		from = append(from, saved.Character)
	}
	from = append(append(append(from, nil), b.network...), nil)
	from = append(from, b.found...)
	// Who the user follows can change at any time.
	if b.subscribed || of != b.listed || !slices.Equal(from, b.listedFrom) || !slices.Equal(a.own, b.listedOwn) {
		b.list, b.listed, b.listedOwn = b.find(), of, append(b.listedOwn[:0], a.own...)
		b.unused, b.listedFrom = b.listedFrom, from
	} else {
		b.unused = from
	}
	return b.list
}

func (b *browser) find() []*data.Character {
	a, query := b.app, strings.TrimSpace(b.query)
	wanted := b.wanted()
	most := len(a.saved) + len(a.own) + len(b.network) + len(b.found)
	list, known := make([]*data.Character, 0, most), make(map[string]bool, most)
	add := func(c *data.Character) {
		if c != nil && !known[c.ID] {
			known[c.ID] = true
			list = append(list, c)
		}
	}
	if !alone(query) {
		words := append(slices.Clone(b.tags), strings.Fields(strings.ToLower(query))...)
		match := func(c *data.Character) {
			if c != nil && (len(words) == 0 || social.Matches(c, words)) {
				add(c)
			}
		}
		mine := map[string]bool{}
		for _, own := range a.own {
			mine[own.ID] = own.Character != nil
		}
		for _, saved := range a.saved {
			if !mine[saved.Character.ID] {
				match(saved.Character)
			}
		}
		for _, own := range a.own {
			match(own.Character)
		}
		for _, c := range b.network {
			match(c)
		}
		if !alone(b.foundQuery) {
			for _, c := range b.found {
				match(c)
			}
		}
	} else if b.foundQuery == wanted {
		for _, c := range b.found {
			add(c)
		}
	}
	b.sort(list)
	me := a.pubkey()
	return slices.DeleteFunc(list, func(c *data.Character) bool {
		saved := func() bool { return a.savedCharacter(c.ID) != nil }
		switch b.filter {
		case "mine":
			if c.Author != me {
				return true
			}
		case "published":
			if c.Author != me || a.isLocalOnly(c.ID) || c.Deleted {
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
		return social.Blocked(c, a.preferences, me) || !b.showHidden && slices.Contains(a.preferences.HiddenCharacterIDs, c.ID) ||
			!a.preferences.ShowNSFW && c.NSFW ||
			b.hideForks && c.ForkedFrom != "" ||
			b.subscribed && c.Author != me && !a.followed[c.Author]
	})
}

func (b *browser) shortcuts() []shortcut {
	a := b.app
	var out []shortcut
	if c := b.current(b.results()); c != nil && !a.inNavBar() {
		id := "characters/card/" + c.ID
		out = append(out, shortcut{"c", m("tui_key_chat"), func() { b.chat(c) }, ""})
		if c.Author != a.pubkey() {
			out = append(out, shortcut{"f", m("tui_key_save"), a.press(id + "/save"), ""}, a.blockShortcut(c.Author))
		}
		hide := m("tui_key_hide")
		if b.hidden(c) {
			hide = m("char_detail_comment_unhide")
		}
		out = append(out, shortcut{"x", hide, a.press(id + "/hide"), ""})
	}
	return append(out, shortcut{"t", m("tui_key_tags"), b.togglePicker, ""})
}

// current is the selected one of the results, or what took its place.
func (b *browser) current(results []*data.Character) *data.Character {
	for _, c := range results {
		if c.ID == b.selected {
			return c
		}
	}
	if len(results) == 0 {
		return nil
	}
	return results[min(b.at, len(results)-1)]
}

func (b *browser) togglePicker() {
	b.picking = !b.picking
	if b.picking {
		b.app.Focus("characters/tags/custom")
	} else {
		b.app.FocusHome()
	}
}

func (b *browser) keep(c *data.Character) {
	if b.app.character(c.ID) == nil {
		b.app.cache[c.ID] = c
	}
}

func (b *browser) open(c *data.Character) {
	b.keep(c)
	b.app.visit(route{page: "character", id: c.ID})
}

// chat goes on with the latest chat, or starts one.
func (b *browser) chat(c *data.Character) {
	b.keep(c)
	if chats := b.app.chatsWith(c.ID); len(chats) > 0 {
		b.app.visit(route{page: "chats", id: chats[0].ID})
	} else {
		b.app.startChat(c, nil)
	}
}

func (b *browser) draw(r ui.Rect) {
	a := b.app
	a.MainScroll("characters")
	b.unblocked()
	top := a.Column(ui.Rect{X: r.X + 1, Y: r.Y, W: r.W - 2})
	b.drawFilters(top)
	if b.picking {
		height := min(14, r.H/2)
		if content := a.ScrollHeight("characters/picker"); content > 0 {
			height = min(height, content)
		}
		tags := b.tags
		a.Scroll("characters/picker", ui.Rect{X: top.X, Y: top.Y + 1, W: top.W, H: height}, false, func(c *ui.Column) {
			b.picker.draw(c, "characters/tags", b.tags, func(tag string) { tags = nextTag(tags, tag) })
			c.Faint(m("tag_carousel_hint"))
		})
		if !slices.Equal(tags, b.tags) {
			b.setTags(tags)
		}
		top.Gap(height + 1)
	}
	top.Line()

	results := b.results()
	if wanted := b.wanted(); wanted != b.selectedFor { // start at the top of other results
		b.selected, b.at, b.selectedFor = "", 0, wanted
		a.ScrollToStart("characters")
	}
	current := b.current(results)
	if current != nil {
		if b.at = slices.Index(results, current); b.selected != "" && b.selected != current.ID && !b.loading && !b.searching {
			// The selected one has just been blocked or hidden, for example.
			if a.Focused("characters/card/" + b.selected) {
				a.Focus("characters/card/" + current.ID)
			}
			b.selected = current.ID
		}
		a.Home("characters/card/" + current.ID)
	}
	view := ui.Rect{X: r.X, Y: top.Y, W: r.W, H: max(r.Y+r.H-top.Y, 1)}
	a.Scroll("characters", view, false, func(c *ui.Column) {
		defer a.Group("characters/cards")()
		c.X, c.W = c.X+1, c.W-2
		b.drawResults(c, results, view.H+max(a.noticeRows-1, 0)) // cards keep their size
	})
}

func (b *browser) drawResults(c *ui.Column, results []*data.Character, height int) {
	a := b.app
	everywhere := b.filter == "" || b.filter == "network"
	wanted := b.wanted()
	// Relays are only asked once the user presses Enter.
	unasked := wanted != "" && wanted != b.foundQuery && !b.searching && (everywhere || alone(wanted)) && a.policy.Allow(network.Read) == nil
	hint := m("char_list_search_hint", "query", ui.Truncate(ui.OneLine(wanted), 60))
	if len(results) == 0 {
		c.Gap(1)
	}
	switch {
	case wanted != "" && wanted == b.foundQuery && a.isBlocked(b.foundAuthor):
		c.Label(m("tui_author_is_blocked", "name", a.mention(b.foundAuthor)))
		c.Gap(1)
		if c.Flow().Button("characters/unblock", m("char_card_unblock_author"), ui.Plain) {
			a.toggleBlocked(b.foundAuthor)
		}
		c.Gap(1)
	case len(results) > 0:
		b.drawCards(c, results, height)
		b.loadNames()
		switch {
		case unasked:
			c.Faint(hint)
		case wanted == "" && b.more:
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
	case everywhere && (b.loading && !alone(wanted) || b.searching):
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
	case unasked:
		c.Faint(hint)
	case b.filter != "mine" && b.failure != "":
		c.Faint(m("error_generic", "message", b.failure))
	case b.filter == "mine" && strings.TrimSpace(b.query) == "":
		c.Faint(m("char_list_empty_mine"))
	default:
		c.Faint(m("char_list_empty_all"))
	}
	c.Gap(1)
}

// author returns the name of a character's author. Unlike App.username, it
// doesn't connect to relays that a stranger chose just to show a list.
func (b *browser) author(pubkey string) string {
	a := b.app
	if pubkey == a.pubkey() {
		return a.username(pubkey)
	}
	if name := a.names[pubkey]; name != "" {
		return name
	}
	if !b.unnamed[pubkey] {
		b.unnamed[pubkey] = true
		b.naming = append(b.naming, pubkey)
	}
	return pubkey[:min(8, len(pubkey))] + "…"
}

func (b *browser) loadNames() {
	a, pubkeys := b.app, b.naming
	if b.naming = nil; len(pubkeys) == 0 {
		return
	}
	fetched(a, func(ctx context.Context) (map[string]string, error) { return a.Social.Usernames(ctx, pubkeys) }, func(names map[string]string, _ error) {
		maps.Copy(a.names, names)
	})
}

func (b *browser) drawFilters(c *ui.Column) {
	a := b.app
	defer a.Group("characters/filters")()
	flow := c.Flow()
	label := m("tui_key_tags")
	if len(b.tags) > 0 {
		label += " (" + itoa(len(b.tags)) + ")"
	}
	look, arrow := ui.Plain, " ▾"
	if b.picking {
		look, arrow = ui.Selected, " ▴"
	}
	if flow.Button("characters/tags", label+arrow, look) {
		b.togglePicker()
	}
	// choice is a list of options, each with an explanation.
	choice := func(id string, selected int, texts []string, choose func(int)) {
		labels := make([]string, len(texts))
		for i, text := range texts {
			labels[i] = m("char_list_" + text)
			if text == "scope_subscribed" {
				labels[i] = m("user_profile_unfollow") // as the button on profiles says
			}
		}
		a.Select("characters/"+id, flow.Next(ui.SelectWidth(labels), 1), labels, selected, choose)
		a.Explain("characters/"+id, m("char_list_"+texts[selected]+"_tooltip"))
	}
	scope := 0
	if b.subscribed {
		scope = 1
	}
	choice("scope", scope, []string{"scope_global", "scope_subscribed"}, func(i int) { b.subscribed = i == 1 })
	filters := []string{"", "mine", "published", "saved", "network"}
	choice("filter", slices.Index(filters, b.filter), []string{"filter_all", "mine_only", "filter_published", "saved_only", "filter_network"},
		func(i int) { b.filter = filters[i] })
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
	flow.End()
	if len(b.tags) > 0 && !b.picking {
		for _, tag := range b.tags {
			label, look := tag, ui.Primary
			if without, out := social.LeftOut(tag); out {
				label, look = m("tag_carousel_left_out", "tag", without), ui.Danger
			}
			if flow.Button("characters/chosen/"+tag, label+" ✕", look) {
				b.setTags(toggle(b.tags, tag))
			}
		}
		flow.End()
	}
}

// cardAction is a small button about a character.
type cardAction struct {
	id, label string
	do        func()
}

func (b *browser) actions(c *data.Character) (save, others []cardAction) {
	a, id := b.app, "characters/card/"+c.ID
	mine := c.Author == a.pubkey()
	if !mine && !a.isOwn(c.ID) {
		action := cardAction{id + "/save", m("tui_card_save"), func() { b.app.toggleSaved(c) }}
		if a.savedCharacter(c.ID) != nil {
			action.label = m("tui_card_saved")
		}
		save = append(save, action)
	}
	hide := cardAction{id + "/hide", m("tui_key_hide"), func() { a.toggleHidden(c) }}
	if b.hidden(c) {
		hide.label = m("char_detail_comment_unhide")
	}
	others = append(others, hide)
	if !mine {
		others = append(others, cardAction{id + "/block", m("user_profile_block"), func() { a.toggleBlocked(c.Author) }})
	}
	return save, others
}

func (b *browser) hidden(c *data.Character) bool {
	return slices.Contains(b.app.preferences.HiddenCharacterIDs, c.ID)
}

// gone is whether the author has deleted it, and only a copy is left.
func (b *browser) gone(c *data.Character) bool { return c.Deleted && c.Author != b.app.pubkey() }

func (b *browser) drawAction(x, y int, action cardAction) {
	a := b.app
	if a.MouseButton(action.id, ui.Rect{X: x, Y: y, W: ui.ButtonWidth(action.label), H: 1}, action.label, a.Theme.Faint()) {
		action.do()
	}
}

const (
	cardWidth   = 26
	slideTime   = 1800 * time.Millisecond
	cardDetails = 6 // rows with text
)

func (b *browser) drawCards(c *ui.Column, characters []*data.Character, viewHeight int) {
	a := b.app
	columns := min(max((c.W+2)/(cardWidth+2), 1), 8)
	width := min((c.W+2)/columns-2, 36)
	left := c.X + (c.W-columns*(width+2)+2)/2
	image := max(min(int(float64(width-2)/a.CellRatio()), viewHeight-cardDetails-1), 4) // so that a whole card fits
	height := image + cardDetails + 1
	current := b.current(characters)
	for i, character := range characters {
		b.drawCard(ui.Rect{X: left + i%columns*(width+2), Y: c.Y, W: width, H: height}, image, character, character == current)
		if i%columns == columns-1 || i == len(characters)-1 {
			c.Gap(height + 1)
		}
	}
}

func (b *browser) drawCard(r ui.Rect, imageHeight int, c *data.Character, current bool) {
	a, t, id := b.app, b.app.Theme, "characters/card/"+c.ID
	// These are above the card's own area, so that they get clicks first. Keys
	// can be about the current one while it's out of view.
	var save, others []cardAction
	if current || a.Visible(r, 0) {
		save, others = b.actions(c)
	}
	defer func() {
		for _, action := range save {
			b.drawAction(r.X, r.Y, action)
		}
		x := r.X + r.W
		for _, action := range slices.Backward(others) {
			x -= ui.ButtonWidth(action.label)
			b.drawAction(x, r.Y, action)
		}
	}()

	body := ui.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: r.H - 1}
	focused, pressed := a.Pressable(id, body)
	if focused {
		b.selected = c.ID
	}
	if pressed {
		b.open(c)
	}
	if !a.Visible(r, r.H) {
		return
	}
	background := t.Base200
	if focused {
		background = t.Base300
	}
	a.Fill(r, background)
	if focused || current {
		mark := t.Border() // keys are about it, although it doesn't have the keyboard
		if focused {
			mark = t.Primary
		}
		for y := range r.H {
			a.Print(r.X, r.Y+y, "▎", ui.Style{Color: mark})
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
	if b.gone(c) || b.hidden(c) {
		normal = faint
	}
	center := func(y int, text string, s ui.Style) {
		text = ui.Truncate(ui.OneLine(text), r.W-2)
		a.Print(r.X+(r.W-ui.Width(text))/2, y, text, s)
	}
	y := picture.Y + picture.H
	name := normal
	name.Bold, name.Strike = true, b.gone(c)
	center(y, c.Name, name)
	badges := b.badges(c)
	for len(badges) > 1 && ui.Width(strings.Join(badges, " · ")) > r.W-2 {
		badges = badges[:len(badges)-1] // rather than a part of it
	}
	center(y+1, strings.Join(badges, " · "), faint)
	lines := a.Wrap(ui.OneLine(c.Description), normal, r.W-2)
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

func (b *browser) badges(c *data.Character) []string {
	a := b.app
	out := []string{""}
	if c.Author != a.pubkey() {
		out[0] = m("tui_card_author", "name", ui.OneLine(b.author(c.Author)))
	} else {
		out[0] = m("char_card_published")
		switch {
		case a.isLocalOnly(c.ID):
			out[0] = m("char_card_local_only")
		case c.Deleted:
			out[0] = m("char_detail_unpublished_badge")
		}
	}
	if c.NSFW {
		out = append(out, m("char_card_nsfw_badge"))
	}
	if c.ForkedFrom != "" {
		out = append(out, m("char_card_fork_badge"))
	}
	if n := a.tokensOf(c).Total; n > 0 {
		out = append(out, m("char_detail_total_tokens_badge", "count", formatTokens(n)))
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
