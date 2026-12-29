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
	label := m("tui_ai_test")
	if check.running {
		label = m("tui_ai_testing")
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
		c.Text("✓ "+m("tui_ai_test_ok"), ui.Style{Color: a.Theme.Readable(a.Theme.Success, a.Theme.Base100)})
		return
	}
	failure := a.aiProblem(check.err) // as in chats
	c.Error(failure.text)
	if failure.blocked && s.button(c, "ai/network", failure.settings(), ui.Plain) {
		s.show("network")
	}
	c.Faint(ui.Truncate(ui.OneLine(failure.details), 240))
}
