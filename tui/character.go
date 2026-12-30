package tui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"strings"

	"charshare/core/card"
	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/languages"
	"charshare/core/network"
	"charshare/core/share"
	"charshare/core/social"
	"charshare/tui/ui"
)

// characterPage shows everything about a character.
type characterPage struct {
	app       *App
	id        string
	character *data.Character // nil until it's found
	notFound  bool
	reachable bool // on any relay
	stop      func()
	image     int
	busy      string // what is being done

	comments        []*social.Comment
	loadingComments int // how many times
	commentsFailure string
	comment         string
	posting         bool
	showHidden      bool
	showBlocked     bool   // comments by people the user has blocked
	replyRoot       string // the thread with the field for a reply
	replyTo         string
	reply           string
	replyFailure    string
}

const maxCommentLength = 2000

func newCharacterPage(a *App, id string) *characterPage {
	p := &characterPage{app: a, id: id, character: a.character(id), reachable: true}
	a.Forget("character/")
	if a.isLocalOnly(id) {
		return p
	}
	p.stop = a.followCharacter(id, func(published *data.Character) {
		p.reachable = published != nil
		if published != nil {
			p.character = published
		}
		p.notFound = p.character == nil
	})
	p.loadComments()
	p.loadLikes()
	a.loadFollowed()
	return p
}

func (p *characterPage) leave() {
	if p.stop != nil {
		p.stop()
	}
}

func (p *characterPage) loadLikes() {
	a := p.app
	fetched(a, func(ctx context.Context) (social.Likes, error) {
		return a.Social.Likes(ctx, social.LikeTarget{ID: p.id})
	}, func(likes social.Likes, err error) {
		if err == nil {
			a.likes[p.id] = likes
		}
	})
}

func (p *characterPage) like() {
	a := p.app
	fetched(a, func(ctx context.Context) (social.Likes, error) {
		return a.Social.ToggleLike(ctx, social.LikeTarget{ID: p.id})
	}, func(likes social.Likes, err error) {
		if err != nil {
			a.notifyError(err)
			return
		}
		a.likes[p.id] = likes
	})
}

func (p *characterPage) loadComments() {
	a := p.app
	p.loadingComments++
	load := p.loadingComments
	fetched(a, func(ctx context.Context) ([]*social.Comment, error) { return a.Social.Comments(ctx, p.id) }, func(comments []*social.Comment, err error) {
		// An earlier load may lack a comment that was just posted.
		if load != p.loadingComments {
			return
		}
		p.loadingComments, p.commentsFailure = 0, ""
		if err != nil {
			p.commentsFailure = problem(err)
			return
		}
		p.comments = comments
	})
}

// change runs an action that gives a new version of the user's character, and
// then shows the text called done.
func (p *characterPage) change(name, done string, do func(context.Context) (*data.OwnCharacter, error)) {
	p.busy = name
	fetched(p.app, do, func(own *data.OwnCharacter, err error) {
		if p.busy = ""; err != nil {
			p.app.notifyError(err)
			return
		}
		p.app.showOwn(own)
		if own.Character != nil {
			p.character = own.Character
		}
		p.app.notify(m(done, "name", p.character.Name), noticeSuccess, noticeTime)
	})
}

func (p *characterPage) draw(r ui.Rect) {
	a := p.app
	a.Home("character/start")
	if len(a.chatsWith(p.id)) > 0 {
		a.Home("character/continue")
	}
	a.Scroll("character/scroll", r, false, func(c *ui.Column) {
		w := min(c.W-2, 150)
		c.X, c.W = c.X+(c.W-w)/2, w
		if c.Flow().Button("character/back", m("char_detail_back"), ui.Ghost) {
			a.visit(route{page: "characters", query: a.browser.shown.query, tags: a.browser.shown.tags})
		}
		c.Gap(2)
		if p.character == nil {
			if p.notFound {
				c.Error(m("char_not_found"))
			} else {
				a.Spinner(c.X, c.Y)
				c.X += 2
				c.Faint(m("char_list_loading"))
			}
			return
		}
		p.drawTop(c)
		left := &ui.Column{UI: a.UI, X: c.X, Y: c.Y, W: w}
		right := left
		if w >= 90 {
			left.W = (w - 3) / 2
			right = &ui.Column{UI: a.UI, X: c.X + left.W + 3, Y: c.Y, W: w - left.W - 3}
		}
		p.drawAbout(left)
		p.drawActions(left)
		if right == left {
			c.Gap(1)
		}
		p.drawDefinition(right)
		p.drawComments(right)
		c.Y = max(left.Y, right.Y) + 1
	})
}

func (p *characterPage) shortcuts() []shortcut {
	a := p.app
	if p.character == nil {
		return nil
	}
	chat := "character/start"
	if len(a.chatsWith(p.id)) > 0 {
		chat = "character/continue"
	}
	out := []shortcut{{"c", m("tui_key_chat"), a.press(chat), ""}}
	if p.character.Author == a.pubkey() {
		if !p.editable() {
			return out
		}
		return append(out, shortcut{"e", m("tui_key_edit"), a.press("character/edit"), ""})
	}
	return append(out, shortcut{"f", m("tui_key_save"), a.press("character/save"), ""}, a.blockShortcut(p.character.Author))
}

// drawTop has what most people come for, so that it's in view at first.
func (p *characterPage) drawTop(c *ui.Column) {
	a, t, character := p.app, p.app.Theme, p.character
	mine := character.Author == a.pubkey()
	c.Heading(ui.OneLine(character.Name))
	flow := c.Flow()
	switch {
	case character.Deleted && mine:
		flow.Badge(m("char_detail_unpublished_badge"), t.NeutralContent, t.Neutral)
	case character.Deleted:
		flow.Badge(m("char_detail_deleted_badge"), t.WarningContent, t.Warning)
	case !mine:
		flow.Badge(m("char_detail_from_network"), t.NeutralContent, t.Neutral)
	case a.isLocalOnly(p.id):
		flow.Badge(m("char_detail_local_only"), t.NeutralContent, t.Neutral)
	default:
		flow.Badge(m("char_detail_published"), t.PrimaryContent, t.Primary)
	}
	if !character.Deleted && !mine && !p.reachable {
		flow.Badge(m("char_detail_unreachable_badge"), t.WarningContent, t.Warning)
	}
	if character.ForkedFrom != "" {
		flow.Badge(m("char_card_fork_badge"), t.InfoContent, t.Info)
	}
	tokens := a.tokensOf(character)
	if tokens.Total > 0 {
		flow.Badge(m("char_detail_total_tokens_badge", "count", itoa(tokens.Total)), t.BaseContent, t.Base300)
	}
	flow.End()
	c.Gap(1)

	flow = c.Flow()
	look := ui.Primary
	if chats := a.chatsWith(p.id); len(chats) > 0 {
		if flow.Button("character/continue", m("char_detail_continue_latest_chat"), ui.Primary) {
			a.visit(route{page: "chats", id: chats[0].ID})
		}
		look = ui.Plain
	}
	if flow.Button("character/start", m("char_detail_start_new_chat"), look) {
		a.startChat(character, nil)
	}
	name := m("persona_selector_placeholder")
	if persona := a.selectedPersona(p.id); persona != nil {
		name = a.personaName(persona)
	}
	if flow.Button("character/persona", m("persona_selector_playing_as", "name", name)+" ▾", ui.Plain) {
		a.choosePersona(p.id)
	}
	flow.End()
	c.Gap(1)
}

func (p *characterPage) drawAbout(c *ui.Column) {
	a, t, character := p.app, p.app.Theme, p.character
	mine := character.Author == a.pubkey()
	height := min(int(float64(c.W)/a.CellRatio()*4/3), max(a.Screen().H*6/10, 8))
	view := viewer{media: character.Media, name: character.Name, index: p.image, change: func(index int) { p.image = index }}
	view.press = func() { a.enlarge(view) }
	a.viewer("character/image", c.Row(height), view)
	c.Gap(1)

	flow := c.Flow()
	by := m("char_detail_by")
	place := flow.Next(ui.Width(by), 1)
	a.Print(place.X, place.Y, by, ui.Style{Color: t.Faint()})
	if flow.Button("character/author", a.mention(character.Author), ui.Plain) {
		a.showProfile(character.Author)
	}
	if !mine {
		label, look := m("char_detail_follow_author"), ui.Primary
		if a.followed[character.Author] {
			label, look = m("char_detail_unfollow_author"), ui.Plain
		}
		if flow.Button("character/follow", label, look) {
			a.withAccount(func() { a.toggleFollow(character.Author) })
		}
	}
	flow.End()
	about := m("char_detail_created", "time", messageTime(character.CreatedAt))
	if character.UpdatedAt != character.CreatedAt {
		about += "  " + m("char_detail_updated", "time", messageTime(character.UpdatedAt))
	}
	c.Faint(about)
	if p.reachable && !a.isLocalOnly(p.id) {
		likes := a.likes[p.id]
		label, look := "♡ "+m("char_detail_like"), ui.Plain
		if likes.Liked {
			label, look = "♥ "+m("char_detail_liked"), ui.Primary
		}
		if likes.Count != nil {
			label += " " + itoa(*likes.Count)
		}
		c.Gap(1)
		if c.Flow().Button("character/like", label, look) {
			a.withAccount(p.like)
		}
		c.Gap(1)
	}
	if len(character.Tags) > 0 || character.Language != "" {
		c.Gap(1)
		flow = c.Flow()
		if character.Language != "" {
			flow.Badge(languages.Name(character.Language), t.BaseContent, t.Base300)
		}
		for _, tag := range character.Tags {
			flow.Badge(tag, t.BaseContent, t.Base200)
		}
		flow.End()
	}
	if character.Description != "" {
		c.Gap(1)
		c.Label(character.Description)
		if tokens := a.tokensOf(character); tokens.Description > 0 {
			c.Faint(m("char_detail_total_tokens_badge", "count", itoa(tokens.Description)))
		} else {
			c.Gap(1) // so that nothing moves once they are counted
		}
	}
	c.Gap(1)
}

func (p *characterPage) drawActions(c *ui.Column) {
	a, character := p.app, p.character
	mine := character.Author == a.pubkey()
	c.Line()
	c.Gap(1)

	defer a.Group("character/actions")()
	flow := c.Flow()
	importChat := m("char_detail_import_chat") + " ▾"
	a.Menu("character/import", flow.Next(ui.ButtonWidth(importChat), 1), importChat, ui.Plain, []ui.Item{
		{Label: m("char_detail_import_chat_from_file"), Do: func() { a.importChat(p.id) }},
		{Label: m("char_detail_import_chat_from_site"), Do: func() {
			a.openSiteImport(func(_ card.Draft, history []data.Message) { a.startChat(character, history) })
		}},
	})
	if flow.Button("character/export", m("char_detail_export"), ui.Plain) {
		a.saveFile(safeName(character.Name, "character")+".json", func() ([]byte, error) { return jsonx.MarshalIndent(character) }, nil)
	}
	if flow.Button("character/card", m("char_detail_export_card"), ui.Plain) {
		a.saveFile(safeName(character.Name, "character")+".png", func() ([]byte, error) { return a.characterCard(character) }, nil)
	}
	if !character.Deleted && !a.isLocalOnly(p.id) && flow.Button("character/link", m("char_detail_copy_link"), ui.Plain) {
		a.Copy(share.CharacterLink(webURL, p.id))
		a.notify(m("char_detail_link_copied"), noticeSuccess, noticeTime)
	}
	action := func(id, label, working string, look ui.Look, do func()) {
		if p.busy == id {
			label = working
		}
		if p.busy != "" {
			look = ui.Disabled
		}
		if flow.Button("character/"+id, label, look) {
			do()
		}
	}
	fork := func() {
		stored(a, func() (*data.OwnCharacter, error) { return a.Social.ForkCharacter(character) }, func(own *data.OwnCharacter, err error) {
			if err != nil {
				a.notifyError(err)
				return
			}
			a.showOwn(own)
			a.browser.selected = own.ID
			a.notify(m("tui_forked", "name", own.Character.Name), noticeSuccess, noticeTime)
			a.visit(route{page: "edit", id: own.ID})
		})
	}
	if p.editable() {
		action("edit", m("char_detail_edit"), "", ui.Plain, func() { a.visit(route{page: "edit", id: p.id}) })
	}
	action("fork", m("char_detail_fork"), "", ui.Plain, fork)
	switch own := a.ownCharacter(p.id); {
	case !mine:
		if !a.isOwn(p.id) {
			label := m("char_detail_save")
			if a.savedCharacter(p.id) != nil {
				label = m("char_detail_unsave")
			}
			action("save", label, "", ui.Plain, func() { a.toggleSaved(character) })
		}
	case own == nil:
	case !own.Published:
		action("publish", m("char_detail_publish"), m("char_detail_publishing"), ui.Primary, func() {
			a.withAccount(func() {
				p.change("publish", "char_notice_published", func(ctx context.Context) (*data.OwnCharacter, error) { return a.Social.PublishCharacter(ctx, p.id) })
			})
		})
	case character.Deleted:
		action("restore", m("char_detail_republish"), m("char_detail_publishing"), ui.Primary, func() {
			a.ask(m("char_detail_republish_confirm_title"), m("char_detail_republish_restore_confirm_message"), m("char_detail_republish"), false, func() {
				p.change("restore", "char_notice_published", func(ctx context.Context) (*data.OwnCharacter, error) { return a.Social.RestoreCharacter(ctx, p.id) })
			})
		})
	default:
		action("unpublish", m("char_detail_unpublish"), m("char_detail_unpublishing"), ui.Plain, p.unpublish)
		keep := own.KeepPublished != nil && *own.KeepPublished
		if !keep {
			action("republish", m("char_detail_send_again"), m("char_detail_sending"), ui.Plain, func() {
				a.ask(m("char_detail_send_again_title"), m("char_detail_republish_confirm_message"), m("char_detail_send_again"), false, func() {
					p.change("republish", "char_notice_sent", func(ctx context.Context) (*data.OwnCharacter, error) { return a.Social.PublishCharacter(ctx, p.id) })
				})
			})
		}
		defer func() {
			c.Gap(1)
			if c.Checkbox("character/keep", m("char_detail_keep_published_label"), &keep) {
				stored(a, func() (*data.OwnCharacter, error) { return a.Social.KeepPublished(p.id, keep) }, func(own *data.OwnCharacter, err error) {
					if err != nil {
						a.notifyError(err)
						return
					}
					a.showOwn(own)
					if keep {
						a.syncCharacters()
					}
				})
			}
			inside := &ui.Column{UI: a.UI, X: c.X + 4, Y: c.Y, W: c.W - 4}
			inside.Faint(m("char_detail_keep_published_hint"))
			c.Y = inside.Y
		}()
	}
	if own := a.ownCharacter(p.id); own != nil && (mine || !own.Published) {
		action("delete", m("char_detail_delete"), m("tui_deleting"), ui.Danger, p.delete)
	}
	flow.End()
	c.Faint(m("tui_fork_hint"))
	if !mine && !a.isOwn(p.id) {
		c.Faint(m("tui_save_hint"))
	}
	chats := a.chatsWith(p.id)
	if len(chats) == 0 {
		return
	}
	c.Gap(1)
	c.Heading(m("char_detail_continue_past_chat_heading"))
	for _, chat := range chats {
		r := c.Row(1)
		about := a.messageCount(chat) + "  " + messageTime(a.conversation(chat).latest)
		if a.row("character/chat/"+chat.ID, r, false) {
			a.visit(route{page: "chats", id: chat.ID})
		}
		x := r.X + 2 + a.Print(r.X+2, r.Y, ui.Truncate(ui.OneLine(chat.Name), max(r.W-ui.Width(about)-4, 0)), ui.Style{Color: a.Theme.BaseContent})
		a.Print(x+2, r.Y, about, ui.Style{Color: a.Theme.Faint()})
	}
}

// editable is whether the character is the user's and not deleted. Chats with
// it may stay after that.
func (p *characterPage) editable() bool {
	return p.character.Author == p.app.pubkey() && !(p.character.Deleted && p.app.ownCharacter(p.id) == nil)
}

func (p *characterPage) unpublish() {
	a := p.app
	a.ask(m("char_detail_unpublish_title"), m("char_detail_unpublish_message"), m("char_detail_unpublish"), false, func() {
		p.change("unpublish", "char_notice_unpublished", func(ctx context.Context) (*data.OwnCharacter, error) {
			return a.Social.DeleteCharacter(ctx, p.id, false)
		})
	})
}

func (p *characterPage) delete() {
	a := p.app
	message := m("char_detail_delete_confirm_message_published")
	switch {
	case a.isLocalOnly(p.id):
		message = m("char_detail_delete_confirm_message_local")
	case p.character.Deleted:
		message = m("char_detail_delete_confirm_message_unpublished")
	}
	question := confirmation{title: m("char_detail_delete_confirm_title"), confirm: m("char_detail_delete"), danger: true}
	switch chats := len(a.chatsWith(p.id)); {
	case chats == 1:
		message += "\n\n" + m("char_detail_delete_chats_stay_one")
		question.extra = m("char_detail_delete_with_chats_one")
	case chats > 1:
		message += "\n\n" + m("char_detail_delete_chats_stay", "count", itoa(chats))
		question.extra = m("char_detail_delete_with_chats")
	}
	question.message, question.then = message, func(answer answer) {
		if answer == canceled {
			return
		}
		p.busy = "delete"
		fetched(a, func(ctx context.Context) (*data.OwnCharacter, error) {
			return a.Social.DeleteCharacter(ctx, p.id, true)
		}, func(_ *data.OwnCharacter, err error) {
			if p.busy = ""; err != nil {
				a.notifyError(err)
				return
			}
			a.own = slices.DeleteFunc(a.own, func(own *data.OwnCharacter) bool { return own.ID == p.id })
			delete(a.cache, p.id)
			a.browser.forget(p.id)
			if answer == extra {
				for _, chat := range a.chatsWith(p.id) {
					a.deleteChat(chat.ID)
				}
			}
			a.notify(m("char_notice_deleted", "name", p.character.Name), noticeSuccess, noticeTime)
			if a.page == p {
				a.visit(route{page: "characters"})
			}
		})
	}
	a.confirm(question)
}

// characterCard makes a PNG that other apps can read.
func (a *App) characterCard(c *data.Character) ([]byte, error) {
	var picture image.Image
	if address := firstImage(c.Media); address != "" {
		ctx, cancel := context.WithTimeout(a.ctx, imageTimeout)
		defer cancel()
		picture, _ = loadImage(ctx, a.policy.Client(network.Read), address)
	}
	if picture == nil {
		blank := image.NewRGBA(image.Rect(0, 0, 512, 512))
		draw.Draw(blank, blank.Bounds(), image.NewUniform(color.RGBA{0x1f, 0x29, 0x37, 0xff}), image.Point{}, draw.Src)
		picture = blank
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		return nil, err
	}
	return card.EmbedPNG(out.Bytes(), card.Draft{
		Name: c.Name, Description: c.Description, Personality: c.Personality, Scenario: c.Scenario, Tags: c.Tags, NSFW: c.NSFW,
		Language: c.Language, SystemPrompt: c.SystemPrompt, FirstMessage: c.FirstMessage, AlternateGreetings: c.AlternateGreetings,
		ExampleDialogues: c.ExampleDialogues, CommentsEnabled: c.CommentsEnabled, SlideshowEnabled: c.SlideshowEnabled,
	})
}

func (p *characterPage) drawDefinition(c *ui.Column) {
	character, tokens := p.character, p.app.tokensOf(p.character)
	section := func(id, heading string, count int, texts ...string) {
		texts = slices.DeleteFunc(texts, func(text string) bool { return text == "" })
		if len(texts) == 0 {
			return
		}
		if count > 0 {
			heading += m("char_form_tokens_suffix", "count", itoa(count))
		}
		c.Collapse("character/"+id, heading, false, func(c *ui.Column) {
			for i, text := range texts {
				if i > 0 {
					c.Line()
				}
				c.Label(text)
			}
		})
		c.Gap(1)
	}
	section("scenario", m("char_detail_scenario_heading"), tokens.Scenario, character.Scenario)
	section("personality", m("char_detail_personality_heading"), tokens.Personality, character.Personality)
	greetings := m("char_form_first_message_heading")
	if len(character.AlternateGreetings) > 0 {
		greetings = m("tui_first_messages")
	}
	section("greetings", greetings, tokens.FirstMessage+tokens.Greetings,
		append([]string{character.FirstMessage}, character.AlternateGreetings...)...)
	section("dialogues", m("char_detail_example_dialogues_heading"), tokens.Dialogues, slices.Clone(character.ExampleDialogues)...)
	section("prompt", m("char_detail_system_prompt_heading"), tokens.SystemPrompt, character.SystemPrompt)
	if !p.app.isLocalOnly(p.id) {
		if c.Flow().Button("character/forks", m("char_detail_view_forks"), ui.Plain) {
			p.app.visit(route{page: "characters", query: "fork:" + p.id})
		}
		c.Gap(2)
	}
}

func (p *characterPage) drawComments(c *ui.Column) {
	a, character := p.app, p.character
	if character.Author != a.pubkey() && character.Deleted || !p.reachable {
		return
	}
	c.Heading(m("char_detail_comments_heading"))
	c.Gap(1)
	if a.isLocalOnly(p.id) {
		c.Faint(m("char_detail_local_only_no_comments"))
		return
	}
	if !character.CommentsEnabled {
		c.Faint(m("char_detail_comments_disabled"))
		return
	}
	label := m("char_detail_post_comment")
	if p.posting {
		label = m("char_detail_posting")
	}
	if p.drawCommentField(c, "character/comment", m("char_detail_comment_placeholder"), label, &p.comment, nil) {
		a.withAccount(func() {
			p.post(strings.TrimSpace(p.comment), "", func(err error) {
				if err != nil {
					a.notifyError(err)
					return
				}
				p.comment = ""
			})
		})
	}
	if !a.registered() {
		c.Faint(m("tui_comment_account_needed"))
	}
	c.Gap(1)

	hides := func(comment *social.Comment) bool {
		return !p.showBlocked && social.AuthorBlocked(comment.Author, a.preferences, a.pubkey())
	}
	shown := func(comment *social.Comment) bool {
		return !hides(comment) && (p.showHidden || !slices.Contains(a.preferences.HiddenCommentIDs, comment.ID))
	}
	switch {
	case len(p.comments) == 0 && p.loadingComments > 0:
		c.Faint(m("char_detail_loading_comments"))
		return
	case len(p.comments) == 0 && p.commentsFailure != "":
		c.Faint(p.commentsFailure)
		return
	case len(p.comments) == 0:
		c.Faint(m("char_detail_no_comments"))
		return
	}
	c.Checkbox("character/hidden", m("char_detail_show_hidden"), &p.showHidden)
	blocked := 0
	for _, comment := range p.comments {
		if social.AuthorBlocked(comment.Author, a.preferences, a.pubkey()) {
			blocked++
		}
	}
	if blocked > 0 {
		flow := c.Flow()
		label := m("char_detail_comments_blocked", "count", itoa(blocked))
		if blocked == 1 {
			label = m("char_detail_comments_blocked_one")
		}
		place := flow.Next(ui.Width(label), 1)
		a.Print(place.X, place.Y, label, ui.Style{Color: a.Theme.Faint()})
		button := m("text_show")
		if p.showBlocked {
			button = m("text_hide")
		}
		if flow.Button("character/blocked-comments", button, ui.Plain) {
			p.showBlocked = !p.showBlocked
		}
		flow.End()
	}
	c.Gap(1)
	any := false
	for _, comment := range p.comments {
		if comment.ParentID != "" {
			continue
		}
		if hides(comment) && slices.ContainsFunc(p.comments, func(reply *social.Comment) bool { return reply.ParentID == data.Ref(comment.ID) && shown(reply) }) {
			c.Text(m("char_detail_comment_blocked"), ui.Style{Color: a.Theme.Faint(), Italic: true})
			c.Gap(1)
		} else if !shown(comment) {
			any = any || hides(comment) // which is said above
			continue
		} else {
			p.drawComment(c, comment)
		}
		any = true
		inside := &ui.Column{UI: a.UI, X: c.X + 3, Y: c.Y, W: c.W - 3}
		start := inside.Y
		for _, reply := range p.comments {
			if reply.ParentID == data.Ref(comment.ID) && shown(reply) {
				p.drawComment(inside, reply)
			}
		}
		if p.replyRoot == comment.ID {
			if p.replyFailure != "" {
				inside.Error(p.replyFailure)
			}
			cancel := func() { p.replyRoot, p.replyTo, p.replyFailure = "", "", "" }
			if p.drawCommentField(inside, "character/reply", m("char_detail_reply_placeholder"), m("char_detail_post_comment"), &p.reply, cancel) {
				a.withAccount(func() {
					p.replyFailure = ""
					p.post(strings.TrimSpace(p.reply), p.replyTo, func(err error) {
						if err != nil {
							p.replyFailure = problem(err)
							return
						}
						p.reply = ""
						cancel()
					})
				})
			}
		}
		for y := start; y < inside.Y-1; y++ {
			a.Print(c.X+1, y, "│", ui.Style{Color: a.Theme.Base300})
		}
		c.Y = inside.Y
	}
	if !any {
		c.Faint(m("char_detail_all_comments_hidden"))
	}
}

func (p *characterPage) post(content, replyTo string, done func(error)) {
	a := p.app
	p.posting = true
	fetched(a, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, a.Social.PostComment(ctx, p.id, replyTo, content)
	}, func(_ struct{}, err error) {
		if p.posting = false; err == nil {
			p.loadComments()
		}
		done(err)
	})
}

func (p *characterPage) drawCommentField(c *ui.Column, id, placeholder, label string, value *string, cancel func()) (post bool) {
	a := p.app
	height := min(max(a.FieldHeight(*value, c.W), 2), 10)
	a.Edit(id, c.Row(height), value, ui.Field{Placeholder: placeholder, Multiline: true, MaxLength: maxCommentLength})
	r := c.Row(1)
	look := ui.Primary
	if p.posting || strings.TrimSpace(*value) == "" {
		look = ui.Disabled
	}
	x := r.X + r.W - ui.ButtonWidth(label)
	post = a.Button(id+"/post", ui.Rect{X: x, Y: r.Y, W: ui.ButtonWidth(label), H: 1}, label, look)
	if cancel != nil {
		text := m("char_detail_cancel_reply")
		if a.Button(id+"/cancel", ui.Rect{X: x - ui.ButtonWidth(text) - 1, Y: r.Y, W: ui.ButtonWidth(text), H: 1}, text, ui.Plain) {
			cancel()
		}
	} else {
		a.Print(r.X, r.Y, itoa(utf16Length(*value))+"/"+itoa(maxCommentLength), ui.Style{Color: a.Theme.Faint()})
	}
	c.Gap(1)
	return post
}

func utf16Length(s string) (n int) {
	for _, r := range s {
		if n++; r > 0xffff {
			n++
		}
	}
	return n
}

func (p *characterPage) drawComment(c *ui.Column, comment *social.Comment) {
	a, t, id := p.app, p.app.Theme, "character/comment/"+comment.ID
	mine, hidden := comment.Author == a.pubkey(), slices.Contains(a.preferences.HiddenCommentIDs, comment.ID)
	flow := c.Flow()
	about := ui.Truncate(ui.OneLine(a.username(comment.Author)), 30)
	place := flow.Next(ui.Width(about), 1)
	a.Print(place.X, place.Y, about, ui.Style{Color: t.BaseContent, Bold: true})
	if comment.Author == p.character.Author {
		flow.Badge(m("char_detail_author_badge"), t.PrimaryContent, t.Primary)
	}
	if hidden {
		flow.Badge(m("char_detail_hidden_badge"), t.NeutralContent, t.Neutral)
	}
	at := messageTime(comment.CreatedAt)
	place = flow.Next(ui.Width(at), 1)
	a.Print(place.X, place.Y, at, ui.Style{Color: t.Faint()})
	switch {
	case mine && !comment.Deleted:
		if flow.Button(id+"/delete", m("char_detail_comment_delete"), ui.Ghost) {
			a.askDeleteComment(comment.ID, p.loadComments)
		}
	case !mine:
		label, tip := m("char_detail_comment_hide"), m("char_detail_hide_tooltip_visible")
		if hidden {
			label, tip = m("char_detail_comment_unhide"), m("char_detail_hide_tooltip_hidden")
		}
		if flow.Button(id+"/hide", label, ui.Ghost) {
			a.toggleHiddenComment(comment.ID)
		}
		a.Explain(id+"/hide", tip)
		if !comment.Deleted && flow.Button(id+"/reply", m("char_detail_comment_reply"), ui.Ghost) {
			p.replyRoot, p.replyTo, p.reply, p.replyFailure = comment.ID, comment.ID, "", ""
			if comment.ParentID != "" {
				p.replyRoot = string(comment.ParentID)
			}
			a.Focus("character/reply")
		}
	}
	flow.End()
	style := ui.Style{Color: t.BaseContent, Strike: comment.Deleted}
	if hidden {
		style.Color = t.Faint()
	}
	c.Text(comment.Content, style)
	if comment.Deleted {
		c.Text(m("char_detail_comment_delete_requested"), ui.Style{Color: t.Faint(), Italic: true})
	}
	c.Gap(1)
}

func (a *App) askDeleteComment(id string, done func()) {
	a.ask(m("char_detail_comment_delete_title"), m("char_detail_comment_delete_message"), m("char_detail_comment_delete"), true, func() {
		fetched(a, func(ctx context.Context) (struct{}, error) { return struct{}{}, a.Social.DeleteComment(ctx, id) }, func(_ struct{}, err error) {
			if err != nil {
				a.notifyError(err)
				return
			}
			done()
		})
	})
}
