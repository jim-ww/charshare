package tui

import (
	"charshare/core/network"
	"charshare/tui/ui"
)

// drawNetworkChoice lets the user decide what may leave their computer.
func (a *App) drawNetworkChoice(c *ui.Column) {
	settings := a.network.Settings
	for _, mode := range []network.Mode{network.Offline, network.Download, network.Full} {
		if c.Radio("network/"+string(mode), m("tui_network_"+string(mode)), a.network.Chosen && settings.Mode == mode) {
			settings.Mode = mode
			a.setNetwork(settings)
		}
		inside := &ui.Column{UI: a.UI, X: c.X + 4, Y: c.Y, W: c.W - 4}
		inside.Faint(m("tui_network_" + string(mode) + "_hint"))
		if mode == network.Download && a.network.Chosen && settings.Mode == mode {
			inside.Gap(1)
			if inside.Checkbox("network/remote-ai", m("tui_network_remote_ai"), &settings.RemoteAI) {
				a.setNetwork(settings)
			}
		}
		c.Y = inside.Y + 1
	}
	c.Faint(m("tui_network_ai_hint"))
}

// networkDialog asks on the first start. Until then the app is offline.
type networkDialog struct{ app *App }

func (d *networkDialog) draw() {
	a := d.app
	a.Modal("network", 76, 30, func(c *ui.Column) {
		c.Heading(m("tui_network_heading"))
		c.Faint(m("tui_network_body"))
		c.Gap(1)
		a.drawNetworkChoice(c)
		c.Gap(1)
		look := ui.Primary
		if !a.network.Chosen {
			look = ui.Disabled
		}
		flow := c.Flow()
		if flow.Button("network/done", m("tui_network_continue"), look) {
			a.close(d)
			a.FocusHome()
		}
		flow.End()
	})
}
