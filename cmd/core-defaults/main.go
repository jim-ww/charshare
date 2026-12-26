// Command core-defaults prints the default preferences, for the web app to
// show until the saved ones are loaded.
package main

import (
	"log"
	"os"

	"charshare/core/data"
	"charshare/core/jsonx"
)

func main() {
	out, err := jsonx.MarshalIndent(data.DefaultPreferences())
	if err != nil {
		log.Fatal(err)
	}
	os.Stdout.Write(append(out, '\n'))
}
