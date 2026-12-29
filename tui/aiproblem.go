package tui

import (
	"errors"
	"reflect"
	"strings"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/tui/ui"
)

// aiProblem is why the AI didn't write anything. It's shown until the user
// tries again or changes the settings it depends on.
type aiProblem struct {
	text     string
	details  string // technical, or "" if the text has them
	detailed bool   // they are shown
	blocked  bool   // by the network settings
	provider data.ProviderConfig
	network  network.Settings
}

func (a *App) aiProblem(err error) *aiProblem {
	p := a.preferences.Provider
	out := &aiProblem{details: err.Error(), blocked: network.IsBlocked(err), provider: p, network: a.network.Settings}
	place := p.BaseURL
	service := p.Provider == data.OpenRouter || p.Provider == data.HuggingFace
	if service {
		place = m("ai_tab_provider_" + string(p.Provider))
	}
	found, answer := ai.ProblemOf(err), (*ai.StatusError)(nil)
	switch {
	case out.blocked:
		out.text = m("tui_ai_blocked", "mode", m("tui_network_"+string(a.network.Mode)), "address", place)
	case found == ai.Unauthorized && p.APIKey == "":
		out.text = m("tui_ai_no_key", "address", place)
	case found == ai.Unauthorized:
		out.text = m("tui_ai_wrong_key", "address", place)
	case strings.TrimSpace(p.Model) == "" && errors.As(err, &answer):
		out.text = m("tui_ai_model_missing")
	case found == ai.NoModel:
		out.text = m("tui_ai_model_unknown", "address", place, "model", p.Model)
		if p.Provider == data.Ollama {
			out.text += " " + m("tui_ai_model_install", "model", p.Model)
		}
	case found == ai.WrongAddress:
		out.text = m("tui_ai_wrong_address", "address", place)
	case found == ai.Unreachable && service:
		out.text = m("tui_ai_service_unreachable", "address", place)
	case found == ai.Unreachable:
		out.text = m("tui_ai_unreachable", "address", place)
	default:
		out.text, out.details = problem(err), ""
	}
	return out
}

// problemIn returns what is wrong in a chat, or nil.
func (a *App) problemIn(chatID string) *aiProblem {
	p := a.chatErrors[chatID]
	if p != nil && (p.network != a.network.Settings || !reflect.DeepEqual(p.provider, a.preferences.Provider)) {
		delete(a.chatErrors, chatID)
		return nil
	}
	return p
}

func (p *aiProblem) lines(t *ui.Theme, width int) []ui.Line {
	lines := ui.Wrap([]ui.Span{{Text: p.text, Style: ui.Style{Color: t.Error}}}, width)
	if p.detailed {
		lines = append(lines, ui.Wrap([]ui.Span{{Text: p.details, Style: ui.Style{Color: t.Faint()}}}, width)...)
	}
	return lines
}

// height includes the buttons.
func (p *aiProblem) height(t *ui.Theme, width int) int { return len(p.lines(t, width)) + 1 }

func (p *aiProblem) draw(a *App, c *ui.Column) {
	for _, line := range p.lines(a.Theme, c.W) {
		a.PrintLine(c.X, c.Y, line)
		c.Y++
	}
	flow := c.Flow()
	if flow.Button("chat/problem/settings", p.settings(), ui.Primary) {
		p.open(a)
	}
	if p.details != "" && flow.Button("chat/problem/details", m("tui_ai_details"), ui.Plain) {
		p.detailed = !p.detailed
	}
	flow.End()
}

// settings is the name of the ones that can help.
func (p *aiProblem) settings() string {
	if p.blocked {
		return m("tui_network_settings")
	}
	return m("tui_key_ai_settings")
}

func (p *aiProblem) open(a *App) {
	a.Focus(composerID) // for later, as the button may be gone
	if p.blocked {
		a.openSettings("network")
	} else {
		a.openSettings("ai")
	}
}
