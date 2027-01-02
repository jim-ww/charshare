package tui

import (
	"errors"
	"reflect"
	"regexp"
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
	here     string // the same, for in the AI settings
	command  string // that may help
	details  string // technical, or "" if the text has them
	detailed bool   // they are shown
	blocked  bool   // by the network settings
	provider data.ProviderConfig
	network  network.Settings
}

func (a *App) aiProblem(err error) *aiProblem { return a.aiProblemWith(a.preferences.Provider, err) }

func (a *App) aiProblemWith(p data.ProviderConfig, err error) *aiProblem {
	out := &aiProblem{details: err.Error(), blocked: network.IsBlocked(err), provider: p, network: a.network.Settings}
	place := p.BaseURL
	service := p.Provider == data.OpenRouter || p.Provider == data.HuggingFace
	if service {
		place = m("ai_tab_provider_" + string(p.Provider))
	}
	found, answer := ai.ProblemOf(err), (*ai.StatusError)(nil)
	say := func(name string) {
		what := m(name, "address", place, "model", p.Model) + " "
		out.text, out.here = what+m(name+"_fix"), what+m(name+"_here")
	}
	switch {
	case out.blocked:
		out.text = m("tui_ai_blocked", "mode", m("tui_network_"+string(a.network.Mode)), "address", place)
		out.here = out.text
	case found == ai.Unauthorized && p.APIKey == "":
		say("tui_ai_no_key")
	case found == ai.Unauthorized:
		say("tui_ai_wrong_key")
	case strings.TrimSpace(p.Model) == "" && errors.As(err, &answer):
		say("tui_ai_model_missing")
	case found == ai.NoModel:
		say("tui_ai_model_unknown")
		if out.command = pullCommand(p); out.command != "" {
			install := " " + m("ai_error_model_install", "command", out.command)
			out.text, out.here = out.text+install, out.here+install
		}
	case found == ai.WrongAddress:
		say("tui_ai_wrong_address")
	case found == ai.Unreachable && service:
		say("tui_ai_service_unreachable")
	case found == ai.Unreachable:
		say("tui_ai_unreachable")
	default:
		out.text, out.details = problem(err), ""
		out.here = out.text
	}
	return out
}

var modelName = regexp.MustCompile(`^[\w][\w.:/-]*$`)

// pullCommand downloads the chosen model, or is "" if none can.
func pullCommand(p data.ProviderConfig) string {
	if model := strings.TrimSpace(p.Model); p.Provider == data.Ollama && modelName.MatchString(model) {
		return "ollama pull " + model
	}
	return ""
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
	look := ui.Primary
	if !p.blocked && !a.preferences.AIConfigured {
		if flow.Button("chat/problem/setup", m("ai_setup_button"), look) {
			a.openAISetup()
		}
		look = ui.Plain
	}
	if flow.Button("chat/problem/settings", p.settings(), look) {
		p.open(a)
	}
	if p.command != "" && flow.Button("chat/problem/command", m("ai_copy_command"), ui.Plain) {
		a.copyText(p.command)
	}
	if p.details != "" && flow.Button("chat/problem/details", m("ai_error_details"), ui.Plain) {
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
