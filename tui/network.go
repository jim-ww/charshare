package tui

import (
	"charshare/core/network"
	"charshare/tui/ui"
)

// drawNetworkChoice lets the user decide what may leave their computer. It
// returns whether they changed the choice.
func (a *App) drawNetworkChoice(c *ui.Column, choice *networkSettings) (changed bool) {
	for _, mode := range []network.Mode{network.Offline, network.Download, network.Full} {
		selected, id := choice.Chosen && choice.Mode == mode, "network/"+string(mode)
		picked := c.Radio(id, m("tui_network_"+string(mode)), selected)
		inside := &ui.Column{UI: a.UI, X: c.X + 4, Y: c.Y, W: c.W - 4}
		inside.Faint(m("tui_network_" + string(mode) + "_hint"))
		if a.Clicked(ui.Rect{X: c.X, Y: c.Y, W: c.W, H: inside.Y - c.Y}) {
			a.Focus(id)
			picked = !selected
		}
		if picked {
			choice.Mode, choice.Chosen, changed = mode, true, true
		}
		if mode == network.Download && choice.Chosen && choice.Mode == mode {
			inside.Gap(1)
			changed = inside.Checkbox("network/remote-ai", m("tui_network_remote_ai"), &choice.RemoteAI) || changed
		}
		c.Y = inside.Y + 1
	}
	c.Faint(m("tui_network_ai_hint"))
	return changed
}

// networkDialog asks on the first start. Until then the app is offline.
type networkDialog struct {
	app    *App
	choice networkSettings // used once the user continues
}

func (d *networkDialog) draw() {
	a := d.app
	a.Modal("network", 76, max(a.ScrollHeight("network/scroll"), 20)+2, func(c *ui.Column) {
		c.Heading(m("tui_network_heading"))
		c.Faint(m("tui_network_body"))
		if a.Screen().H > 24 { // it just fits
			c.Gap(1)
		}
		a.drawNetworkChoice(c, &d.choice)
		c.Gap(1)
		look := ui.Primary
		if !d.choice.Chosen {
			look = ui.Disabled
		}
		flow := c.Flow()
		if flow.Button("network/done", m("tui_network_continue"), look) {
			a.close(d)
			a.FocusHome()
			a.setNetwork(d.choice.Settings)
		}
		flow.End()
	})
}
