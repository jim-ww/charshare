package tui

import (
	"context"

	"charshare/core/data"
	"charshare/core/network"
	"charshare/tui/ui"
)

// aiCheck is a test of the connection to the AI server.
type aiCheck struct {
	about   aiTarget
	running bool
	done    bool
	err     error
	details bool // are shown
}

// aiTarget is what the result of a test depends on.
type aiTarget struct {
	provider            data.Provider
	address, key, model string
	allowed             network.Settings
}

func (a *App) aiTarget() aiTarget {
	p := a.preferences.Provider
	return aiTarget{p.Provider, p.BaseURL, p.APIKey, p.Model, a.network.Settings}
}

func (s *settings) drawCheck(c *ui.Column) {
	a := s.app
	if about := a.aiTarget(); s.check.about != about { // it has changed since
		s.check = &aiCheck{about: about}
	}
	check := s.check
	label := m("ai_tab_test")
	if check.running {
		label = m("ai_tab_testing")
	}
	if s.button(c, "ai/test", label, enabled(ui.Plain, !check.running)) {
		check.running, check.done = true, false
		provider := a.preferences.Provider
		fetched(a, func(ctx context.Context) (struct{}, error) { return struct{}{}, a.AI.Check(ctx, provider) }, func(_ struct{}, err error) {
			check.running, check.done, check.err = false, true, err
		})
	}
	if !check.done {
		return
	}
	if check.err == nil {
		c.Text("✓ "+m("ai_tab_test_ok"), ui.Style{Color: a.Theme.Readable(a.Theme.Success, a.Theme.Base100)})
		return
	}
	failure := a.aiProblem(check.err) // as in chats
	c.Error(failure.here)
	flow := c.Flow()
	if failure.blocked && flow.Button("settings/ai/network", failure.settings(), ui.Plain) {
		s.show("network")
	}
	if failure.command != "" && flow.Button("settings/ai/command", m("ai_copy_command"), ui.Plain) {
		a.copyText(failure.command)
	}
	if failure.details != "" && flow.Button("settings/ai/details", m("ai_error_details"), ui.Plain) {
		check.details = !check.details
	}
	flow.End()
	if check.details {
		c.Faint(ui.Truncate(ui.OneLine(failure.details), 240))
	}
}

// drawSetup says how to get an AI for people who don't have one.
func (s *settings) drawSetup(c *ui.Column) {
	a := s.app
	if s.check.about == a.aiTarget() && s.check.done && s.check.err == nil {
		return // it works
	}
	c.Label(m("ai_tab_setup_heading"))
	c.Faint("1. " + m("ai_tab_setup_install"))
	inside := &ui.Column{UI: a.UI, X: c.X + 3, Y: c.Y, W: c.W - 3}
	if s.button(inside, "ai/ollama", m("ai_tab_setup_site"), ui.Plain) {
		a.openURL("https://ollama.com/download")
	}
	c.Y = inside.Y
	if command := pullCommand(a.preferences.Provider); command == "" {
		c.Faint("2. " + m("ai_tab_setup_model"))
	} else {
		c.Faint("2. " + m("ai_tab_setup_pull"))
		inside.Y = c.Y
		flow := inside.Flow()
		flow.Badge(command, a.Theme.BaseContent, a.Theme.Base300)
		if flow.Button("settings/ai/pull", m("ai_copy_command"), ui.Plain) {
			a.copyText(command)
		}
		flow.End()
		c.Y = inside.Y
	}
	c.Faint("3. " + m("ai_tab_setup_test"))
	c.Gap(1)
}
