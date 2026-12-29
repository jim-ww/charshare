package ui

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"sync"

	"github.com/gdamore/tcell/v3"
)

type Color struct{ R, G, B uint8 }

func (c *Color) UnmarshalText(text []byte) error {
	_, err := fmt.Sscanf(string(text), "#%02x%02x%02x", &c.R, &c.G, &c.B)
	return err
}

func (c Color) tcell() tcell.Color {
	return tcell.NewRGBColor(int32(c.R), int32(c.G), int32(c.B))
}

// Mix blends in part of another color, from 0 to 1.
func (c Color) Mix(other Color, part float64) Color {
	mix := func(a, b uint8) uint8 { return uint8(float64(a)*(1-part) + float64(b)*part + 0.5) }
	return Color{mix(c.R, other.R), mix(c.G, other.G), mix(c.B, other.B)}
}

// Theme has the colors of a daisyUI theme.
type Theme struct {
	Base100          Color `json:"base-100"`
	Base200          Color `json:"base-200"`
	Base300          Color `json:"base-300"`
	BaseContent      Color `json:"base-content"`
	Primary          Color `json:"primary"`
	PrimaryContent   Color `json:"primary-content"`
	Secondary        Color `json:"secondary"`
	SecondaryContent Color `json:"secondary-content"`
	Accent           Color `json:"accent"`
	AccentContent    Color `json:"accent-content"`
	Neutral          Color `json:"neutral"`
	NeutralContent   Color `json:"neutral-content"`
	Info             Color `json:"info"`
	InfoContent      Color `json:"info-content"`
	Success          Color `json:"success"`
	SuccessContent   Color `json:"success-content"`
	Warning          Color `json:"warning"`
	WarningContent   Color `json:"warning-content"`
	Error            Color `json:"error"`
	ErrorContent     Color `json:"error-content"`
}

// Faint is for less important text.
func (t *Theme) Faint() Color { return t.BaseContent.Mix(t.Base100, 0.4) }

// Border is for lines around things.
func (t *Theme) Border() Color { return t.BaseContent.Mix(t.Base100, 0.75) }

// Readable returns a color for text on a background: the given one, mixed with
// that of normal text as far as it takes to make it stand out.
func (t *Theme) Readable(c, background Color) Color {
	for part := 0.0; part < 1; part += 0.1 {
		if mixed := c.Mix(t.BaseContent, part); contrast(mixed, background) >= minContrast {
			return mixed
		}
	}
	return t.BaseContent
}

const minContrast = 4.5 // as WCAG recommends

func contrast(a, b Color) float64 {
	luminance := func(c Color) float64 {
		linear := func(v uint8) float64 {
			if s := float64(v) / 255; s > 0.04045 {
				return math.Pow((s+0.055)/1.055, 2.4)
			} else {
				return s / 12.92
			}
		}
		return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

//go:embed themes.json
var packedThemes []byte

type namedTheme struct {
	Name   string `json:"name"`
	Colors Theme  `json:"colors"`
}

var themes = sync.OnceValue(func() (all []namedTheme) {
	if err := json.Unmarshal(packedThemes, &all); err != nil {
		panic(err)
	}
	return all
})

func ThemeNames() (names []string) {
	for _, t := range themes() {
		names = append(names, t.Name)
	}
	return names
}

// FindTheme returns the theme with a name, or the first one.
func FindTheme(name string) *Theme {
	all := themes()
	for i := range all {
		if all[i].Name == name {
			return &all[i].Colors
		}
	}
	return &all[0].Colors
}
