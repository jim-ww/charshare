// Command pack-themes writes the colors of the web app's daisyUI themes for the
// TUI. Run it in the repository after updating daisyUI:
//
//	go run ./cmd/pack-themes > tui/ui/themes.json
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

var (
	list  = regexp.MustCompile(`(?s)DAISYUI_THEMES = \[(.*?)\]`)
	name  = regexp.MustCompile(`["']([a-z]+)["']`)
	color = regexp.MustCompile(`--color-([a-z0-9-]+): oklch\(([\d.]+)% ([\d.]+) ([\d.]+)\)`)
)

func number(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		log.Fatal(err)
	}
	return f
}

// hex converts from OKLCH, clipping colors that sRGB doesn't have.
func hex(l, c, h float64) string {
	a, b := c*math.Cos(h*math.Pi/180), c*math.Sin(h*math.Pi/180)
	x := math.Pow(l+0.3963377774*a+0.2158037573*b, 3)
	y := math.Pow(l-0.1055613458*a-0.0638541728*b, 3)
	z := math.Pow(l-0.0894841775*a-1.2914855480*b, 3)
	channel := func(v float64) int {
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		return int(math.Round(255 * min(max(v, 0), 1)))
	}
	return fmt.Sprintf("#%02x%02x%02x",
		channel(4.0767416621*x-3.3077115913*y+0.2309699292*z),
		channel(-1.2684380046*x+2.6097574011*y-0.3413193965*z),
		channel(-0.0041960863*x-0.7034186147*y+1.7076147010*z))
}

type theme struct {
	Name   string            `json:"name"`
	Colors map[string]string `json:"colors"`
}

func main() {
	source, err := os.ReadFile("frontend/src/lib/types/preferences.ts")
	if err != nil {
		log.Fatal(err)
	}
	var themes []theme
	for _, m := range name.FindAllSubmatch(list.FindSubmatch(source)[1], -1) {
		t := theme{string(m[1]), map[string]string{}}
		css, err := os.ReadFile(filepath.Join("frontend/node_modules/daisyui/theme", t.Name+".css"))
		if err != nil {
			log.Fatal(err)
		}
		for _, c := range color.FindAllStringSubmatch(string(css), -1) {
			t.Colors[c[1]] = hex(number(c[2])/100, number(c[3]), number(c[4]))
		}
		if len(t.Colors) != 20 {
			log.Fatalf("%s has %d readable colors", t.Name, len(t.Colors))
		}
		themes = append(themes, t)
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "\t")
	if err := out.Encode(themes); err != nil {
		log.Fatal(err)
	}
}
