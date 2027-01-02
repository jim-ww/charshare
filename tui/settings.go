package tui

import (
	"context"
	"encoding/json/jsontext"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/social"
	"charshare/tui/ui"
)

// settings is the box with all settings.
type settings struct {
	app *App
	tab string

	account    accountForm
	personas   personaForm
	numbers    map[string]string // as typed
	picker     tagPicker
	author     string // to block
	blocking   bool
	blockError string
	check      *aiCheck
	engine     ai.EngineStatus

	relays         string
	ownRelays      string
	ownRelaysState ownRelaysState
	ownRelaysError string
	savedAt        map[string]time.Time // for a short note next to a button

	comments        []*social.Comment
	loadingComments bool

	data dataForm

	then func() // once there is an account, if the user came for that
}

type ownRelaysState int

const (
	ownRelaysUnknown ownRelaysState = iota
	ownRelaysLoading
	ownRelaysReady
	ownRelaysSaving
)

var settingsTabs = []string{"account", "personas", "general", "network", "ai", "content", "comments", "data"}

// openSettings shows a tab, or the one shown last for "".
func (a *App) openSettings(tab string) {
	if a.menu == nil {
		a.menu = &settings{app: a, tab: "account", numbers: map[string]string{}, savedAt: map[string]time.Time{}, data: dataForm{everything: true}, check: &aiCheck{}}
		if a.settingsTab != "" {
			a.menu.tab = a.settingsTab
		}
		a.Forget("settings/")
		a.menu.relays = strings.Join(a.preferences.Relays, "\n")
	}
	if tab != "" {
		a.menu.show(tab)
	} else {
		a.menu.show(a.menu.tab)
	}
}

func (s *settings) show(tab string) {
	if s.tab != tab {
		s.app.ScrollToStart("settings/" + tab)
	}
	s.tab, s.app.settingsTab = tab, tab
	s.load()
}

// load gets what the tab shows, also after the data has changed.
func (s *settings) load() {
	switch s.tab {
	case "network":
		s.loadOwnRelays()
	case "ai":
		s.loadEngine()
		s.app.askNeed(s.app.currentNeed())
	case "comments":
		s.loadComments()
	case "data":
		s.data.load(s.app)
	}
}

func (s *settings) draw() {
	a := s.app
	box := a.ModalRect(104, 40)
	width, height := box.W, box.H
	if a.Modal("settings", width, height, func(c *ui.Column) {
		draw := map[string]func(*ui.Column){
			"account": s.drawAccount, "personas": s.drawPersonas, "general": s.drawGeneral, "network": s.drawNetwork,
			"ai": s.drawAI, "content": s.drawContent, "comments": s.drawComments, "data": s.drawData,
		}[s.tab]
		top := c.Y
		view := ui.Rect{X: c.X, Y: top, W: c.W, H: height - 2}
		current, end := "settings/tab/"+s.tab, a.Group("settings/tabs")
		a.Home(current)
		a.MainScroll("settings/" + s.tab)
		a.StartGroup("settings/tabs", current)
		if width >= 70 {
			c.Heading(m("settings_heading"))
			c.Gap(1)
			for _, tab := range settingsTabs {
				if a.row("settings/tab/"+tab, ui.Rect{X: c.X, Y: c.Y, W: 16, H: 1}, tab == s.tab) {
					s.show(tab)
				}
				a.Print(c.X+2, c.Y, m("settings_tab_"+tab), ui.Style{Color: a.Theme.BaseContent, Bold: tab == s.tab})
				c.Gap(1)
			}
			c.Gap(1)
			if a.Button("settings/close", ui.Rect{X: c.X, Y: c.Y, W: ui.ButtonWidth(m("user_profile_close")), H: 1}, m("user_profile_close"), ui.Plain) {
				a.menu = nil
			}
			for y := range view.H {
				a.Print(c.X+17, top+y, "│", ui.Style{Color: a.Theme.Border()})
			}
			view.X, view.W = c.X+19, c.W-19
		} else {
			flow := c.Flow()
			flow.Space = 0
			for _, tab := range settingsTabs {
				look := ui.Ghost
				if tab == s.tab {
					look = ui.Selected
				}
				if flow.Button("settings/tab/"+tab, m("settings_tab_"+tab), look) {
					s.show(tab)
				}
			}
			if flow.Button("settings/close", "✕", ui.Plain) {
				a.menu = nil
			}
			flow.End()
			c.Line()
			view.Y, view.H = c.Y, max(view.H-(c.Y-top), 1)
		}
		end()
		a.Scroll("settings/"+s.tab, view, false, draw)
		c.Y = top + height - 2
	}) {
		a.menu = nil
	}
}

func (s *settings) button(c *ui.Column, id, label string, look ui.Look) bool {
	flow := c.Flow()
	pressed := flow.Button("settings/"+id, label, look)
	flow.End()
	return pressed
}

// saveButton shows for a moment that it worked.
func (s *settings) saveButton(c *ui.Column, id, label string, look ui.Look) bool {
	flow := c.Flow()
	pressed := flow.Button("settings/"+id, label, look)
	if at := s.savedAt[id]; time.Since(at) < 2*time.Second {
		text := m("network_tab_saved")
		place := flow.Next(ui.Width(text), 1)
		c.Print(place.X, place.Y, text, ui.Style{Color: c.Theme.Success})
		c.Animate()
	}
	flow.End()
	return pressed
}

func (s *settings) area(c *ui.Column, id string, value *string, placeholder string, rows int) (changed bool) {
	changed, _ = s.app.Edit("settings/"+id, c.Row(min(max(s.app.FieldHeight(*value, c.W), rows), 12)), value, ui.Field{Placeholder: placeholder, Multiline: true})
	return changed
}

func enabled(look ui.Look, on bool) ui.Look {
	if on {
		return look
	}
	return ui.Disabled
}

// Personas.

type personaForm struct {
	editing                           string // ID
	name, description                 string
	creatingName, creatingDescription string
	failure                           string
}

func (s *settings) drawPersonas(c *ui.Column) {
	a, f := s.app, &s.personas
	c.Heading(m("personas_tab_heading"))
	c.Faint(m("tui_personas_body"))
	c.Faint(m("tui_personas_use"))
	c.Gap(1)
	c.Error(f.failure)
	done := func(then func()) func(error) {
		return func(err error) {
			if err != nil {
				f.failure = problem(err)
				return
			}
			then()
		}
	}
	for i, p := range a.personas {
		id := "settings/persona/" + p.ID
		if f.editing == p.ID {
			stop := func() {
				f.editing = ""
				a.Focus(id + "/edit")
			}
			a.Edit(id+"/name", c.Row(1), &f.name, ui.Field{Placeholder: m("personas_tab_name_placeholder")})
			c.Gap(1)
			s.area(c, "persona/"+p.ID+"/description", &f.description, m("personas_tab_description_placeholder"), 3)
			flow := c.Flow()
			if flow.Button(id+"/save", m("personas_tab_save"), ui.Primary) {
				name, description := strings.TrimSpace(f.name), f.description
				if f.failure = ""; name == "" {
					f.failure = m("personas_tab_name_blank_error")
				} else {
					a.changePersonas(func() error {
						_, err := a.Data.UpdatePersona(p.ID, name, description)
						return err
					}, done(stop))
				}
			}
			if flow.Button(id+"/cancel", m("personas_tab_cancel"), ui.Plain) {
				stop()
			}
			flow.End()
			c.Gap(1)
			continue
		}
		c.Text(a.personaName(p), ui.Style{Color: a.Theme.BaseContent, Bold: true})
		if p.Description != "" {
			c.Faint(p.Description)
		}
		if i == 0 {
			about := m("tui_persona_first")
			if p.AutoName && (a.account == nil || a.account.Profile == nil || a.account.Profile.Username == "") {
				about += " " + m("tui_persona_unnamed")
			}
			c.Faint(about)
		}
		flow := c.Flow()
		if flow.Button(id+"/edit", m("personas_tab_edit"), ui.Plain) {
			f.failure, f.editing, f.name, f.description = "", p.ID, a.personaName(p), p.Description
			a.Forget(id + "/")
			a.Focus(id + "/name")
		}
		if flow.Button(id+"/export", m("personas_tab_export"), ui.Plain) {
			a.saveFile(safeName(a.personaName(p), "persona")+".json", func() ([]byte, error) {
				text, err := a.Data.ExportPersona(p.ID)
				return []byte(text), err
			}, nil).ordered = true
		}
		if flow.Button(id+"/delete", m("personas_tab_delete"), enabled(ui.Danger, len(a.personas) > 1)) {
			f.failure = ""
			a.changePersonas(func() error { return a.Data.DeletePersona(p.ID) }, done(func() {}))
		}
		flow.End()
		c.Gap(1)
	}
	c.Line()
	c.Gap(1)
	c.Heading(m("personas_tab_new_heading"))
	a.Edit("settings/persona-name", c.Row(1), &f.creatingName, ui.Field{Placeholder: m("personas_tab_name_placeholder")})
	c.Gap(1)
	s.area(c, "persona-description", &f.creatingDescription, m("personas_tab_description_placeholder"), 3)
	c.Gap(1)
	name, description := strings.TrimSpace(f.creatingName), strings.TrimSpace(f.creatingDescription)
	create := func(name, description string, then func()) {
		f.failure = ""
		a.changePersonas(func() error {
			_, err := a.Data.CreatePersona(name, description)
			return err
		}, done(then))
	}
	if s.button(c, "persona-create", m("personas_tab_create"), enabled(ui.Primary, name != "")) {
		create(name, description, func() {
			f.creatingName, f.creatingDescription = "", ""
			a.notify(m("tui_persona_created", "name", name), noticeSuccess, noticeTime)
		})
	}
	c.Gap(1)
	c.Heading(m("personas_tab_import_heading"))
	if s.button(c, "persona-import", m("tui_choose_file"), ui.Plain) {
		a.openFile(m("personas_tab_import_heading"), "", []string{".json"}, func(_ string, content []byte) {
			draft, err := data.ParsePersona(string(content))
			if err != nil {
				f.failure = problem(err)
				return
			}
			create(draft.Name, draft.Description, func() {})
		})
	}
}

// General.

func (s *settings) drawGeneral(c *ui.Column) {
	a, p := s.app, s.app.preferences
	c.Faint(m("tui_saved_automatically"))
	c.Gap(1)
	names := ui.ThemeNames()
	labels, selected := make([]string, len(names)), 0
	for i, name := range names {
		labels[i] = string(unicode.ToUpper(rune(name[0]))) + name[1:]
		if name == p.Theme {
			selected = i
		}
	}
	c.Label(m("general_tab_theme_label"))
	flow := c.Flow()
	swatch := flow.Next(4, 1)
	for i, color := range []ui.Color{a.Theme.Primary, a.Theme.Secondary, a.Theme.Accent, a.Theme.Neutral} {
		a.Print(swatch.X+i, swatch.Y, "█", ui.Style{Color: color})
	}
	a.Select("settings/theme", flow.Next(ui.SelectWidth(labels), 1), labels, selected, func(i int) { a.set("theme", names[i]) })
	if flow.Button("settings/theme/previous", "‹", ui.Plain) {
		a.set("theme", names[(selected+len(names)-1)%len(names)])
	}
	a.Explain("settings/theme/previous", m("general_tab_previous_theme"))
	if flow.Button("settings/theme/next", "›", ui.Plain) {
		a.set("theme", names[(selected+1)%len(names)])
	}
	a.Explain("settings/theme/next", m("general_tab_next_theme"))
	flow.End()
	c.Gap(1)

	c.Label(m("general_tab_default_background_label"))
	background := p.DefaultBackground
	if changed, _ := a.Edit("settings/background", c.Row(1), &background, ui.Field{Placeholder: m("general_tab_background_placeholder")}); changed {
		a.set("defaultBackground", background)
	}
	c.Faint(m("general_tab_default_background_hint"))
	c.Gap(1)

	c.Label(m("tui_start_label"))
	starts, places := []string{"", "characters", "chats"}, []string{m("tui_start_last"), m("navbar_nav_characters"), m("navbar_nav_chats")}
	a.Select("settings/start", ui.Rect{X: c.X, Y: c.Y, W: ui.SelectWidth(places), H: 1}, places, max(slices.Index(starts, a.view.Start), 0), func(i int) {
		a.changeView(func(v *viewSettings) { v.Start = starts[i] })
	})
	c.Gap(2)
	vim, blocks := !a.view.PlainKeys, a.view.MovingBlocks
	if c.Checkbox("settings/vim", m("tui_vim_label"), &vim) {
		a.changeView(func(v *viewSettings) { v.PlainKeys = !vim })
	}
	hint := &ui.Column{UI: a.UI, X: c.X + 4, Y: c.Y, W: c.W - 4}
	hint.Faint(m("tui_vim_hint"))
	c.Y = hint.Y
	if c.Checkbox("settings/blocks", m("tui_blocks_label"), &blocks) {
		a.changeView(func(v *viewSettings) { v.MovingBlocks = blocks })
	}
	c.Gap(1)

	opacity := p.ChatOpacity
	c.Label(m("general_tab_opacity_label", "percent", number(opacity)))
	if r := c.Row(1); a.Slider("settings/opacity", ui.Rect{X: r.X, Y: r.Y, W: min(r.W, 46), H: 1}, &opacity, 10, 100, 5) {
		a.set("chatOpacity", opacity)
	}
	c.Faint(m("general_tab_opacity_hint"))
	c.Gap(1)
	nsfw, still := p.ShowNSFW, p.DisableSlideshows
	if c.Checkbox("settings/nsfw", m("general_tab_show_nsfw_label"), &nsfw) {
		a.set("showNsfw", nsfw)
	}
	if c.Checkbox("settings/slideshows", m("general_tab_disable_slideshows_label"), &still) {
		a.set("disableSlideshows", still)
	}
}

// Network.

func (s *settings) loadOwnRelays() {
	a := s.app
	if !a.registered() || s.ownRelaysState != ownRelaysUnknown {
		return
	}
	s.ownRelaysState, s.ownRelaysError = ownRelaysLoading, ""
	fetched(a, a.Social.OwnRelays, func(relays []string, err error) {
		if err != nil {
			s.ownRelaysState, s.ownRelaysError = ownRelaysUnknown, problem(err)
			return
		}
		s.ownRelaysState, s.ownRelays = ownRelaysReady, strings.Join(relays, "\n")
		a.Forget("settings/own-relays")
	})
}

func (s *settings) drawNetwork(c *ui.Column) {
	a := s.app
	c.Heading(m("tui_network_heading"))
	c.Gap(1)
	if choice := a.network; a.drawNetworkChoice(c, &choice) {
		a.setNetwork(choice.Settings)
		if s.ownRelaysError != "" {
			s.loadOwnRelays()
		}
	}
	c.Gap(1)
	c.Line()
	c.Gap(1)

	c.Label(m("network_tab_relays_label"))
	s.area(c, "relays", &s.relays, "", 5)
	c.Faint(m("tui_relays_hint"))
	c.Gap(1)
	if s.saveButton(c, "relays-save", m("network_tab_save"), ui.Primary) {
		a.set("nostrRelays", trimmed(strings.Split(s.relays, "\n")))
		s.savedAt["relays-save"] = time.Now()
		// Once it's saved.
		stored(a, func() (struct{}, error) { return struct{}{}, nil }, func(struct{}, error) {
			a.showAccount(*a.account)
			a.refresh()
		})
	}
	c.Gap(1)
	c.Line()
	c.Gap(1)

	c.Label(m("network_tab_own_relays_label"))
	switch {
	case !a.registered():
		c.Faint(m("network_tab_own_relays_signin_required"))
	case s.ownRelaysState == ownRelaysLoading:
		c.Faint(m("char_list_loading"))
	case s.ownRelaysState == ownRelaysUnknown:
		c.Error(s.ownRelaysError)
		if s.button(c, "own-relays-retry", m("core_retry"), ui.Plain) {
			s.loadOwnRelays()
		}
	default:
		s.area(c, "own-relays", &s.ownRelays, "", 5)
		c.Faint(m("network_tab_own_relays_hint"))
		c.Error(s.ownRelaysError)
		c.Gap(1)
		if s.saveButton(c, "own-relays-save", m("network_tab_save"), enabled(ui.Primary, s.ownRelaysState == ownRelaysReady)) {
			s.ownRelaysState, s.ownRelaysError = ownRelaysSaving, ""
			relays := strings.Split(s.ownRelays, "\n")
			written(a, func(ctx context.Context) (struct{}, error) { return struct{}{}, a.Social.PublishRelays(ctx, relays) }, func(_ struct{}, err error) {
				if s.ownRelaysState = ownRelaysReady; err != nil {
					s.ownRelaysError = problem(err)
					return
				}
				s.savedAt["own-relays-save"] = time.Now()
			})
		}
	}
}

// AI.

func number(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

func parseNumber(text string) (float64, bool) {
	if text = strings.TrimSpace(text); text == "" {
		return 0, true
	}
	n, err := strconv.ParseFloat(text, 64)
	return n, err == nil && n-n == 0 // not infinite or NaN
}

// changeProvider is for changes that affect many settings.
func (s *settings) changeProvider(change func() (*data.Preferences, error)) {
	s.app.changePreferences(nil, func(jsonx.Map[jsontext.Value]) (*data.Preferences, error) { return change() })
	s.app.Forget("settings/ai/")
}

func (s *settings) drawAI(c *ui.Column) {
	a := s.app
	p := a.preferences.Provider
	providers := []data.Provider{data.Ollama, data.HuggingFace, data.OpenRouter, data.OpenAICompatible}
	if p.Provider == data.Browser { // from a backup of the web app
		providers = append(providers, p.Provider)
	}
	names := make([]string, len(providers))
	for i, provider := range providers {
		names[i] = m("ai_tab_provider_" + string(provider))
	}
	c.Faint(m("ai_tab_about"))
	c.Faint(m("tui_saved_automatically"))
	c.Gap(1)
	s.drawSetup(c)
	selected := slices.Index(providers, p.Provider)
	c.Label(m("ai_tab_provider_label"))
	r := c.Row(1)
	r.W = min(r.W, ui.SelectWidth(names))
	a.Select("settings/provider", r, names, selected, func(i int) {
		s.changeProvider(func() (*data.Preferences, error) { return a.Data.SwitchProvider(providers[i]) })
	})
	c.Gap(1)
	if p.Provider != data.Ollama && !p.TOSAgreed {
		s.drawTerms(c, p.Provider)
		return
	}
	text := func(name, label, hint, placeholder string, value string, password bool) {
		c.Label(m(label))
		if changed, _ := a.Edit("settings/ai/"+name, c.Row(1), &value, ui.Field{Placeholder: placeholder, Password: password}); changed {
			a.setProvider(name, value)
		}
		if hint != "" {
			c.Faint(m(hint))
		}
		c.Gap(1)
	}
	switch p.Provider {
	case data.OpenRouter:
		text("apiKey", "ai_tab_openrouter_key_label", "ai_tab_stored_locally", "", p.APIKey, true)
	case data.HuggingFace:
		text("apiKey", "ai_tab_huggingface_key_label", "ai_tab_stored_locally", "", p.APIKey, true)
	case data.Ollama:
		text("baseUrl", "ai_tab_ollama_url_label", "ai_tab_ollama_hint", "", p.BaseURL, false)
	case data.Browser:
	default:
		text("baseUrl", "ai_tab_openai_compatible_url_label", "ai_tab_openai_compatible_url_hint", "https://api.example.com/v1", p.BaseURL, false)
		text("apiKey", "ai_tab_openai_compatible_key_label", "ai_tab_openai_compatible_key_hint", "", p.APIKey, true)
	}
	text("model", "ai_tab_model_label", "", "", p.Model, false)
	s.drawCheck(c)
	c.Gap(1)
	if p.Provider == data.Ollama {
		s.drawNumber(c, "keep_alive_minutes", "ai_tab_ollama_keep_alive_label", p.KeepAliveMinutes, "", true)
		c.Faint(m("ai_tab_ollama_keep_alive_hint"))
		c.Gap(1)
	}
	quick := p.DisableThinking
	if c.Checkbox("settings/ai/thinking", m("ai_tab_disable_thinking_label"), &quick) {
		a.setProvider("disable_thinking", quick)
	}
	c.Faint(m("ai_tab_disable_thinking_hint"))
	c.Gap(1)
	c.Collapse("settings/advanced", m("ai_tab_advanced_heading"), false, func(c *ui.Column) {
		c.Gap(1)
		left := &ui.Column{UI: a.UI, X: c.X, Y: c.Y, W: (c.W - 2) / 2}
		right := &ui.Column{UI: a.UI, X: c.X + left.W + 2, Y: c.Y, W: c.W - left.W - 2}
		for i, field := range []struct {
			name, label string
			value       float64
		}{
			{"temperature", "temperature", p.Temperature}, {"max_tokens", "max_tokens", p.MaxTokens},
			{"context_size", "context_size", p.ContextSize}, {"top_k", "top_k", p.TopK},
			{"top_p", "top_p", p.TopP}, {"min_p", "min_p", p.MinP},
			{"repetition_penalty", "repetition_penalty", p.RepetitionPenalty}, {"frequency_penalty", "frequency_penalty", p.FrequencyPenalty},
			{"request_timeout_seconds", "request_timeout", p.RequestTimeout},
		} {
			into := left
			if i%2 == 1 {
				into = right
			} else {
				left.Y = max(left.Y, right.Y)
				right.Y = left.Y
			}
			hint := "ai_tab_" + field.label + "_hint"
			if field.name == "request_timeout_seconds" {
				hint = "ai_tab_request_timeout_hint"
			}
			s.drawNumber(into, field.name, "ai_tab_"+field.label+"_label", field.value, hint, usable(field.name, p.Provider))
			into.Gap(1)
		}
		c.Y = max(left.Y, right.Y)
		if s.button(c, "reset", m("ai_tab_reset_defaults"), ui.Plain) {
			s.changeProvider(a.Data.ResetSampling)
		}
	})
}

// termsOf has the terms of the companies among the providers.
var termsOf = map[data.Provider]string{
	data.OpenRouter:  "https://openrouter.ai/terms",
	data.HuggingFace: "https://huggingface.co/terms-of-service",
}

// drawTerms says who gets the conversations, which the user has to agree to.
func (s *settings) drawTerms(c *ui.Column, provider data.Provider) {
	a, terms := s.app, termsOf[provider]
	name, agree := m("ai_tab_provider_"+string(provider)), m("ai_tab_understood")
	if terms == "" {
		c.Label(m("ai_tab_sent_to_server"))
	} else {
		c.Label(m("ai_tab_sent_to_company", "provider", name))
		if s.button(c, "terms", terms, ui.Plain) {
			a.openURL(terms)
		}
		agree = m("ai_tab_tos_agree_button", "provider", name)
	}
	c.Gap(1)
	if s.button(c, "tos", agree, ui.Primary) {
		a.setProvider("tosAgreed", true)
	}
}

// usable is whether a setting is sent to a provider.
func usable(name string, provider data.Provider) bool {
	switch name {
	case "top_k":
		return provider == data.Ollama
	case "repetition_penalty":
		return provider == data.Ollama || provider == data.OpenRouter
	case "frequency_penalty":
		return provider != data.Ollama
	}
	return true
}

// drawNumber keeps text that isn't a number while it's being typed.
func (s *settings) drawNumber(c *ui.Column, name, label string, value float64, hint string, usable bool) {
	a, id := s.app, "settings/ai/"+name
	c.Label(m(label))
	if !usable {
		a.Print(c.X+1, c.Y, number(value), ui.Style{Color: a.Theme.Border()})
		c.Gap(1)
		c.Faint(m("ai_tab_not_used"))
		return
	}
	text, known := s.numbers[name]
	if n, ok := parseNumber(text); !known || ok && n != value || !ok && !a.Focused(id) {
		text = number(value)
	}
	r := c.Row(1)
	r.W = min(r.W, 24)
	if changed, _ := a.Edit(id, r, &text, ui.Field{}); changed {
		if n, ok := parseNumber(text); ok {
			a.setProvider(name, n)
		}
	}
	s.numbers[name] = text
	if hint != "" {
		c.Faint(m(hint))
	}
}

// Content.

func (s *settings) drawContent(c *ui.Column) {
	a := s.app
	blocked := a.preferences.BlockedTags
	label := m("content_tab_blocked_tags_label")
	if len(blocked) > 0 {
		label += m("char_form_count_suffix", "count", itoa(len(blocked)))
	}
	c.Collapse("settings/tags", label, false, func(c *ui.Column) {
		c.Gap(1)
		s.picker.draw(c, "settings/tag", blocked, func(tag string) { a.set("blockedTags", toggle(a.preferences.BlockedTags, tag)) })
	})
	if len(blocked) > 0 {
		c.Gap(1)
		flow := c.Flow()
		for _, tag := range blocked {
			if flow.Button("settings/blocked-tag/"+tag, tag+" ✕", ui.Plain) {
				a.set("blockedTags", toggle(blocked, tag))
			}
			a.Explain("settings/blocked-tag/"+tag, m("tui_unblock_tag"))
		}
		flow.End()
	}
	c.Faint(m("tui_blocked_tags_hint"))
	c.Gap(1)
	c.Line()
	c.Gap(1)

	c.Label(m("content_tab_blocked_authors_label"))
	c.Faint(m("tui_blocked_authors_hint"))
	c.Gap(1)
	for _, author := range a.preferences.BlockedAuthors {
		label := m("user_profile_unblock")
		button := ui.Rect{X: c.X + c.W - ui.ButtonWidth(label) - 1, Y: c.Y, W: ui.ButtonWidth(label), H: 1}
		name := ui.Truncate(ui.OneLine(a.browser.author(author)), max(button.X-c.X-20, 8))
		x := c.X + a.Print(c.X, c.Y, name, ui.Style{Color: a.Theme.BaseContent, Bold: true})
		if key := author[:min(8, len(author))] + "…"; key != name {
			a.Print(x+2, c.Y, key, ui.Style{Color: a.Theme.Faint()})
		}
		if a.Button("settings/unblock/"+author, button, label, ui.Plain) {
			a.toggleBlocked(author)
		}
		c.Gap(1)
	}
	a.browser.loadNames()
	if len(a.preferences.BlockedAuthors) == 0 {
		c.Faint(m("content_tab_no_blocked_authors"))
	}
	c.Gap(1)
	r := c.Row(1)
	block := m("user_profile_block")
	button := ui.Rect{X: r.X + r.W - ui.ButtonWidth(block) - 1, Y: r.Y, W: ui.ButtonWidth(block), H: 1}
	r.W = button.X - r.X - 1
	_, entered := a.Edit("settings/block", r, &s.author, ui.Field{Placeholder: m("content_tab_block_author_placeholder"), Submit: true, Brief: true})
	usable := !s.blocking && strings.TrimSpace(s.author) != ""
	if (a.Button("settings/block/add", button, block, enabled(ui.Plain, usable)) || entered) && usable {
		s.blockAuthor()
	}
	c.Error(s.blockError)
}

// blockAuthor blocks who was typed in, by name or key.
func (s *settings) blockAuthor() {
	a, typed := s.app, strings.TrimPrefix(strings.TrimSpace(s.author), "@")
	s.blocking, s.blockError = true, ""
	fetched(a, func(ctx context.Context) (string, error) {
		return a.Social.FindAuthor(ctx, typed)
	}, func(author string, err error) {
		s.blocking = false
		switch {
		case err != nil:
			s.blockError = problem(err)
		case author == "":
			s.blockError = m("content_tab_block_author_unknown", "name", typed)
		default:
			s.author = ""
			if !slices.Contains(a.preferences.BlockedAuthors, author) {
				a.toggleBlocked(author)
			}
		}
	})
}

// Comments.

func (s *settings) loadComments() {
	a := s.app
	if !a.registered() || s.loadingComments {
		return
	}
	s.loadingComments = true
	fetched(a, a.Social.OwnComments, func(comments []*social.Comment, err error) {
		if s.loadingComments = false; err != nil {
			a.notifyError(err)
			return
		}
		s.comments = comments
	})
}

func (s *settings) drawComments(c *ui.Column) {
	a := s.app
	switch {
	case !a.registered():
		c.Faint(m("my_comments_signed_in_required"))
		return
	case len(s.comments) == 0 && s.loadingComments:
		c.Faint(m("my_comments_loading"))
		return
	case len(s.comments) == 0:
		c.Faint(m("my_comments_empty"))
		return
	}
	for _, comment := range s.comments {
		id := "settings/comment/" + comment.ID
		style := ui.Style{Color: a.Theme.BaseContent, Strike: comment.Deleted}
		if comment.Deleted {
			style.Color = a.Theme.Faint()
		}
		c.Faint(messageTime(comment.CreatedAt))
		c.Text(comment.Content, style)
		if comment.Deleted {
			c.Text(m("my_comments_delete_requested"), ui.Style{Color: a.Theme.Faint(), Italic: true})
		}
		flow := c.Flow()
		if flow.Button(id+"/character", m("my_comments_view_character"), ui.Plain) {
			a.menu = nil
			a.visit(route{page: "character", id: comment.CharacterID})
		}
		if !comment.Deleted && flow.Button(id+"/delete", m("my_comments_delete"), ui.Danger) {
			a.askDeleteComment(comment.ID, s.loadComments)
		}
		flow.End()
		c.Gap(1)
	}
}
