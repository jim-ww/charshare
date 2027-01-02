package tui

import (
	"context"

	"charshare/core/ai"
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
		fetched(a, func(ctx context.Context) (struct{}, error) {
			if err := a.AI.Check(ctx, provider); err != nil {
				return struct{}{}, err
			}
			return struct{}{}, a.AI.Worked()
		}, func(_ struct{}, err error) {
			if check.running, check.done, check.err = false, true, err; err == nil {
				a.aiWorked()
			}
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

// drawSetup offers help, and to undo what it has done.
func (s *settings) drawSetup(c *ui.Column) {
	a := s.app
	guide, label, look := "ai_setup_change_guide", "ai_setup_change", ui.Plain
	if a.aiNeeded {
		guide, label, look = "ai_setup_guide", "ai_setup_button", ui.Primary
	}
	c.Label(m(guide))
	flow := c.Flow()
	if flow.Button("settings/ai/setup", m(label), look) {
		a.openAISetup()
	}
	if s.engine.Erasable && !a.setup.downloading() && flow.Button("settings/ai/erase", m("ai_tab_erase_engine")+"…", ui.Plain) {
		a.ask(m("ai_tab_erase_engine"), m("ai_tab_erase_engine_confirm"), m("ai_tab_erase_engine"), true, a.eraseEngine)
	}
	flow.End()
	c.Gap(1)
}

func (s *settings) loadEngine() {
	a := s.app
	if a.platform.Engine == nil {
		return
	}
	fetched(a, a.platform.Engine.Status, func(status ai.EngineStatus, err error) {
		if err == nil {
			s.engine = status
		}
	})
}
