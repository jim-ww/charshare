package ui

import "testing"

func TestReadable(t *testing.T) {
	for _, theme := range themes() {
		c := &theme.Colors
		if contrast(c.BaseContent, c.Base200) < minContrast {
			t.Logf("%s has a low contrast itself", theme.Name)
			continue
		}
		for name, color := range map[string]Color{"success": c.Success, "warning": c.Warning, "error": c.Error, "primary": c.Primary, "accent": c.Accent, "faint": c.Faint()} {
			got := c.Readable(color, c.Base200)
			if contrast(got, c.Base200) < minContrast {
				t.Errorf("%s: %s can't be read", theme.Name, name)
			}
			if contrast(color, c.Base200) >= minContrast && got != color {
				t.Errorf("%s: %s was changed without need", theme.Name, name)
			}
		}
	}
	if got := contrast(Color{}, Color{255, 255, 255}); got < 20.9 || got > 21.1 {
		t.Errorf("black on white is %v", got)
	}
}
