package tui

import (
	"slices"
	"strings"
	"sync"

	"charshare/core/tags"
	"charshare/tui/ui"
)

var predefinedTags = sync.OnceValue(tags.Predefined)

// tagPicker offers tags to choose from, and lets the user write other ones.
type tagPicker struct {
	category string // or "" for all
	all      bool   // not only the most popular ones
	custom   string
}

const fewTags = 16

// draw shows the tags. Selected ones with "-" before them are left out of a
// search.
func (p *tagPicker) draw(c *ui.Column, id string, selected []string, toggle func(string)) {
	known := predefinedTags()
	var categories []string
	for _, tag := range known {
		if !slices.Contains(categories, tag.Type) {
			categories = append(categories, tag.Type)
		}
	}
	shown := known
	filter := func(keep func(tags.Tag) bool) {
		shown = nil
		for _, tag := range known {
			if keep(tag) {
				shown = append(shown, tag)
			}
		}
	}
	// Typing filters by name, or lists a category that is written out. After a
	// comma comes another tag.
	typed := strings.ToLower(strings.TrimSpace(p.custom[strings.LastIndexByte(p.custom, ',')+1:]))
	names := tags.Split(p.custom)
	switch {
	case slices.Contains(categories, typed):
		filter(func(tag tags.Tag) bool { return tag.Type == typed })
	case typed != "":
		filter(func(tag tags.Tag) bool { return strings.Contains(tag.Name, typed) })
	case p.category != "":
		filter(func(tag tags.Tag) bool { return tag.Type == p.category })
	case !p.all:
		shown = known[:min(fewTags, len(known))]
	}

	end := c.Group(id + "/list")
	chip := func(flow *ui.Flow, name, about string) {
		look, label := ui.Plain, name
		switch {
		case slices.Contains(selected, name):
			look, label = ui.Primary, "✓ "+name
		case slices.Contains(selected, "-"+name):
			look, label = ui.Danger, m("tag_carousel_left_out", "tag", name)
		}
		if flow.Button(id+"/tag/"+name, label, look) {
			toggle(name)
		}
		if about != "" {
			c.Explain(id+"/tag/"+name, about)
		}
	}
	var hidden []string
	for _, name := range selected {
		name = strings.TrimPrefix(name, "-")
		if !slices.ContainsFunc(shown, func(tag tags.Tag) bool { return tag.Name == name }) {
			hidden = append(hidden, name)
		}
	}
	if len(hidden) > 0 {
		flow := c.Flow()
		label := m("tag_carousel_your_tags")
		place := flow.Next(ui.Width(label), 1)
		c.Print(place.X, place.Y, label, ui.Style{Color: c.Theme.Faint()})
		for _, name := range hidden {
			chip(flow, name, "")
		}
		flow.End()
		c.Gap(1)
	}

	flow := c.Flow()
	flow.Space = 0
	category := func(name, label string) {
		look := ui.Ghost
		if p.category == name {
			look = ui.Selected
		}
		if flow.Button(id+"/category/"+name, label, look) {
			if p.category == name {
				name = ""
			}
			p.category, p.custom = name, ""
		}
	}
	category("", m("tag_carousel_category_all"))
	for _, name := range categories {
		category(name, m("tag_carousel_category_"+name))
	}
	flow.End()
	c.Gap(1)

	flow = c.Flow()
	for _, tag := range shown {
		chip(flow, tag.Name, tag.Description)
	}
	flow.End()
	if len(shown) > 0 {
		c.Gap(1)
	}

	end()
	flow = c.Flow()
	field := flow.Next(min(24, c.W), 1)
	_, entered := c.Edit(id+"/custom", field, &p.custom, ui.Field{Placeholder: m("tag_carousel_custom_placeholder"), Submit: true, Brief: true})
	look := ui.Plain
	if len(names) == 0 {
		look = ui.Disabled
	}
	if (flow.Button(id+"/add", m("tag_carousel_custom_add"), look) || entered) && len(names) > 0 {
		for _, name := range names {
			if !slices.Contains(selected, name) {
				toggle(name)
			}
		}
		p.custom = ""
	}
	if p.category == "" && typed == "" && len(known) > fewTags {
		label := m("tag_carousel_show_all", "count", itoa(len(known)))
		if p.all {
			label = m("tag_carousel_show_less")
		}
		if flow.Button(id+"/all", label, ui.Ghost) {
			p.all = !p.all
		}
	}
	flow.End()
}
