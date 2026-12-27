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

	selected    string // ID of the character that keys are about
	picking     bool   // tags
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

func (b *browser) shortcuts() []shortcut {
	a := b.app
	var out []shortcut
	if c := b.current(b.results()); c != nil {
		id := "characters/card/" + c.ID
		out = append(out, shortcut{"c", m("tui_key_chat"), func() { b.chat(c) }})
		if c.Author != a.pubkey() {
			out = append(out, shortcut{"f", m("tui_key_save"), a.press(id + "/save")}, shortcut{"b", m("tui_key_block"), a.press(id + "/block")})
		}
		out = append(out, shortcut{"x", m("tui_key_hide"), a.press(id + "/hide")})
	}
	return append(out, shortcut{"t", m("tui_key_tags"), func() { b.picking = !b.picking }},
		shortcut{"v", m("tui_key_view"), func() { a.changeView(func(v *viewSettings) { v.Cards = !v.Cards }) }})
}

// current is the selected one of the results, or the first.
func (b *browser) current(results []*data.Character) *data.Character {
	for _, c := range results {
		if c.ID == b.selected {
			return c
		}
	}
	if len(results) == 0 {
		return nil
	}
	return results[0]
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
	top := a.Column(ui.Rect{X: r.X + 1, Y: r.Y, W: r.W - 2})
	b.drawFilters(top)
	if b.picking {
		height := min(14, r.H/2)
		if content := a.ScrollHeight("characters/picker"); content > 0 {
			height = min(height, content)
		}
		a.Scroll("characters/picker", ui.Rect{X: top.X, Y: top.Y + 1, W: top.W, H: height}, false, func(c *ui.Column) {
			b.picker.draw(c, "characters/tags", b.tags, b.toggleTag)
		})
		top.Gap(height + 1)
	}
	top.Line()

	results := b.results()
	current := b.current(results)
	if current != nil {
		a.Home("characters/card/" + current.ID)
	}
	list := ui.Rect{X: r.X, Y: top.Y, W: r.W, H: max(r.Y+r.H-top.Y, 1)}
	preview := list
	wide := r.W >= 90 && !a.view.Cards && current != nil
	if wide {
		list.W = max(r.W*45/100, 44)
		preview.X, preview.W = list.X+list.W+2, r.W-list.W-3
		for y := range list.H {
			a.Print(list.X+list.W, list.Y+y, "│", ui.Style{Color: a.Theme.Base300})
		}
	}
	a.Scroll("characters", list, false, func(c *ui.Column) {
		if a.view.Cards {
			c.X, c.W = c.X+1, c.W-2
		}
		b.drawResults(c, results, current, wide)
	})
	if wide {
		current = b.current(results) // which may have changed
		a.Scroll("characters/preview", preview, false, func(c *ui.Column) { b.drawPreview(c, preview.H, current) })
	}
}

func (b *browser) drawResults(c *ui.Column, results []*data.Character, current *data.Character, preview bool) {
	a := b.app
	everywhere := b.filter == "" || b.filter == "network"
	if len(results) == 0 {
		c.Gap(1)
		c.X, c.W = c.X+1, c.W-2
	}
	switch {
	case len(results) > 0:
		if a.view.Cards {
			b.drawCards(c, results)
		} else {
			for _, character := range results {
				b.drawRow(c.Row(3), character, character == current, preview)
			}
		}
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
}

func (b *browser) drawFilters(c *ui.Column) {
	a := b.app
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
		b.picking = !b.picking
	}
	// choice is a list of options, each with an explanation.
	choice := func(id string, selected int, texts []string, choose func(int)) {
		labels := make([]string, len(texts))
		for i, text := range texts {
			labels[i] = m("char_list_" + text)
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
	if check("view", m("tui_view_cards"), a.view.Cards) {
		a.changeView(func(v *viewSettings) { v.Cards = !v.Cards })
	}
	flow.End()
	if len(b.tags) > 0 && !b.picking {
		for _, tag := range b.tags {
			if flow.Button("characters/chosen/"+tag, tag+" ✕", ui.Primary) {
				b.toggleTag(tag)
			}
		}
		flow.End()
	}
}

// cardAction is a small button about a character.
type cardAction struct {
	id, label, tip string
	do             func()
}

func (b *browser) actions(c *data.Character) (save, others []cardAction) {
	a, id := b.app, "characters/card/"+c.ID
	mine := c.Author == a.pubkey()
	if !mine && !a.isOwn(c.ID) {
		action := cardAction{id + "/save", "☆", m("char_card_save"), func() { b.app.toggleSaved(c) }}
		if a.savedCharacter(c.ID) != nil {
			action.label, action.tip = "★", m("char_card_unsave")
		}
		save = append(save, action)
	}
	hide := cardAction{id + "/hide", "◉", m("char_card_hide"), func() { a.toggleHidden(c.ID) }}
	if b.hidden(c) {
		hide.label, hide.tip = "◌", m("char_card_unhide")
	}
	others = append(others, hide)
	if !mine {
		block := cardAction{id + "/block", "⊘", m("char_card_block_author"), func() { a.toggleBlocked(c.Author) }}
		if slices.Contains(a.preferences.BlockedAuthors, c.Author) {
			block.label, block.tip = "↺", m("char_card_unblock_author")
		}
		others = append(others, block)
	}
	return save, others
}

func (b *browser) hidden(c *data.Character) bool {
	return slices.Contains(b.app.preferences.HiddenCharacterIDs, c.ID)
}

// gone is whether the author has deleted it, and only a copy is left.
func (b *browser) gone(c *data.Character) bool { return c.Deleted && c.Author != b.app.pubkey() }

const actionWidth = 3

func (b *browser) drawAction(x, y int, action cardAction) {
	a := b.app
	if a.Button(action.id, ui.Rect{X: x, Y: y, W: actionWidth, H: 1}, action.label, ui.Ghost) {
		action.do()
	}
	a.Explain(action.id, action.tip)
}

// drawRow shows a character in the list. With a preview next to it, a click
// only opens it if it's already selected.
func (b *browser) drawRow(r ui.Rect, c *data.Character, selected, preview bool) {
	a, t, id := b.app, b.app.Theme, "characters/card/"+c.ID
	save, others := b.actions(c)
	actions := save
	if selected {
		actions = slices.Concat(others, save)
	}
	width := r.W - len(actions)*actionWidth
	pressed := a.row(id, ui.Rect{X: r.X, Y: r.Y, W: width, H: 2}, selected)
	if a.Focused(id) {
		b.selected = c.ID
	}
	if pressed && (selected || !preview) {
		b.open(c)
	}
	if !a.Visible(r, r.H) && !selected {
		return
	}
	image := ""
	if cover := b.cover(c, false); cover != nil && cover.Type != "video" {
		image = cover.URL
	}
	a.avatar(r.X+1, r.Y, c.Name, image)
	x := r.X + avatarWidth + 2
	name := ui.Style{Color: t.BaseContent, Bold: true, Strike: b.gone(c)}
	if b.gone(c) || b.hidden(c) {
		name.Color = t.Faint()
	}
	badges := ui.Truncate(strings.Join(b.app.badges(c), " · "), max((width-avatarWidth)/2, 0))
	end := r.X + width - 1
	a.Print(end-ui.Width(badges), r.Y, badges, ui.Style{Color: t.Accent.Mix(t.BaseContent, 0.4)})
	a.Print(x, r.Y, ui.Truncate(ui.OneLine(c.Name), max(end-x-ui.Width(badges)-1, 0)), name)
	a.Print(x, r.Y+1, ui.Truncate(ui.OneLine(c.Description), max(end-x, 0)), ui.Style{Color: t.Faint()})
	for i, action := range actions {
		b.drawAction(r.X+width+i*actionWidth, r.Y, action)
	}
}

func (b *browser) drawPreview(c *ui.Column, height int, character *data.Character) {
	a, t := b.app, b.app.Theme
	if cover := b.cover(character, true); cover != nil {
		r := c.Row(min(int(float64(c.W)/a.CellRatio()), max(height-12, height/2)))
		if cover.Type == "video" {
			a.Fill(r, t.Base300)
			a.Print(r.X+r.W/2, r.Y+r.H/2, "▶", ui.Style{Color: t.Faint()})
		} else {
			p := a.pictures.get(cover.URL)
			a.Image(r, p.Picture, false, t.Base100)
			if p.err != nil {
				a.Print(r.X+r.W/2, r.Y+r.H/2, "⚠", ui.Style{Color: t.Faint()})
			}
		}
	}
	c.Gap(1)
	c.Heading(ui.OneLine(character.Name))
	c.Text(strings.Join(a.badges(character), " · "), ui.Style{Color: t.Accent.Mix(t.BaseContent, 0.4)})
	c.Gap(1)
	flow := c.Flow()
	if flow.Button("characters/preview/chat", m("tui_key_chat"), ui.Primary) {
		b.chat(character)
	}
	if flow.Button("characters/preview/open", m("tui_view_open"), ui.Plain) {
		b.open(character)
	}
	flow.End()
	c.Gap(1)
	c.Label(character.Description)
	c.Gap(1)
	c.Faint(strings.Join(character.Tags, ", "))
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
	// These are above the card's own area, so that they get clicks first.
	save, others := b.actions(c)
	defer func() {
		for i, action := range save {
			b.drawAction(r.X+i*actionWidth, r.Y, action)
		}
		for i, action := range others {
			b.drawAction(r.X+r.W-(len(others)-i)*actionWidth, r.Y, action)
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
