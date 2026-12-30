// Package messages has the texts of the web app, which the TUI shares.
package messages

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed en.json
var english []byte

var texts = sync.OnceValue(func() map[string]string {
	var out map[string]string
	if err := json.Unmarshal(english, &out); err != nil {
		panic(err)
	}
	return out
})

// Get returns a text, with each {name} replaced by the value that follows the
// name in args. It returns the key if there is no such text.
func Get(key string, args ...string) string {
	text, ok := texts()[key]
	if !ok {
		return key
	}
	if len(args) == 0 {
		return text
	}
	for i := 0; i+1 < len(args); i += 2 {
		args[i] = "{" + args[i] + "}"
	}
	return strings.NewReplacer(args...).Replace(text)
}
