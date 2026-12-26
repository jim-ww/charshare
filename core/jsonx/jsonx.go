// Package jsonx reads and writes JSON the way the web app's JSON.parse and
// JSON.stringify do, so data moves between both unchanged.
package jsonx

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"unicode"
)

var parseOptions = json.JoinOptions(
	jsontext.AllowDuplicateNames(true),
	jsontext.AllowInvalidUTF8(true),
)

// Unmarshal decodes like JSON.parse: names are case-sensitive and the last
// duplicate wins.
func Unmarshal(data []byte, v any) error {
	return json.Unmarshal(data, v, parseOptions)
}

var writeOptions = json.JoinOptions(
	jsontext.AllowDuplicateNames(true),
	jsontext.AllowInvalidUTF8(true),
	// Raw values may hold escaped half surrogate pairs, which Go would replace.
	jsontext.PreserveRawStrings(true),
	json.Deterministic(true),
)

// Marshal encodes like JSON.stringify(v). Raw values are kept as they are.
func Marshal(v any) ([]byte, error) {
	return json.Marshal(v, writeOptions)
}

// MarshalIndent encodes like JSON.stringify(v, null, 2).
func MarshalIndent(v any) ([]byte, error) {
	return json.Marshal(v, writeOptions, jsontext.WithIndent("  "))
}

// TrimSpace trims the same characters as String.prototype.trim.
func TrimSpace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r))
	})
}
