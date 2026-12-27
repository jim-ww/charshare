// Command core-defaults prints the constants that the web app needs before the
// core is loaded.
package main

import (
	"log"
	"os"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/languages"
	"charshare/core/tags"
)

func main() {
	out, err := jsonx.MarshalIndent(struct {
		Preferences  *data.Preferences    `json:"preferences"`
		SystemPrompt string               `json:"systemPrompt"`
		Tags         []tags.Tag           `json:"tags"`
		Languages    []languages.Language `json:"languages"`
	}{data.DefaultPreferences(), ai.DefaultSystemPrompt, tags.Predefined(), languages.All})
	if err != nil {
		log.Fatal(err)
	}
	os.Stdout.Write(append(out, '\n'))
}
