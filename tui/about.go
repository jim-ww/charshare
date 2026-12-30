package tui

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"image"

	"charshare/tui/legal"
	"charshare/tui/ui"
)

const (
	repoURL    = "https://github.com/jim-ww/charshare"
	xmrAddress = "83YGRqP8uHed6NeegZQeX9ccCxbzoRHHEEi7pTwk4aqdJZEVXXA6NWtetnsEM2v33zFBBt3Rp6DNhU9qhJEGPspU14yN8t7"
)

//go:embed logo.png
var logo []byte

// aboutPage has what is worth keeping of the web app's landing page.
type aboutPage struct {
	app      *App
	loading  bool
	logo     *ui.Picture // nil until it's decoded
	provider int
	topic    int
}

func (p *aboutPage) leave() {}

func (p *aboutPage) draw(r ui.Rect) {
	a := p.app
	a.Scroll("about", r, false, func(c *ui.Column) {
		w := min(c.W-2, 100)
		c.X, c.W = c.X+(c.W-w)/2, w
		center := func(text string, s ui.Style) {
			for _, line := range ui.Wrap([]ui.Span{{Text: text, Style: s}}, min(w, 80)) {
				width := 0
				for _, span := range line {
					width += ui.Width(span.Text)
				}
				a.PrintLine(c.X+(w-width)/2, c.Y, line)
				c.Y++
			}
		}
		normal, faint := ui.Style{Color: a.Theme.BaseContent}, ui.Style{Color: a.Theme.Faint()}
		title := normal
		title.Bold = true
		buttons := func(width int) *ui.Flow {
			middle := &ui.Column{UI: a.UI, X: c.X + max((w-width)/2, 0), Y: c.Y, W: min(width, w)}
			return middle.Flow()
		}

		if !p.loading {
			p.loading = true
			fetched(a, func(context.Context) (*ui.Picture, error) {
				decoded, _, err := image.Decode(bytes.NewReader(logo))
				if err != nil {
					return nil, err
				}
				return ui.NewPicture(decoded), nil
			}, func(picture *ui.Picture, _ error) { a.about.logo = picture })
		}
		c.Gap(1)
		const logoHeight = 8
		width := int(logoHeight * a.CellRatio())
		if p.logo != nil {
			a.Image(ui.Rect{X: c.X + (w-width)/2, Y: c.Y, W: width, H: logoHeight}, p.logo, false, a.Theme.Base100)
		}
		c.Gap(logoHeight + 1)
		center("Charshare", title)
		center(m("landing_hero_title"), faint)
		c.Gap(2)

		center(m("landing_getting_started_heading"), title)
		center(m("landing_getting_started_body"), faint)
		c.Gap(1)
		providers := []struct {
			name  string
			steps int
		}{{"huggingface", 4}, {"openrouter", 5}, {"ollama", 5}}
		var labels []string
		for _, provider := range providers {
			labels = append(labels, m("landing_provider_"+provider.name+"_label"))
		}
		p.provider = c.Tabs("about/provider", labels, p.provider)
		c.Gap(1)
		for i := range providers[p.provider].steps {
			key := fmt.Sprintf("landing_provider_%s_step%d", providers[p.provider].name, i+1)
			switch key { // which are about the web app
			case "landing_provider_huggingface_step4":
				key = "tui_landing_huggingface_step4"
			case "landing_provider_openrouter_step2":
				key = "tui_landing_openrouter_step2"
			case "landing_provider_openrouter_step5":
				key = "tui_landing_openrouter_step5"
			}
			c.Faint(fmt.Sprintf("%d. %s", i+1, m(key)))
		}
		c.Gap(2)

		center(m("landing_how_it_works_heading"), title)
		center(m("landing_how_it_works_body"), faint)
		c.Gap(1)
		topics := []string{"architecture", "identity", "selfhost", "license"}
		labels = nil
		for _, topic := range topics {
			labels = append(labels, m("landing_tech_"+topic+"_label"))
		}
		p.topic = c.Tabs("about/topic", labels, p.topic)
		c.Gap(1)
		c.Heading(m("landing_tech_" + topics[p.topic] + "_heading"))
		c.Faint(m("landing_tech_" + topics[p.topic] + "_body"))
		c.Gap(2)

		center(m("landing_support_heading"), title)
		center(m("landing_support_body"), faint)
		c.Gap(1)
		center(m("landing_xmr_label"), faint)
		center(xmrAddress, normal)
		copy := m("landing_copy_address")
		if buttons(ui.ButtonWidth(copy)).Button("about/copy", copy, ui.Plain) {
			a.Copy(xmrAddress)
			a.notify(m("landing_copied"), noticeSuccess, noticeTime)
		}
		c.Gap(2)
		c.Line()
		links := []struct {
			label string
			do    func()
		}{
			{m("landing_footer_github"), func() { a.openURL(repoURL) }},
			{m("landing_footer_license"), func() { a.visit(route{page: "license"}) }},
			{m("landing_footer_legal"), func() { a.visit(route{page: "legal"}) }},
		}
		width = 0
		for _, link := range links {
			width += ui.ButtonWidth(link.label) + 1
		}
		flow := buttons(width)
		for _, link := range links {
			if flow.Button("about/"+link.label, link.label, ui.Ghost) {
				link.do()
			}
		}
		c.Gap(2)
	})
}

// textPage has the legal texts.
type textPage struct {
	app  *App
	name string
}

func (p *textPage) leave() { p.app.ScrollToStart("text") }

func (p *textPage) draw(r ui.Rect) {
	a := p.app
	a.Scroll("text", r, false, func(c *ui.Column) {
		w := min(c.W-2, 90)
		c.X, c.W = c.X+(c.W-w)/2, w
		c.Gap(1)
		if p.name == "license" {
			c.Heading(m("legal_license_heading"))
			c.Gap(1)
			c.Label(legal.License)
			c.Gap(1)
			c.Heading(m("legal_license_assets_heading"))
			c.Gap(1)
			c.Label(legal.AssetsLicense)
			c.Gap(1)
			if c.Flow().Button("text/back", m("legal_back_legal"), ui.Plain) {
				a.visit(route{page: "legal"})
			}
			c.Gap(2)
			return
		}
		c.Heading(m("legal_heading"))
		for _, part := range []string{"software_not_service", "no_moderation", "your_responsibility", "third_party"} {
			c.Gap(1)
			c.Heading(m("legal_" + part + "_heading"))
			c.Label(m("legal_" + part + "_body"))
		}
		c.Gap(1)
		c.Heading(m("legal_no_warranty_heading"))
		c.Label(m("legal_no_warranty_body_before") + " " + m("legal_no_warranty_license_link") + m("legal_no_warranty_body_after"))
		c.Gap(1)
		flow := c.Flow()
		if flow.Button("text/license", m("legal_license_heading"), ui.Plain) {
			a.visit(route{page: "license"})
		}
		if flow.Button("text/about", "← "+m("tui_about"), ui.Plain) {
			a.visit(route{page: "about"})
		}
		flow.End()
		c.Gap(1)
	})
}
