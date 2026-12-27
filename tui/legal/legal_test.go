package legal

import (
	"os"
	"testing"
)

func TestCopies(t *testing.T) {
	for name, text := range map[string]string{"LICENSE": License, "LICENSE-ASSETS": AssetsLicense} {
		original, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		if string(original) != text {
			t.Errorf("%s differs from the one in the project's folder", name)
		}
	}
}
